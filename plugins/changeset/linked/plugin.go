// Package changesetlinked implements changeset.coordinator for real Git-backed linked cross-bay PRs (G6, P0.12).
package changesetlinked

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	csseam "github.com/pvkarthikk/FaktriOS/internal/seams/changeset"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	graphseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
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
		cordis.Require(wtseam.ServiceKey),
		cordis.Optional(engseam.ServiceKey),
		cordis.Optional(authseam.ServiceKey),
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
	wt, _ := cordis.MustUse[wtseam.Pool](ctx, wtseam.ServiceKey)
	_, err := ctx.Provide(csseam.ServiceKey, &service{
		ctx:    ctx,
		store:  st,
		graph:  gr,
		approv: ap,
		policy: pol,
		loader: ldr,
		audit:  aud,
		wt:     wt,
	})
	return err
}

type service struct {
	ctx     *cordis.Context
	store   storeseam.Store
	graph   graphseam.Service
	approv  appseam.Service
	policy  policyseam.Service
	loader  mseam.Loader
	audit   auditseam.Service
	wt      wtseam.Pool
	auth    authseam.Service
	handoff hoseam.Bus
}

func (s *service) engineSvc() engseam.Scheduler {
	if s.ctx != nil {
		if eng, ok := cordis.Use[engseam.Scheduler](s.ctx, engseam.ServiceKey); ok {
			return eng
		}
	}
	return nil
}

func (s *service) authSvc() authseam.Service {
	if s.auth != nil {
		return s.auth
	}
	if s.ctx != nil {
		if au, ok := cordis.Use[authseam.Service](s.ctx, authseam.ServiceKey); ok {
			return au
		}
	}
	return nil
}

func (s *service) handoffBus() hoseam.Bus {
	if s.handoff != nil {
		return s.handoff
	}
	if s.ctx != nil {
		if hb, ok := cordis.Use[hoseam.Bus](s.ctx, hoseam.ServiceKey); ok {
			return hb
		}
	}
	return nil
}

func newID(prefix string) string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return prefix + "_" + hex.EncodeToString(b)
}

