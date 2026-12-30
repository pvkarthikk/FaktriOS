// Package memorystore implements memory.store: isolated 3-tier memory (episodic -> semantic -> procedural),
// taint propagation (R6), human playbook approval, 365d max pin cap, sharing off by default, and purge (R7).
package memorystore

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	bkseam "github.com/pvkarthikk/FaktriOS/internal/seams/backup"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides memory.store (F20, R6, R7).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "memory/store" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(redactseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Optional(bkseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	red, _ := cordis.MustUse[redactseam.Scrubber](ctx, redactseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	bk, _ := cordis.Use[bkseam.Service](ctx, bkseam.ServiceKey)

	svc := &service{
		store:  st,
		redact: red,
		auth:   au,
		audit:  aud,
		backup: bk,
	}
	if _, err := ctx.Provide(memseam.ServiceKey, svc); err != nil {
		return err
	}
	// P1.21: Automatically capture episodic run memory with taint propagation on run completion/failure.
	_, err := ctx.On(engseam.EventRun, func(_ *cordis.Context, payload any) {
		rp, ok := payload.(engseam.RunEventPayload)
		if !ok || rp.BayID == "" || (rp.Kind != "run_completed" && rp.Kind != "run_failed") {
			return
		}
		svc.captureRunEpisode(rp)
	})
	return err
}

func (s *service) captureRunEpisode(rp engseam.RunEventPayload) {
	db, err := s.store.DB()
	if err != nil {
		return
	}
	var triggerType, handoffID, inputsJSON, cancelReason string
	_ = db.QueryRow(`SELECT trigger_type, handoff_id, inputs_json, cancel_reason FROM runs WHERE id = ?`, rp.RunID).
		Scan(&triggerType, &handoffID, &inputsJSON, &cancelReason)
	tainted := triggerType == "tracker" || strings.Contains(inputsJSON, `"untrusted":true`) || strings.Contains(inputsJSON, `"untrusted": true`)
	if !tainted && handoffID != "" {
		var ht int
		if db.QueryRow(`SELECT tainted FROM handoff_envelopes WHERE handoff_id = ?`, handoffID).Scan(&ht) == nil && ht != 0 {
			tainted = true
		}
	}
	summary := fmt.Sprintf("Run %s (%s) ended with status=%s", rp.RunID, triggerType, rp.Status)
	if cancelReason != "" {
		summary += " reason=" + cancelReason
	}
	_, _ = s.Record(memseam.RecordRequest{
		BayID:   rp.BayID,
		Tier:    "episodic",
		Key:     "run:" + rp.RunID,
		Content: summary,
		Tainted: tainted,
	})
}

type service struct {
	store  storeseam.Store
	redact redactseam.Scrubber
	auth   authseam.Service
	audit  auditseam.Service
	backup bkseam.Service
}

func newID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func (s *service) anySourceTainted(ids []string) (bool, error) {
	if len(ids) == 0 {
		return false, nil
	}
	db, err := s.store.DB()
	if err != nil {
		return false, err
	}
	for _, id := range ids {
		var t int
		if err := db.QueryRow(`SELECT tainted FROM memory_entries WHERE id = ?`, id).Scan(&t); err == nil && t != 0 {
			return true, nil
		}
	}
	return false, nil
}

func (s *service) Record(req memseam.RecordRequest) (memseam.Entry, error) {
	if strings.TrimSpace(req.BayID) == "" {
		return memseam.Entry{}, fmt.Errorf("bay_id is required")
	}
	tier := req.Tier
	if tier == "" {
		tier = "episodic"
	}
	if tier != "episodic" && tier != "semantic" && tier != "procedural" {
		return memseam.Entry{}, fmt.Errorf("invalid memory tier %q", tier)
	}
	// R6: Propagate taint from any referenced source entries.
	tainted := req.Tainted
	if !tainted && len(req.SourceIDs) > 0 {
		srcTainted, err := s.anySourceTainted(req.SourceIDs)
		if err != nil {
			return memseam.Entry{}, err
		}
		tainted = srcTainted
	}
	// R6: Tainted procedural playbooks MUST remain inactive (active = 0) until human approval!
	active := true
	if tier == "procedural" && tainted {
		active = false
	}

	// R7: Sharing across factory is off by default; only honor Shared if factory sharing is enabled.
	shared := req.Shared && s.SharingEnabled()

	scrubbed := s.redact.Scrub(req.Content)
	id := newID("mem")
	now := time.Now().UTC().Format(time.RFC3339)
	srcJSON, _ := json.Marshal(req.SourceIDs)

	db, err := s.store.DB()
	if err != nil {
		return memseam.Entry{}, err
	}
	tInt := 0
	if tainted {
		tInt = 1
	}
	aInt := 0
	if active {
		aInt = 1
	}
	shInt := 0
	if shared {
		shInt = 1
	}
	_, err = db.Exec(`INSERT INTO memory_entries (id, bay_id, tier, key, content, tainted, active, pinned_until, shared, approved_by, source_ids, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, '', ?, ?)`,
		id, req.BayID, tier, req.Key, scrubbed, tInt, aInt, shInt, string(srcJSON), now)
	if err != nil {
		return memseam.Entry{}, err
	}
	return memseam.Entry{
		ID:        id,
		BayID:     req.BayID,
		Tier:      tier,
		Key:       req.Key,
		Content:   scrubbed,
		Tainted:   tainted,
		Active:    active,
		Shared:    shared,
		SourceIDs: req.SourceIDs,
		CreatedAt: now,
	}, nil
}

func (s *service) SynthesizeFact(bayID, key, content string, episodeIDs []string) (memseam.Entry, error) {
	return s.Record(memseam.RecordRequest{
		BayID:     bayID,
		Tier:      "semantic",
		Key:       key,
		Content:   content,
		SourceIDs: episodeIDs,
	})
}

func (s *service) SynthesizePlaybook(bayID, key, content string, sourceIDs []string) (memseam.Entry, error) {
	return s.Record(memseam.RecordRequest{
		BayID:     bayID,
		Tier:      "procedural",
		Key:       key,
		Content:   content,
		SourceIDs: sourceIDs,
	})
}

func (s *service) Query(opts memseam.QueryOptions) ([]memseam.Entry, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	sharingOn := s.SharingEnabled()
	var clauses []string
	var args []any
	if opts.BayID != "" {
		if opts.IncludeShared && sharingOn {
			clauses = append(clauses, "(bay_id = ? OR shared = 1)")
			args = append(args, opts.BayID)
		} else {
			clauses = append(clauses, "bay_id = ?")
			args = append(args, opts.BayID)
		}
	}
	if opts.Tier != "" {
		clauses = append(clauses, "tier = ?")
		args = append(args, opts.Tier)
	}
	if !opts.IncludeInactive {
		clauses = append(clauses, "active = 1")
	}
	q := `SELECT id, bay_id, tier, key, content, tainted, active, pinned_until, shared, approved_by, source_ids, created_at FROM memory_entries`
	if len(clauses) > 0 {
		q += " WHERE " + strings.Join(clauses, " AND ")
	}
	q += " ORDER BY created_at ASC"
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []memseam.Entry
	for rows.Next() {
		var e memseam.Entry
		var tInt, aInt, shInt int
		var srcJSON string
		if rows.Scan(&e.ID, &e.BayID, &e.Tier, &e.Key, &e.Content, &tInt, &aInt, &e.PinnedUntil, &shInt, &e.ApprovedBy, &srcJSON, &e.CreatedAt) == nil {
			e.Tainted = tInt != 0
			e.Active = aInt != 0
			e.Shared = shInt != 0
			_ = json.Unmarshal([]byte(srcJSON), &e.SourceIDs)
			out = append(out, e)
		}
	}
	return out, nil
}

func (s *service) Get(id string) (*memseam.Entry, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	var e memseam.Entry
	var tInt, aInt, shInt int
	var srcJSON string
	err = db.QueryRow(`SELECT id, bay_id, tier, key, content, tainted, active, pinned_until, shared, approved_by, source_ids, created_at
		FROM memory_entries WHERE id = ?`, id).Scan(
		&e.ID, &e.BayID, &e.Tier, &e.Key, &e.Content, &tInt, &aInt, &e.PinnedUntil, &shInt, &e.ApprovedBy, &srcJSON, &e.CreatedAt)
	if err != nil {
		return nil, fmt.Errorf("memory entry %q not found", id)
	}
	e.Tainted = tInt != 0
	e.Active = aInt != 0
	e.Shared = shInt != 0
	_ = json.Unmarshal([]byte(srcJSON), &e.SourceIDs)
	return &e, nil
}

func (s *service) Pin(id string, days int, actorID string) (memseam.Entry, error) {
	if days <= 0 || days > memseam.MaxPinDays {
		return memseam.Entry{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R7: memory pin duration %dd exceeds maximum cap of %dd (pins must expire)", days, memseam.MaxPinDays))
	}
	e, err := s.Get(id)
	if err != nil {
		return memseam.Entry{}, err
	}
	until := time.Now().UTC().Add(time.Duration(days) * 24 * time.Hour).Format(time.RFC3339)
	db, err := s.store.DB()
	if err != nil {
		return memseam.Entry{}, err
	}
	_, err = db.Exec(`UPDATE memory_entries SET pinned_until = ? WHERE id = ?`, until, id)
	if err != nil {
		return memseam.Entry{}, err
	}
	e.PinnedUntil = until
	_, _ = s.audit.Append(actorID, "operator", "memory_pinned", id, map[string]any{"days": days, "pinned_until": until})
	return *e, nil
}

func (s *service) ApprovePlaybook(id, actorID string) (memseam.Entry, error) {
	e, err := s.Get(id)
	if err != nil {
		return memseam.Entry{}, err
	}
	if e.Tier != "procedural" {
		return memseam.Entry{}, fmt.Errorf("entry %s is %s, not a procedural playbook", id, e.Tier)
	}
	// R6: Only a human approver or admin may activate a tainted playbook (never a service identity).
	if strings.HasPrefix(actorID, "svc_") {
		return memseam.Entry{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R6: service identity %s cannot approve a tainted playbook", actorID))
	}
	ok, err := s.auth.CheckRole(actorID, authseam.RoleApprover, "bay", e.BayID)
	if err != nil || !ok {
		return memseam.Entry{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R6: approver or admin role required to approve playbook %s", id))
	}
	db, err := s.store.DB()
	if err != nil {
		return memseam.Entry{}, err
	}
	_, err = db.Exec(`UPDATE memory_entries SET active = 1, approved_by = ? WHERE id = ?`, actorID, id)
	if err != nil {
		return memseam.Entry{}, err
	}
	e.Active = true
	e.ApprovedBy = actorID
	_, _ = s.audit.Append(actorID, "approver", "playbook_approved", id, map[string]any{"bay_id": e.BayID, "tainted": e.Tainted})
	return *e, nil
}

func (s *service) Forget(id, actorID string) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	_, err = db.Exec(`DELETE FROM memory_entries WHERE id = ?`, id)
	if err == nil {
		_, _ = s.audit.Append(actorID, "operator", "memory_forgotten", id, nil)
	}
	return err
}

func (s *service) Purge(actorID string) (int64, error) {
	if s.backup != nil {
		res, err := s.backup.Purge("memory", actorID)
		return res.RowsDeleted, err
	}
	ok, err := s.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
	if err != nil || !ok {
		return 0, exitcode.Wrap(exitcode.Auth, fmt.Errorf("admin role required to purge memory"))
	}
	db, err := s.store.DB()
	if err != nil {
		return 0, err
	}
	_, _ = db.Exec(`PRAGMA secure_delete = ON`)
	r, err := db.Exec(`DELETE FROM memory_entries`)
	if err != nil {
		return 0, err
	}
	n, _ := r.RowsAffected()
	_, _ = db.Exec(`VACUUM`)
	return n, nil
}

func (s *service) SetSharing(enabled bool, actorID string) error {
	ok, err := s.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
	if err != nil || !ok {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("R7: admin role required to toggle cross-bay memory sharing"))
	}
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	val := "false"
	if enabled {
		val = "true"
	}
	_, err = db.Exec(`INSERT INTO factory_settings (key, value) VALUES ('memory_sharing_enabled', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, val)
	if err == nil {
		_, _ = s.audit.Append(actorID, "admin", "memory_sharing_updated", "factory", map[string]any{"enabled": enabled})
	}
	return err
}

func (s *service) SharingEnabled() bool {
	db, err := s.store.DB()
	if err != nil {
		return false
	}
	var val string
	if err := db.QueryRow(`SELECT value FROM factory_settings WHERE key = 'memory_sharing_enabled'`).Scan(&val); err == nil {
		return val == "true"
	}
	return false // R7: OFF by default!
}
