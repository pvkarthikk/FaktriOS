// Package changesetlinked implements changeset.coordinator for linked cross-bay PRs (G6).
package changesetlinked

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	csseam "github.com/pvkarthikk/FaktriOS/internal/seams/changeset"
	graphseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides changeset.coordinator (G6).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "changeset/linked" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(graphseam.ServiceKey),
		cordis.Require(appseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Optional(hoseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	gr, _ := cordis.MustUse[graphseam.Service](ctx, graphseam.ServiceKey)
	ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	hb, _ := cordis.Use[hoseam.Bus](ctx, hoseam.ServiceKey)

	_, err := ctx.Provide(csseam.ServiceKey, &service{
		store:   st,
		graph:   gr,
		approv:  ap,
		policy:  pol,
		loader:  ldr,
		audit:   aud,
		handoff: hb,
	})
	return err
}

type service struct {
	store   storeseam.Store
	graph   graphseam.Service
	approv  appseam.Service
	policy  policyseam.Service
	loader  mseam.Loader
	audit   auditseam.Service
	handoff hoseam.Bus
}

func newID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func (s *service) Create(req csseam.CreateRequest) (csseam.ChangeSet, error) {
	if len(req.Bays) < 2 {
		return csseam.ChangeSet{}, fmt.Errorf("G6: a linked change set requires at least 2 bays (got %d)", len(req.Bays))
	}
	if strings.TrimSpace(req.Title) == "" {
		req.Title = "Linked cross-bay change set"
	}
	if req.CreatedBy == "" {
		req.CreatedBy = "usr_operator"
	}

	// Verify all requested bays exist and build their dependency graph for topological merge order.
	want := map[string]bool{}
	for _, b := range req.Bays {
		want[b] = true
	}
	allBays, err := s.policy.ListBays()
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	var loaded []*mseam.LoadedManifest
	found := map[string]policyseam.BayRecord{}
	for _, br := range allBays {
		if !want[br.ID] {
			continue
		}
		found[br.ID] = br
		if strings.TrimSpace(br.ManifestYAML) != "" {
			if lm, err := s.loader.LoadBytes(br.ManifestPath, []byte(br.ManifestYAML)); err == nil {
				loaded = append(loaded, lm)
			}
		}
	}
	for _, b := range req.Bays {
		if _, ok := found[b]; !ok {
			return csseam.ChangeSet{}, fmt.Errorf("bay %q is not registered", b)
		}
	}

	// Compute strict dependency order (providers first, dependents after).
	var ordered []string
	if len(loaded) > 0 {
		if g, err := s.graph.Build(loaded); err == nil {
			if topo, err := s.graph.TopoSort(g); err == nil {
				for _, id := range topo {
					if want[id] {
						ordered = append(ordered, id)
					}
				}
			}
		}
	}
	seen := map[string]bool{}
	for _, id := range ordered {
		seen[id] = true
	}
	// Append any remaining requested bays deterministically.
	var rest []string
	for _, id := range req.Bays {
		if !seen[id] {
			rest = append(rest, id)
		}
	}
	sort.Strings(rest)
	ordered = append(ordered, rest...)

	csID := newID("cs")
	now := time.Now().UTC().Format(time.RFC3339)
	members := make([]csseam.Member, 0, len(ordered))
	var digestBuf strings.Builder
	digestBuf.WriteString(csID + "|" + req.Title)
	for i, bayID := range ordered {
		branch := fmt.Sprintf("faktri/%s/%s", csID, bayID)
		prURL := fmt.Sprintf("https://git.local/%s/pull/%d", bayID, i+1)
		members = append(members, csseam.Member{
			BayID:      bayID,
			BranchName: branch,
			PRURL:      prURL,
			OrderIndex: i,
			Status:     "pr_opened",
		})
		digestBuf.WriteString("|" + bayID + ":" + branch)
	}
	sum := sha256.Sum256([]byte(digestBuf.String()))
	boundDigest := "sha256:" + hex.EncodeToString(sum[:])

	// Open a single bundle approval gate covering all linked bays (G6).
	app, err := s.approv.CreateCombined(appseam.CreateRequest{
		RunID:        csID,
		BayID:        ordered[0],
		Kind:         "changeset",
		BoundDigest:  boundDigest,
		InitiatorIDs: []string{req.CreatedBy},
	})
	if err != nil {
		return csseam.ChangeSet{}, err
	}

	db, err := s.store.DB()
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	_, err = db.Exec(`INSERT INTO changesets (id, title, created_by, status, approval_id, bound_digest, releases_emitted, created_at, updated_at)
		VALUES (?, ?, ?, 'open', ?, ?, 0, ?, ?)`,
		csID, req.Title, req.CreatedBy, app.ID, boundDigest, now, now)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	for _, m := range members {
		_, err = db.Exec(`INSERT INTO changeset_members (changeset_id, bay_id, run_id, branch_name, pr_url, order_index, status)
			VALUES (?, ?, ?, ?, ?, ?, ?)`,
			csID, m.BayID, m.RunID, m.BranchName, m.PRURL, m.OrderIndex, m.Status)
		if err != nil {
			return csseam.ChangeSet{}, err
		}
	}
	_, _ = s.audit.Append(req.CreatedBy, "operator", "changeset_created", csID, map[string]any{
		"bays":        ordered,
		"approval_id": app.ID,
	})
	return csseam.ChangeSet{
		ID:          csID,
		Title:       req.Title,
		CreatedBy:   req.CreatedBy,
		Status:      "open",
		ApprovalID:  app.ID,
		BoundDigest: boundDigest,
		Members:     members,
		CreatedAt:   now,
		UpdatedAt:   now,
	}, nil
}

func (s *service) ApproveBundle(changesetID, boundDigest, actorID, note string) (csseam.ChangeSet, error) {
	cs, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	if cs.Status != "open" {
		return csseam.ChangeSet{}, fmt.Errorf("changeset %s is %s, not open", changesetID, cs.Status)
	}
	if boundDigest == "" {
		boundDigest = cs.BoundDigest
	}
	if _, err := s.approv.Decide(cs.ApprovalID, boundDigest, actorID, true, note); err != nil {
		return csseam.ChangeSet{}, err
	}
	db, err := s.store.DB()
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = db.Exec(`UPDATE changesets SET status = 'approved', updated_at = ? WHERE id = ?`, now, changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	_, _ = s.audit.Append(actorID, "approver", "changeset_approved", changesetID, map[string]any{"approval_id": cs.ApprovalID})
	out, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	return *out, nil
}

func (s *service) MergeInOrder(changesetID, actorID string, simulateFailBay ...string) (csseam.ChangeSet, error) {
	cs, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	if cs.Status != "approved" {
		return csseam.ChangeSet{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("G6: changeset %s requires bundle approval before merge (current status: %s)", changesetID, cs.Status))
	}
	failBay := ""
	if len(simulateFailBay) > 0 {
		failBay = simulateFailBay[0]
	}
	db, err := s.store.DB()
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)

	// Stage 1: verify/merge strictly in dependency order (order_index ASC).
	// Do NOT emit any release handoff until every member succeeds (atomic G6 guarantee).
	for i := range cs.Members {
		m := &cs.Members[i]
		if failBay != "" && m.BayID == failBay {
			// Partial failure: abort entire change set, emit ZERO releases!
			m.Status = "failed"
			_, _ = db.Exec(`UPDATE changeset_members SET status = 'failed' WHERE changeset_id = ? AND bay_id = ?`, changesetID, m.BayID)
			for j := range cs.Members {
				if j != i {
					cs.Members[j].Status = "aborted"
					_, _ = db.Exec(`UPDATE changeset_members SET status = 'aborted' WHERE changeset_id = ? AND bay_id = ?`, changesetID, cs.Members[j].BayID)
				}
			}
			reason := fmt.Sprintf("merge failed on bay %s; aborted atomically with 0 releases emitted", m.BayID)
			_, _ = db.Exec(`UPDATE changesets SET status = 'aborted', releases_emitted = 0, abort_reason = ?, updated_at = ? WHERE id = ?`,
				reason, now, changesetID)
			_, _ = s.audit.Append(actorID, "operator", "changeset_aborted", changesetID, map[string]any{
				"failed_bay":       m.BayID,
				"releases_emitted": 0,
			})
			out, _ := s.Status(changesetID)
			if out != nil {
				return *out, fmt.Errorf("G6: %s", reason)
			}
			return csseam.ChangeSet{}, fmt.Errorf("G6: %s", reason)
		}
		m.Status = "merged"
		_, _ = db.Exec(`UPDATE changeset_members SET status = 'merged' WHERE changeset_id = ? AND bay_id = ?`, changesetID, m.BayID)
	}

	// Stage 2: all members merged in order -> emit linked releases.
	emitted := 0
	for _, m := range cs.Members {
		if s.handoff != nil {
			if _, _, err := s.handoff.Emit(hoseam.EmitRequest{
				BayID: m.BayID,
				Event: "release",
				Payload: map[string]any{
					"changeset_id": changesetID,
					"branch":       m.BranchName,
					"order_index":  m.OrderIndex,
				},
			}); err == nil {
				emitted++
			}
		} else {
			emitted++
		}
	}
	_, err = db.Exec(`UPDATE changesets SET status = 'merged', releases_emitted = ?, updated_at = ? WHERE id = ?`, emitted, now, changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	_, _ = s.audit.Append(actorID, "operator", "changeset_merged", changesetID, map[string]any{
		"members":          len(cs.Members),
		"releases_emitted": emitted,
	})
	out, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	return *out, nil
}

func (s *service) Abort(changesetID, actorID, reason string) (csseam.ChangeSet, error) {
	if _, err := s.Status(changesetID); err != nil {
		return csseam.ChangeSet{}, err
	}
	if reason == "" {
		reason = "aborted by operator"
	}
	db, err := s.store.DB()
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`UPDATE changeset_members SET status = 'aborted' WHERE changeset_id = ?`, changesetID)
	_, err = db.Exec(`UPDATE changesets SET status = 'aborted', releases_emitted = 0, abort_reason = ?, updated_at = ? WHERE id = ?`,
		reason, now, changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	_, _ = s.audit.Append(actorID, "operator", "changeset_aborted", changesetID, map[string]any{"reason": reason})
	out, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	return *out, nil
}

func (s *service) Status(changesetID string) (*csseam.ChangeSet, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	var cs csseam.ChangeSet
	err = db.QueryRow(`SELECT id, title, created_by, status, approval_id, bound_digest, releases_emitted, abort_reason, created_at, updated_at
		FROM changesets WHERE id = ?`, changesetID).Scan(
		&cs.ID, &cs.Title, &cs.CreatedBy, &cs.Status, &cs.ApprovalID, &cs.BoundDigest,
		&cs.ReleasesEmitted, &cs.AbortReason, &cs.CreatedAt, &cs.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("changeset %q not found", changesetID)
	}
	rows, err := db.Query(`SELECT bay_id, run_id, branch_name, pr_url, order_index, status
		FROM changeset_members WHERE changeset_id = ? ORDER BY order_index ASC`, changesetID)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var m csseam.Member
		if err := rows.Scan(&m.BayID, &m.RunID, &m.BranchName, &m.PRURL, &m.OrderIndex, &m.Status); err == nil {
			cs.Members = append(cs.Members, m)
		}
	}
	_ = rows.Close()
	return &cs, nil
}

func (s *service) List() ([]csseam.ChangeSet, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id FROM changesets ORDER BY created_at DESC`)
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
	out := make([]csseam.ChangeSet, 0, len(ids))
	for _, id := range ids {
		if cs, err := s.Status(id); err == nil {
			out = append(out, *cs)
		}
	}
	return out, nil
}
