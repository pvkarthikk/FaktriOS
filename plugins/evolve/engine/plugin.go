// Package evolveengine implements evolve.engine: off-by-default evolution with factory cap (R8),
// daemon-computed confidence/verdict/requires_admin (R3), local trial overlays -> git-land PR + faktri trust (R4),
// and automatic revert on regression.
package evolveengine

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	evseam "github.com/pvkarthikk/FaktriOS/internal/seams/evolve"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	metricsseam "github.com/pvkarthikk/FaktriOS/internal/seams/metrics"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
)

// Plugin provides evolve.engine (F20, R3, R4, R8).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "evolve/engine" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(metricsseam.ServiceKey),
		cordis.Require(schemaseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Optional(policyseam.ServiceKey),
		cordis.Optional(mseam.LoaderKey),
		cordis.Optional(memseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	mc, _ := cordis.MustUse[metricsseam.Collector](ctx, metricsseam.ServiceKey)
	sc, _ := cordis.MustUse[schemaseam.Registry](ctx, schemaseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	svc := &service{
		ctx:     ctx,
		store:   st,
		metrics: mc,
		schemas: sc,
		auth:    au,
		audit:   aud,
	}
	if _, err := ctx.Provide(evseam.ServiceKey, svc); err != nil {
		return err
	}
	// P1.21: Automatically record measured trial outcomes when a bay run finishes during an active trial.
	_, err := ctx.On(engseam.EventRun, func(_ *cordis.Context, payload any) {
		rp, ok := payload.(engseam.RunEventPayload)
		if !ok || rp.BayID == "" || (rp.Kind != "run_completed" && rp.Kind != "run_failed") {
			return
		}
		svc.recordOutcomeForActiveTrial(rp)
	})
	return err
}

func (s *service) recordOutcomeForActiveTrial(rp engseam.RunEventPayload) {
	db, err := s.store.DB()
	if err != nil {
		return
	}
	var propID string
	if err := db.QueryRow(`SELECT id FROM evolution_proposals WHERE bay_id = ? AND status = 'trial' ORDER BY updated_at DESC LIMIT 1`, rp.BayID).Scan(&propID); err != nil || propID == "" {
		return
	}
	_, _ = s.RecordTrialOutcome(propID, evseam.TrialOutcome{
		Succeeded: rp.Status == "completed",
	})
}

type service struct {
	ctx     *cordis.Context
	store   storeseam.Store
	metrics metricsseam.Collector
	schemas schemaseam.Registry
	auth    authseam.Service
	audit   auditseam.Service
}

func newID(prefix string) string {
	b := make([]byte, 5)
	_, _ = rand.Read(b)
	return prefix + "-" + strings.ToUpper(hex.EncodeToString(b))
}

func (s *service) Config() (enabled bool, maxOpenFactory int) {
	maxOpenFactory = 10 // default factory-wide cap when enabled (R8, spec 12)
	db, err := s.store.DB()
	if err != nil {
		return false, maxOpenFactory
	}
	var en string
	if db.QueryRow(`SELECT value FROM factory_settings WHERE key = 'evolve_enabled'`).Scan(&en) == nil {
		enabled = en == "true"
	}
	var capStr string
	if db.QueryRow(`SELECT value FROM factory_settings WHERE key = 'evolve_max_open'`).Scan(&capStr) == nil {
		if n, err := strconv.Atoi(capStr); err == nil && n > 0 {
			maxOpenFactory = n
		}
	}
	return enabled, maxOpenFactory
}

func (s *service) Enable(enabled bool, maxOpenFactory int, actorID string) error {
	ok, err := s.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
	if err != nil || !ok {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("R8: admin role required to enable/configure evolution"))
	}
	if maxOpenFactory <= 0 {
		maxOpenFactory = 10
	}
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	val := "false"
	if enabled {
		val = "true"
	}
	_, err = db.Exec(`INSERT INTO factory_settings (key, value) VALUES ('evolve_enabled', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, val)
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO factory_settings (key, value) VALUES ('evolve_max_open', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, strconv.Itoa(maxOpenFactory))
	if err == nil {
		_, _ = s.audit.Append(actorID, "admin", "evolve_configured", "factory", map[string]any{"enabled": enabled, "max_open": maxOpenFactory})
	}
	return err
}

func (s *service) factoryID() string {
	db, err := s.store.DB()
	if err != nil {
		return "local-factory"
	}
	var id string
	if db.QueryRow(`SELECT value FROM factory_settings WHERE key = 'factory_id'`).Scan(&id) == nil && len(id) >= 3 {
		return id
	}
	return "local-factory"
}

// computeRequiresAdmin enforces R3 + S5: factory-config, template, factory-scope, and any
// security/network/secrets/trigger/ceiling diff ALWAYS require admin, ignoring AI-supplied false!
func computeRequiresAdmin(req evseam.ProposeRequest) bool {
	if req.Scope == "factory" || req.TargetKind == "factory-config" || req.TargetKind == "template" {
		return true
	}
	low := strings.ToLower(req.Patch + " " + req.TargetPath)
	sensitive := []string{
		"allowed_hosts", "redact_secrets", "secrets", "triggers",
		"ceilings", "protected_paths", "immutable_paths", "isolation",
		"allow_self_approval", "plugin_sha256", "image",
	}
	for _, kw := range sensitive {
		if strings.Contains(low, kw) {
			return true
		}
	}
	return false
}

type evolvePolicy struct {
	minEpisodes       int
	minConfidence     float64
	minImpactPct      float64
	minImpactExplicit bool
	cooldown          time.Duration
	cooldownExplicit  bool
	maxOpenBay        int
	evalWindow        int
	autoRevert        bool
}

func (s *service) bayEvolvePolicy(bayID string) evolvePolicy {
	p := evolvePolicy{
		minEpisodes:   5,
		minConfidence: 0.80,
		minImpactPct:  15.0,
		cooldown:      168 * time.Hour,
		maxOpenBay:    3,
		evalWindow:    5,
		autoRevert:    true, // SPEC-24
	}
	if bayID == "" || s.ctx == nil {
		return p
	}
	pol, ok := cordis.Use[policyseam.Service](s.ctx, policyseam.ServiceKey)
	if !ok {
		return p
	}
	ldr, ok := cordis.Use[mseam.Loader](s.ctx, mseam.LoaderKey)
	if !ok {
		return p
	}
	br, err := pol.GetBay(bayID)
	if err != nil || br == nil || strings.TrimSpace(br.ManifestYAML) == "" {
		return p
	}
	lm, err := ldr.LoadBytes(br.ManifestPath, []byte(br.ManifestYAML))
	if err != nil || lm.Manifest.Evolve == nil {
		return p
	}
	ev := lm.Manifest.Evolve
	asInt := func(v any) (int, bool) {
		switch x := v.(type) {
		case int:
			return x, true
		case int64:
			return int(x), true
		case float64:
			return int(x), true
		default:
			return 0, false
		}
	}
	asFloat := func(v any) (float64, bool) {
		switch x := v.(type) {
		case float64:
			return x, true
		case int:
			return float64(x), true
		case int64:
			return float64(x), true
		default:
			return 0, false
		}
	}
	if n, ok := asInt(ev["min_episodes"]); ok && n > 0 {
		p.minEpisodes = n
	}
	if f, ok := asFloat(ev["min_confidence"]); ok && f >= 0 && f <= 1 {
		p.minConfidence = f
	}
	if f, ok := asFloat(ev["min_impact_pct"]); ok && f >= 0 {
		p.minImpactPct = f
		p.minImpactExplicit = true
	}
	if raw, ok := ev["cooldown"].(string); ok && strings.TrimSpace(raw) != "" {
		if d, err := time.ParseDuration(strings.TrimSpace(raw)); err == nil && d >= 0 {
			p.cooldown = d
			p.cooldownExplicit = true
		}
	}
	if n, ok := asInt(ev["max_open_proposals"]); ok && n > 0 {
		p.maxOpenBay = n
	}
	if n, ok := asInt(ev["eval_window_runs"]); ok && n > 0 {
		p.evalWindow = n
	}
	if b, ok := ev["auto_revert_on_regression"].(bool); ok {
		p.autoRevert = b
	}
	return p
}

func dedupStrings(in []string) []string {
	seen := make(map[string]bool, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

func daemonConfidence(verified int) float64 {
	if verified <= 0 {
		return 0.05
	}
	return math.Round(math.Min(0.95, float64(verified)/float64(verified+1))*100) / 100
}

func (s *service) Propose(req evseam.ProposeRequest) (evseam.Proposal, error) {
	enabled, maxOpen := s.Config()
	if !enabled {
		return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R8: self-evolution is disabled by default (enable with admin `faktri evolve enable`)"))
	}
	db, err := s.store.DB()
	if err != nil {
		return evseam.Proposal{}, err
	}

	if req.Scope == "" {
		req.Scope = "bay"
	}
	if req.Scope != "bay" && req.Scope != "factory" {
		return evseam.Proposal{}, fmt.Errorf("invalid evolution proposal scope %q (must be 'bay' or 'factory')", req.Scope)
	}
	if req.ProposedBy == "" {
		if req.Scope == "factory" {
			req.ProposedBy = "factory-manager"
		} else {
			req.ProposedBy = "bay-manager"
		}
	}
	if req.Category == "" {
		req.Category = "verify-speed"
	}
	if req.TargetKind == "" {
		req.TargetKind = "faktri-yml"
	}
	switch req.TargetKind {
	case "faktri-yml", "factory-config", "playbook", "template":
	default:
		return evseam.Proposal{}, fmt.Errorf("invalid evolution target_kind %q", req.TargetKind)
	}
	if req.TargetPath == "" {
		req.TargetPath = "faktri.yml"
	}
	if strings.TrimSpace(req.Title) == "" {
		return evseam.Proposal{}, fmt.Errorf("evolution proposal requires a non-empty title")
	}
	if strings.TrimSpace(req.Summary) == "" {
		return evseam.Proposal{}, fmt.Errorf("evolution proposal requires a non-empty summary")
	}
	if strings.TrimSpace(req.Patch) == "" {
		return evseam.Proposal{}, fmt.Errorf("evolution proposal requires a non-empty patch")
	}

	req.EpisodeIDs = dedupStrings(req.EpisodeIDs)
	if len(req.EpisodeIDs) == 0 {
		return evseam.Proposal{}, fmt.Errorf("R3: at least one supporting episode_id is required")
	}

	// R3 / Item 4: Strictly validate EVERY supplied episode_id (missing, tainted, or wrong-bay is invalid evidence -> error).
	verified := 0
	for _, eid := range req.EpisodeIDs {
		var epBay string
		var tainted int
		qErr := db.QueryRow(`SELECT bay_id, tainted FROM memory_entries WHERE id = ?`, eid).Scan(&epBay, &tainted)
		if qErr != nil {
			return evseam.Proposal{}, fmt.Errorf("R3: invalid or unknown episode_id %q", eid)
		}
		if tainted != 0 {
			return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R6/R3: tainted episode_id %q cannot support an evolution proposal", eid))
		}
		if req.Scope == "bay" && req.BayID != "" && epBay != "" && epBay != req.BayID {
			return evseam.Proposal{}, fmt.Errorf("R3: episode_id %q belongs to bay %q, not %q", eid, epBay, req.BayID)
		}
		verified++
	}

	ep := s.bayEvolvePolicy(req.BayID)
	confidence := daemonConfidence(verified)
	reqAdmin := computeRequiresAdmin(req)
	fid := s.factoryID()

	// Item 4: Valid evidence below ANY configured threshold stays quietly in observing state
	// (no error, no DB row, no open-proposal slot consumed, no approval request, no notification).
	var unmet []string
	if verified < ep.minEpisodes {
		unmet = append(unmet, fmt.Sprintf("min_episodes (%d/%d)", verified, ep.minEpisodes))
	}
	if confidence < ep.minConfidence {
		unmet = append(unmet, fmt.Sprintf("min_confidence (%.2f<%.2f)", confidence, ep.minConfidence))
	}
	if req.ProjectedImpactPct != nil && *req.ProjectedImpactPct < ep.minImpactPct {
		unmet = append(unmet, fmt.Sprintf("min_impact_pct (%.1f<%.1f)", *req.ProjectedImpactPct, ep.minImpactPct))
	} else if ep.minImpactExplicit && req.ProjectedImpactPct == nil {
		unmet = append(unmet, fmt.Sprintf("min_impact_pct (missing<%.1f)", ep.minImpactPct))
	}
	if ep.cooldown > 0 {
		var lastUpdated string
		q := `SELECT updated_at FROM evolution_proposals WHERE status IN ('rejected', 'reverted') AND bay_id = ? AND target_path = ? AND patch = ? ORDER BY updated_at DESC LIMIT 1`
		args := []any{req.BayID, req.TargetPath, req.Patch}
		if ep.cooldownExplicit {
			q = `SELECT updated_at FROM evolution_proposals WHERE status IN ('rejected', 'reverted') AND bay_id = ? AND category = ? AND target_path = ? ORDER BY updated_at DESC LIMIT 1`
			args = []any{req.BayID, req.Category, req.TargetPath}
		}
		if db.QueryRow(q, args...).Scan(&lastUpdated) == nil && lastUpdated != "" {
			if ts, err := time.Parse(time.RFC3339, lastUpdated); err == nil && time.Since(ts) < ep.cooldown {
				unmet = append(unmet, fmt.Sprintf("cooldown (%s remaining)", (ep.cooldown-time.Since(ts)).Round(time.Second)))
			}
		}
	}
	if len(unmet) > 0 {
		return evseam.Proposal{
			Scope:          req.Scope,
			FactoryID:      fid,
			BayID:          req.BayID,
			ProposedBy:     req.ProposedBy,
			Category:       req.Category,
			Title:          req.Title,
			Summary:        req.Summary,
			TargetKind:     req.TargetKind,
			TargetPath:     req.TargetPath,
			Patch:          req.Patch,
			EpisodeIDs:     req.EpisodeIDs,
			Confidence:     confidence,
			Verdict:        "pending",
			RequiresAdmin:  reqAdmin,
			Status:         evseam.StatusObserving,
			ObserveReasons: unmet,
		}, nil
	}

	// Deduplicate identical already-open/trial proposal instead of emitting duplicates.
	var existingID string
	if db.QueryRow(`SELECT id FROM evolution_proposals WHERE status IN ('open', 'trial') AND scope = ? AND bay_id = ? AND target_kind = ? AND target_path = ? AND title = ? AND patch = ? ORDER BY created_at DESC LIMIT 1`,
		req.Scope, req.BayID, req.TargetKind, req.TargetPath, req.Title, req.Patch).Scan(&existingID) == nil && existingID != "" {
		if existing, gErr := s.Get(existingID); gErr == nil && existing != nil {
			return *existing, nil
		}
	}

	var openCount int
	_ = db.QueryRow(`SELECT COUNT(*) FROM evolution_proposals WHERE status IN ('open', 'trial')`).Scan(&openCount)
	if openCount >= maxOpen {
		return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R8: factory-wide open proposal cap reached (%d/%d)", openCount, maxOpen))
	}
	if req.BayID != "" {
		var bayOpen int
		_ = db.QueryRow(`SELECT COUNT(*) FROM evolution_proposals WHERE bay_id = ? AND status IN ('open', 'trial')`, req.BayID).Scan(&bayOpen)
		if bayOpen >= ep.maxOpenBay {
			return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R8: bay %q open proposal cap reached (%d/%d)", req.BayID, bayOpen, ep.maxOpenBay))
		}
	}

	// R3: Verdict starts as "pending" until daemon evaluates full eval_window_runs against baseline metrics.
	verdict := "pending"

	id := newID("EV")
	now := time.Now().UTC().Format(time.RFC3339)

	// Validate against embedded evolution-proposal.v1.schema.json!
	schemaDoc := map[string]any{
		"proposal_version": "faktri.evolve/v1",
		"proposal_id":      id,
		"scope":            req.Scope,
		"factory_id":       fid,
		"proposed_by":      req.ProposedBy,
		"category":         req.Category,
		"title":            req.Title,
		"summary":          req.Summary,
		"evidence": map[string]any{
			"episode_count": len(req.EpisodeIDs),
			"confidence":    confidence,
			"episode_ids":   req.EpisodeIDs,
		},
		"diff": map[string]any{
			"target_kind": req.TargetKind,
			"target_path": req.TargetPath,
			"patch":       req.Patch,
		},
		"requires_admin": reqAdmin,
		"status":         "proposed",
		"created_at":     now,
	}
	if req.BayID != "" {
		schemaDoc["bay_id"] = req.BayID
	}
	rawSchemaBytes, _ := json.Marshal(schemaDoc)
	var normalizedDoc any
	dec := json.NewDecoder(strings.NewReader(string(rawSchemaBytes)))
	dec.UseNumber()
	_ = dec.Decode(&normalizedDoc)
	findings := s.schemas.ValidateNamed("evolution-proposal.v1.schema.json", normalizedDoc)
	if len(findings) > 0 {
		return evseam.Proposal{}, fmt.Errorf("evolution proposal schema error at %s: %s", findings[0].Path, findings[0].Message)
	}

	epJSON, _ := json.Marshal(req.EpisodeIDs)
	reqAdminInt := 0
	if reqAdmin {
		reqAdminInt = 1
	}
	_, err = db.Exec(`INSERT INTO evolution_proposals
		(id, scope, factory_id, bay_id, proposed_by, category, title, summary, target_kind, target_path, patch, episode_ids, confidence, verdict, requires_admin, status, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'open', ?, ?)`,
		id, req.Scope, fid, req.BayID, req.ProposedBy, req.Category, req.Title, req.Summary,
		req.TargetKind, req.TargetPath, req.Patch, string(epJSON), confidence, verdict, reqAdminInt, now, now)
	if err != nil {
		return evseam.Proposal{}, err
	}
	_, _ = s.audit.Append(req.ProposedBy, "service", "evolve_proposed", id, map[string]any{
		"confidence":     confidence,
		"requires_admin": reqAdmin,
		"target_kind":    req.TargetKind,
	})
	p, err := s.Get(id)
	if err != nil {
		return evseam.Proposal{}, err
	}
	return *p, nil
}

func (s *service) Grade(proposalID string) (evseam.Proposal, error) {
	p, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	db, err := s.store.DB()
	if err != nil {
		return evseam.Proposal{}, err
	}
	verified := 0
	for _, eid := range p.EpisodeIDs {
		var c int
		if db.QueryRow(`SELECT COUNT(*) FROM memory_entries WHERE id = ? AND tainted = 0`, eid).Scan(&c) == nil && c > 0 {
			verified++
		}
	}
	conf := daemonConfidence(verified)
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`UPDATE evolution_proposals SET confidence = ?, updated_at = ? WHERE id = ?`, conf, now, proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	p.Confidence = conf
	return *p, nil
}

// StartTrial writes a local overlay file without touching trusted_branch (R4).
func (s *service) StartTrial(proposalID, actorID string) (evseam.Proposal, error) {
	p, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	if p.Status != "open" {
		return evseam.Proposal{}, fmt.Errorf("proposal %s is %s, not open", proposalID, p.Status)
	}
	// Read baseline success rate from SQLite metrics (R3).
	baseline := 0.80
	if p.BayID != "" && s.metrics != nil {
		if sum, err := s.metrics.Summary(p.BayID); err == nil && sum.RunsTotal > 0 {
			baseline = float64(sum.RunsSucceeded) / float64(sum.RunsTotal)
		}
	}

	trialsDir := filepath.Join(s.store.HomeDir(), "trials")
	if err := os.MkdirAll(trialsDir, 0o700); err != nil {
		return evseam.Proposal{}, err
	}
	overlayPath := filepath.Join(trialsDir, proposalID+".overlay")
	if err := os.WriteFile(overlayPath, []byte(p.Patch), 0o600); err != nil {
		return evseam.Proposal{}, err
	}

	db, err := s.store.DB()
	if err != nil {
		return evseam.Proposal{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`UPDATE evolution_proposals SET status = 'trial', trial_overlay_path = ?, baseline_success_rate = ?, updated_at = ? WHERE id = ?`,
		overlayPath, baseline, now, proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	_, _ = s.audit.Append(actorID, "operator", "evolve_trial_started", proposalID, map[string]any{
		"overlay_path":          overlayPath,
		"baseline_success_rate": baseline,
	})
	out, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	return *out, nil
}

// RecordTrialOutcome grades trial performance after the full eval_window_runs window,
// records a negative episodic entry on regression, and honors auto_revert_on_regression (SPEC-24, item 11).
func (s *service) RecordTrialOutcome(proposalID string, outcome evseam.TrialOutcome) (evseam.Proposal, error) {
	db, err := s.store.DB()
	if err != nil {
		return evseam.Proposal{}, err
	}
	var bayID, status, overlay string
	var baseline float64
	var runs, succ int
	err = db.QueryRow(`SELECT bay_id, status, trial_overlay_path, baseline_success_rate, trial_runs, trial_successes
		FROM evolution_proposals WHERE id = ?`, proposalID).Scan(&bayID, &status, &overlay, &baseline, &runs, &succ)
	if err != nil {
		return evseam.Proposal{}, fmt.Errorf("proposal %q not found", proposalID)
	}
	if status != "trial" {
		return evseam.Proposal{}, fmt.Errorf("proposal %s is %s, not in trial", proposalID, status)
	}
	runs++
	if outcome.Succeeded {
		succ++
	}
	rate := float64(succ) / float64(runs)
	ep := s.bayEvolvePolicy(bayID)

	verdict := "pending"
	nextStatus := "trial"
	revertReason := ""
	if runs >= ep.evalWindow {
		if rate < baseline-0.05 {
			verdict = "regressed"
			memBay := bayID
			if memBay == "" {
				memBay = "factory"
			}
			msg := fmt.Sprintf("%s reverted due to regression: trial success rate %.2f < baseline %.2f (%d/%d runs)", proposalID, rate, baseline, succ, runs)
			if mem, ok := cordis.Use[memseam.Store](s.ctx, memseam.ServiceKey); ok {
				_, _ = mem.Record(memseam.RecordRequest{
					BayID:   memBay,
					Tier:    "episodic",
					Key:     "evolve-reverted-" + proposalID,
					Content: msg,
				})
			}
			if ep.autoRevert {
				nextStatus = "reverted"
				revertReason = "auto-reverted: " + msg
				if overlay != "" {
					_ = os.Remove(overlay)
				}
			} else {
				nextStatus = "trial"
				revertReason = "regressed (auto_revert_on_regression=false; manual revert required): " + msg
			}
		} else if rate > baseline+0.02 {
			verdict = "improved"
		} else {
			verdict = "inconclusive"
		}
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`UPDATE evolution_proposals SET trial_runs = ?, trial_successes = ?, trial_success_rate = ?, verdict = ?, status = ?, revert_reason = ?, updated_at = ? WHERE id = ?`,
		runs, succ, rate, verdict, nextStatus, revertReason, now, proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	if verdict == "regressed" {
		evKind := "evolve_regressed_manual_revert"
		if nextStatus == "reverted" {
			evKind = "evolve_auto_reverted"
		}
		_, _ = s.audit.Append("svc_evolve", "service", evKind, proposalID, map[string]any{
			"baseline":    baseline,
			"trial":       rate,
			"runs":        runs,
			"eval_window": ep.evalWindow,
			"auto_revert": ep.autoRevert,
			"reason":      revertReason,
		})
	}
	out, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	return *out, nil
}

// Adopt enforces R3 (admin check when requires_admin, full eval_window_runs & verdict=improved) and R4 (git-land PR + faktri trust).
func (s *service) Adopt(proposalID, actorID string, prMerged, trustPinned bool) (evseam.Proposal, error) {
	p, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	if p.Verdict == "regressed" || p.Status == "reverted" {
		return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R3: cannot adopt regressed/reverted proposal %s", proposalID))
	}
	if p.RequiresAdmin {
		ok, err := s.auth.CheckRole(actorID, authseam.RoleAdmin, "factory", "*")
		if err != nil || !ok {
			return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R3: proposal %s requires admin role to adopt", proposalID))
		}
	}
	if !prMerged || !trustPinned {
		return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R4: adoption requires both a merged git-land PR (pr_merged=%v) and `faktri trust` pinning (trust_pinned=%v)", prMerged, trustPinned))
	}
	db, err := s.store.DB()
	if err != nil {
		return evseam.Proposal{}, err
	}
	ep := s.bayEvolvePolicy(p.BayID)
	var trialRuns int
	_ = db.QueryRow(`SELECT trial_runs FROM evolution_proposals WHERE id = ?`, proposalID).Scan(&trialRuns)
	if p.Status == "trial" && (trialRuns < ep.evalWindow || p.Verdict != "improved") {
		return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R3: cannot adopt trial proposal %s before %d measured runs complete with verdict=improved (got runs=%d verdict=%s)", proposalID, ep.evalWindow, trialRuns, p.Verdict))
	}
	// P1.21: Verify real trust pin and record verified SHA-256 when trust.service is mounted.
	prRef := fmt.Sprintf("trusted://%s/evolve-%s", p.BayID, strings.ToLower(p.ID))
	if p.BayID != "" && s.ctx != nil {
		if tr, ok := cordis.Use[trustseam.Service](s.ctx, trustseam.ServiceKey); ok {
			if st, err := tr.Status(p.BayID); err == nil {
				if st.State == "drifted" {
					return evseam.Proposal{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R4: trust verification failed for bay %s: manifest state is %s", p.BayID, st.State))
				}
				if st.State == "trusted" && st.PinnedSHA256 != "" {
					sha := st.PinnedSHA256
					if len(sha) > 12 {
						sha = sha[:12]
					}
					prRef = fmt.Sprintf("git-trusted://%s@%s", p.BayID, sha)
				}
			}
		}
	}
	if p.TrialOverlayPath != "" {
		_ = os.Remove(p.TrialOverlayPath)
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`UPDATE evolution_proposals SET status = 'adopted', pr_url = ?, updated_at = ? WHERE id = ?`, prRef, now, proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	_, _ = s.audit.Append(actorID, "admin", "evolve_adopted", proposalID, map[string]any{"pr_url": prRef, "trial_runs": trialRuns})
	out, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	return *out, nil
}

func (s *service) Revert(proposalID, actorID, reason string) (evseam.Proposal, error) {
	p, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	if p.TrialOverlayPath != "" {
		_ = os.Remove(p.TrialOverlayPath)
	}
	if reason == "" {
		reason = "manually reverted"
	}
	db, err := s.store.DB()
	if err != nil {
		return evseam.Proposal{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`UPDATE evolution_proposals SET status = 'reverted', revert_reason = ?, updated_at = ? WHERE id = ?`, reason, now, proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	_, _ = s.audit.Append(actorID, "operator", "evolve_reverted", proposalID, map[string]any{"reason": reason})
	out, err := s.Get(proposalID)
	if err != nil {
		return evseam.Proposal{}, err
	}
	return *out, nil
}

// DirectMutateTrustedBranch is ALWAYS blocked (R4, S13, AC-8.9).
func (s *service) DirectMutateTrustedBranch(proposalID, actorID string) error {
	_, _ = s.audit.Append(actorID, "operator", "evolve_direct_mutation_blocked", proposalID, nil)
	return exitcode.Wrap(exitcode.Auth, fmt.Errorf("R4/S13: direct mutation of trusted_branch is blocked; run trial as local overlay and adopt via git-land PR + `faktri trust`"))
}

func (s *service) Get(proposalID string) (*evseam.Proposal, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	var p evseam.Proposal
	var epJSON string
	var reqAdmin int
	err = db.QueryRow(`SELECT id, scope, factory_id, bay_id, proposed_by, category, title, summary,
		target_kind, target_path, patch, episode_ids, confidence, verdict, requires_admin, status,
		trial_overlay_path, baseline_success_rate, trial_success_rate, pr_url, revert_reason, created_at, updated_at
		FROM evolution_proposals WHERE id = ?`, proposalID).Scan(
		&p.ID, &p.Scope, &p.FactoryID, &p.BayID, &p.ProposedBy, &p.Category, &p.Title, &p.Summary,
		&p.TargetKind, &p.TargetPath, &p.Patch, &epJSON, &p.Confidence, &p.Verdict, &reqAdmin, &p.Status,
		&p.TrialOverlayPath, &p.BaselineSuccessRate, &p.TrialSuccessRate, &p.PRURL, &p.RevertReason,
		&p.CreatedAt, &p.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("evolution proposal %q not found", proposalID)
	}
	p.RequiresAdmin = reqAdmin != 0
	_ = json.Unmarshal([]byte(epJSON), &p.EpisodeIDs)
	return &p, nil
}

func (s *service) List(status string) ([]evseam.Proposal, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	q := `SELECT id FROM evolution_proposals`
	var args []any
	if status != "" {
		q += ` WHERE status = ?`
		args = append(args, status)
	}
	q += ` ORDER BY created_at DESC`
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	out := make([]evseam.Proposal, 0, len(ids))
	for _, id := range ids {
		if p, err := s.Get(id); err == nil {
			out = append(out, *p)
		}
	}
	return out, nil
}