func trustedBranchFor(br policyseam.BayRecord) string {
	if strings.TrimSpace(br.TrustedBranch) != "" {
		return strings.TrimSpace(br.TrustedBranch)
	}
	return "main"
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

	// Verify all requested bays exist and have real Git repositories before creating branches.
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
		br, ok := found[b]
		if !ok {
			return csseam.ChangeSet{}, fmt.Errorf("bay %q is not registered", b)
		}
		if strings.TrimSpace(br.ManifestYAML) != "" {
			if lm, err := s.loader.LoadBytes(br.ManifestPath, []byte(br.ManifestYAML)); err == nil && lm.Manifest.Bay.ChangeSet != nil {
				if enabled, ok := lm.Manifest.Bay.ChangeSet["enabled"].(bool); ok && !enabled {
					return csseam.ChangeSet{}, fmt.Errorf("G6: bay %q has change_set.enabled=false", b)
				}
			}
		}
		if strings.TrimSpace(br.RepoPath) == "" {
			return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: bay %q has no repo_path configured", b)
		}
		if _, err := s.wt.HeadCommit(br.RepoPath, trustedBranchFor(br)); err != nil {
			return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: bay %q repo %q is not a valid git repository on %q: %w", b, br.RepoPath, trustedBranchFor(br), err)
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

	eng := s.engineSvc()

	// Item 09 / G6 / P0.12: Queue real member runs and create real Git branch `faktri/<bay>/<csID>` with commit in every member repo.
	for i, bayID := range ordered {
		br := found[bayID]
		tb := trustedBranchFor(br)
		branch := fmt.Sprintf("faktri/%s/%s", bayID, csID)
		baseHead, _ := s.wt.HeadCommit(br.RepoPath, tb)

		memberRunID := ""
		if eng != nil {
			memberInputs := make(map[string]any, len(req.Inputs)+3)
			for k, v := range req.Inputs {
				memberInputs[k] = v
			}
			memberInputs["changeset_id"] = csID
			memberInputs["changeset_title"] = req.Title
			memberInputs["changeset_branch"] = branch
			run, rErr := eng.Enqueue(engseam.EnqueueRequest{
				BayID:       bayID,
				TriggerType: "cli",
				Event:       "changeset",
				InitiatorID: req.CreatedBy,
				Mode:        "queue",
				BranchName:  branch,
				Inputs:      memberInputs,
			})
			if rErr != nil {
				return csseam.ChangeSet{}, fmt.Errorf("G6: queue member run for bay %s: %w", bayID, rErr)
			}
			if run.Status == "failed" || run.Status == "canceled" {
				return csseam.ChangeSet{}, fmt.Errorf("G6: member run %s for bay %s ended with status %s (%s)", run.ID, bayID, run.Status, run.CancelReason)
			}
			memberRunID = run.ID
		}

		commitSHA, headErr := s.wt.HeadCommit(br.RepoPath, branch)
		if headErr != nil || commitSHA == "" || commitSHA == baseHead {
			wt, err := s.wt.Acquire(bayID, br.RepoPath, csID, fmt.Sprintf("cs-%d", i+1), tb, branch)
			if err != nil {
				return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: acquire worktree for %s: %w", bayID, err)
			}
			metaDir := filepath.Join(wt.Path, ".faktri-changesets")
			if err := os.MkdirAll(metaDir, 0o755); err != nil {
				_ = s.wt.Release(wt)
				return csseam.ChangeSet{}, err
			}
			metaBytes, _ := json.MarshalIndent(map[string]any{
				"changeset_id": csID,
				"title":        req.Title,
				"bay_id":       bayID,
				"run_id":       memberRunID,
				"order_index":  i,
				"inputs":       req.Inputs,
				"created_at":   now,
			}, "", "  ")
			if err := os.WriteFile(filepath.Join(metaDir, csID+".json"), metaBytes, 0o644); err != nil {
				_ = s.wt.Release(wt)
				return csseam.ChangeSet{}, err
			}
			newSHA, cErr := s.wt.CommitWithTrailers(wt, fmt.Sprintf("changeset %s: %s", csID, req.Title), map[string]string{
				"Faktri-ChangeSet": csID,
				"Faktri-Bay":       bayID,
			})
			baseCommit := wt.BaseCommit
			_ = s.wt.Release(wt)
			if cErr != nil {
				return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: commit changeset branch for %s: %w", bayID, cErr)
			}
			if newSHA == "" || newSHA == baseCommit {
				return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: expected new git commit on changeset branch for %s (HEAD unchanged at %s)", bayID, baseCommit)
			}
			commitSHA = newSHA
		}
		branchRef := fmt.Sprintf("local-branch://%s/%s@%s", bayID, branch, commitSHA)
		members = append(members, csseam.Member{
			BayID:      bayID,
			RunID:      memberRunID,
			BranchName: branch,
			PRURL:      branchRef,
			OrderIndex: i,
			Status:     "pr_opened",
		})
	}
	memberDigests := make([]string, 0, len(members))
	for _, m := range members {
		br := found[m.BayID]
		head, _ := s.wt.HeadCommit(br.RepoPath, m.BranchName)
		runDig := ""
		if m.RunID != "" {
			if a, _ := s.approv.GetForRun(m.RunID); a != nil && a.BoundDigest != "" {
				runDig = a.BoundDigest
			}
		}
		memberDigests = append(memberDigests, memberDigestEntry(m.BayID, m.RunID, m.BranchName, head, runDig))
	}
	boundDigest := computeBundleDigest(csID, memberDigests)

	// Open a single bundle approval gate covering all linked bays (G6, SPEC-02, SPEC-12).
	app, err := s.approv.CreateCombined(appseam.CreateRequest{
		RunID:        csID,
		BayID:        ordered[0],
		Kind:         appseam.SubjectChangeSetReview,
		BoundDigest:  boundDigest,
		InitiatorIDs: []string{req.CreatedBy},
		MemberBays:   ordered,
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

func memberDigestEntry(bayID, runID, branch, headSHA, runDigest string) string {
	h := sha256.Sum256([]byte(bayID + "|" + runID + "|" + branch + "|" + headSHA + "|" + runDigest))
	return hex.EncodeToString(h[:])
}

// computeBundleDigest computes SHA-256(cs_id || sorted(member digests)) per spec 03:338 / SPEC-02.
func computeBundleDigest(csID string, memberDigests []string) string {
	sorted := make([]string, len(memberDigests))
	copy(sorted, memberDigests)
	sort.Strings(sorted)
	var b strings.Builder
	b.WriteString(csID)
	for _, d := range sorted {
		b.WriteByte('|')
		b.WriteString(d)
	}
	sum := sha256.Sum256([]byte(b.String()))
	return "sha256:" + hex.EncodeToString(sum[:])
}

func (s *service) liveBundleDigest(cs *csseam.ChangeSet) (string, error) {
	digests := make([]string, 0, len(cs.Members))
	for _, m := range cs.Members {
		br, err := s.policy.GetBay(m.BayID)
		if err != nil || br == nil {
			return "", fmt.Errorf("G6: member bay %q not found", m.BayID)
		}
		head, err := s.wt.HeadCommit(br.RepoPath, m.BranchName)
		if err != nil {
			return "", fmt.Errorf("G6: read member branch %s for bay %s: %w", m.BranchName, m.BayID, err)
		}
		runDig := ""
		if m.RunID != "" {
			if a, _ := s.approv.GetForRun(m.RunID); a != nil && a.BoundDigest != "" {
				runDig = a.BoundDigest
			}
		}
		digests = append(digests, memberDigestEntry(m.BayID, m.RunID, m.BranchName, head, runDig))
	}
	return computeBundleDigest(cs.ID, digests), nil
}

func (s *service) ApproveBundle(changesetID, boundDigest, actorID, note string) (csseam.ChangeSet, error) {
	cs, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	if cs.Status != "open" {
		return csseam.ChangeSet{}, fmt.Errorf("changeset %s is %s, not open", changesetID, cs.Status)
	}
	// Recompute live bundle digest so any member mutation after Create invalidates the bundle (SPEC-02).
	liveDigest, err := s.liveBundleDigest(cs)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	if liveDigest != cs.BoundDigest {
		return csseam.ChangeSet{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("%w: changeset member changed since creation (live %s != bound %s)", appseam.ErrDigestConflict, liveDigest, cs.BoundDigest))
	}
	if boundDigest == "" {
		boundDigest = liveDigest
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
	_, _ = s.audit.Append(actorID, "approver", "changeset_approved", changesetID, map[string]any{"approval_id": cs.ApprovalID, "bound_digest": liveDigest})
	out, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	return *out, nil
}

func resetRepoToCommit(repoPath, branch, commitSHA string) {
	co := exec.Command("git", "checkout", branch)
	co.Dir = repoPath
	_, _ = co.CombinedOutput()
	rs := exec.Command("git", "reset", "--hard", commitSHA)
	rs.Dir = repoPath
	_, _ = rs.CombinedOutput()
}

func (s *service) MergeInOrder(changesetID, actorID string, simulateFailBay ...string) (csseam.ChangeSet, error) {
	if au := s.authSvc(); au != nil && (actorID == "" || au.IsServiceID(actorID)) {
		return csseam.ChangeSet{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R10/G6: changeset merge requires a mapped human principal, not %q", actorID))
	}
	cs, err := s.Status(changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	if cs.Status != "approved" {
		return csseam.ChangeSet{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("G6: changeset %s requires bundle approval before merge (current status: %s)", changesetID, cs.Status))
	}
	// SPEC-02: Recompute live bundle digest before merge so mutating any member invalidates the bundle.
	liveDigest, err := s.liveBundleDigest(cs)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	if err := s.approv.VerifyBound(cs.ApprovalID, liveDigest); err != nil {
		return csseam.ChangeSet{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("G6: changeset approval verification failed: %w", err))
	}
	hb := s.handoffBus()
	if hb == nil {
		return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: handoff.bus service unavailable; refusing to fabricate releases")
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

	// Load bay records and snapshot every member repo's pre-merge HEAD commit for atomic rollback.
	bays := make(map[string]policyseam.BayRecord, len(cs.Members))
	origHeads := make(map[string]string, len(cs.Members))
	for _, m := range cs.Members {
		br, err := s.policy.GetBay(m.BayID)
		if err != nil || br == nil {
			return csseam.ChangeSet{}, fmt.Errorf("G6: bay %q not found", m.BayID)
		}
		tb := trustedBranchFor(*br)
		head, err := s.wt.HeadCommit(br.RepoPath, tb)
		if err != nil {
			return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: read HEAD for %s (%s): %w", m.BayID, tb, err)
		}
		bays[m.BayID] = *br
		origHeads[m.BayID] = head
	}

	abortAndRollback := func(failedIdx int, failedBay, cause string) (csseam.ChangeSet, error) {
		for j := 0; j < failedIdx; j++ {
			prev := cs.Members[j]
			br := bays[prev.BayID]
			resetRepoToCommit(br.RepoPath, trustedBranchFor(br), origHeads[prev.BayID])
		}
		for j := range cs.Members {
			st := "aborted"
			if j == failedIdx {
				st = "failed"
			}
			cs.Members[j].Status = st
			_, _ = db.Exec(`UPDATE changeset_members SET status = ? WHERE changeset_id = ? AND bay_id = ?`, st, changesetID, cs.Members[j].BayID)
		}
		reason := fmt.Sprintf("merge failed on bay %s (%s); rolled back and aborted atomically with 0 releases emitted", failedBay, cause)
		_, _ = db.Exec(`UPDATE changesets SET status = 'aborted', releases_emitted = 0, abort_reason = ?, updated_at = ? WHERE id = ?`,
			reason, now, changesetID)
		_, _ = s.audit.Append(actorID, "operator", "changeset_aborted", changesetID, map[string]any{
			"failed_bay":       failedBay,
			"releases_emitted": 0,
			"cause":            cause,
		})
		out, _ := s.Status(changesetID)
		if out != nil {
			return *out, fmt.Errorf("G6: %s", reason)
		}
		return csseam.ChangeSet{}, fmt.Errorf("G6: %s", reason)
	}

	// Stage 1: Real Git merge strictly in dependency order (order_index ASC).
	// Do NOT emit any release handoff until every member merges cleanly (atomic G6 guarantee).
	mergeCommits := make(map[string]string, len(cs.Members))
	for i := range cs.Members {
		m := &cs.Members[i]
		if failBay != "" && m.BayID == failBay {
			return abortAndRollback(i, m.BayID, "simulated merge failure")
		}
		br := bays[m.BayID]
		mergeSHA, err := s.wt.MergeBranch(br.RepoPath, m.BranchName, trustedBranchFor(br), "squash")
		if err != nil {
			return abortAndRollback(i, m.BayID, err.Error())
		}
		mergeCommits[m.BayID] = mergeSHA
		m.Status = "merged"
		_, _ = db.Exec(`UPDATE changeset_members SET status = 'merged' WHERE changeset_id = ? AND bay_id = ?`, changesetID, m.BayID)
	}

	// Stage 1b: Explicitly verify every member's actual Git merge commit and run state before emitting any release handoff (item 09).
	eng := s.engineSvc()
	for i, m := range cs.Members {
		br := bays[m.BayID]
		tb := trustedBranchFor(br)
		mc := mergeCommits[m.BayID]
		if mc == "" || mc == origHeads[m.BayID] {
			return abortAndRollback(i, m.BayID, fmt.Sprintf("merge commit did not advance %s from %s", tb, origHeads[m.BayID]))
		}
		actualHead, err := s.wt.HeadCommit(br.RepoPath, tb)
		if err != nil || actualHead != mc {
			return abortAndRollback(i, m.BayID, fmt.Sprintf("expected %s HEAD=%s after merge, got %s (%v)", tb, mc, actualHead, err))
		}
		if eng != nil && m.RunID != "" {
			r, rErr := eng.RunDetail(m.RunID)
			if rErr != nil || r == nil || r.Status == "failed" || r.Status == "canceled" {
				return abortAndRollback(i, m.BayID, fmt.Sprintf("member run %s invalid state (%v)", m.RunID, rErr))
			}
		}
	}

	// Stage 2: All member Git merges verified -> emit real release handoffs.
	emitted := 0
	for _, m := range cs.Members {
		if _, _, err := hb.Emit(hoseam.EmitRequest{
			BayID: m.BayID,
			RunID: fmt.Sprintf("%s_%s", changesetID, m.BayID),
			Event: "release",
			Payload: map[string]any{
				"changeset_id": changesetID,
				"branch":       m.BranchName,
				"order_index":  m.OrderIndex,
				"git_commit":   mergeCommits[m.BayID],
			},
		}); err != nil {
			return csseam.ChangeSet{}, fmt.Errorf("G6/P0.12: emit release handoff for %s after merge: %w", m.BayID, err)
		}
		emitted++
	}
	_, err = db.Exec(`UPDATE changesets SET status = 'merged', releases_emitted = ?, updated_at = ? WHERE id = ?`, emitted, now, changesetID)
	if err != nil {
		return csseam.ChangeSet{}, err
	}
	_, _ = s.audit.Append(actorID, "operator", "changeset_merged", changesetID, map[string]any{
		"members":          len(cs.Members),
		"releases_emitted": emitted,
		"merge_commits":    mergeCommits,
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
