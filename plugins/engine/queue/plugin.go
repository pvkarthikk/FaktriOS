// Package enginequeue implements the engine.scheduler Cordis plugin managing
// Assembly Lines (F21, Q1-Q4), worktree allocation, approval/merge resumption,
// and Phase 3 local REST endpoints.
package enginequeue

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
	enginerunner "github.com/pvkarthikk/FaktriOS/plugins/engine/runner"
)

// Plugin provides engine.scheduler and mounts Phase 3 REST endpoints onto ipc.server.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "engine/queue" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(trustseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(wtseam.ServiceKey),
		cordis.Require(appseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Require(enginerunner.ServiceKey),
		cordis.Optional(schemaseam.ServiceKey),
		cordis.Optional(ipcseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	tr, _ := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	wt, _ := cordis.MustUse[wtseam.Pool](ctx, wtseam.ServiceKey)
	ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	run, _ := cordis.MustUse[*enginerunner.Runner](ctx, enginerunner.ServiceKey)

	s := &scheduler{
		ctx:       ctx,
		store:     st,
		policy:    pol,
		trust:     tr,
		loader:    ldr,
		wt:        wt,
		approv:    ap,
		auth:      au,
		audit:     aud,
		runner:    run,
		worktrees: map[string]*wtseam.Worktree{},
	}
	if _, err := ctx.Provide(engseam.ServiceKey, s); err != nil {
		return err
	}
	ctx.Effect(func() {
		s.mu.Lock()
		ids := make([]string, 0, len(s.worktrees))
		wts := make([]*wtseam.Worktree, 0, len(s.worktrees))
		for id, w := range s.worktrees {
			ids = append(ids, id)
			wts = append(wts, w)
		}
		s.mu.Unlock()
		for i, id := range ids {
			if r, err := s.RunDetail(id); err != nil || (r != nil && (r.Status == "awaiting_approval" || r.Status == "awaiting_pr_merge")) {
				continue
			}
			_ = s.wt.Release(wts[i])
		}
	})

	if srv, ok := cordis.Use[ipcseam.Server](ctx, ipcseam.ServiceKey); ok {
		s.registerRoutes(ctx, srv)
	}
	return nil
}

type scheduler struct {
	ctx       *cordis.Context
	store     storeseam.Store
	policy    policyseam.Service
	trust     trustseam.Service
	loader    mseam.Loader
	wt        wtseam.Pool
	approv    appseam.Service
	auth      authseam.Service
	audit     auditseam.Service
	runner    *enginerunner.Runner
	mu        sync.Mutex
	worktrees map[string]*wtseam.Worktree
	draining  map[string]bool
}

func newRunID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return "run_" + hex.EncodeToString(b[:])
}

func (s *scheduler) loadBayManifest(bayID string) (*policyseam.BayRecord, *mseam.Manifest, error) {
	bay, err := s.policy.GetBay(bayID)
	if err != nil {
		return nil, nil, err
	}
	if bay == nil {
		return nil, nil, fmt.Errorf("bay %q is not registered", bayID)
	}
	if bay.Status != "active" {
		return nil, nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("bay %q status is %q (awaiting admin approval)", bayID, bay.Status))
	}
	// Prefer trusted_branch manifest (S13) when available, falling back to stored baseline YAML.
	yamlBytes := []byte(bay.ManifestYAML)
	if raw, _, err := s.trust.ReadTrustedManifest(bayID); err == nil && len(raw) > 0 {
		yamlBytes = raw
	}
	lm, err := s.loader.LoadBytes(bay.ManifestPath, yamlBytes)
	if err != nil {
		return nil, nil, err
	}
	return bay, &lm.Manifest, nil
}

// effectiveMaxLines computes Q4: min(bay.assembly_lines.max_lines, ceiling.MaxAssemblyLinesPerBay).
func (s *scheduler) effectiveMaxLines(m *mseam.Manifest) int {
	bayMax := 1
	if m.Bay.Workspace != nil && m.Bay.Workspace.Strategy == "in-place" {
		return 1
	}
	if m.Bay.AssemblyLines != nil && m.Bay.AssemblyLines.MaxLines > 0 {
		bayMax = m.Bay.AssemblyLines.MaxLines
	}
	ceil := s.policy.Ceilings().MaxAssemblyLinesPerBay
	if ceil <= 0 {
		ceil = 4
	}
	if bayMax < ceil {
		return bayMax
	}
	return ceil
}

func (s *scheduler) countPendingQueued(bayID string) int {
	db, err := s.store.DB()
	if err != nil {
		return 0
	}
	var count int
	_ = db.QueryRow(`SELECT COUNT(1) FROM runs WHERE bay_id = ? AND (status = 'queued' OR status LIKE 'awaiting_merge:%')`, bayID).Scan(&count)
	return count
}

func (s *scheduler) countGlobalActiveLines() int {
	db, err := s.store.DB()
	if err != nil {
		return 0
	}
	var count int
	_ = db.QueryRow(`SELECT COUNT(1) FROM runs WHERE status IN ('running', 'awaiting_approval', 'awaiting_pr_merge')`).Scan(&count)
	return count
}

func (s *scheduler) wouldQueue(bayID string, m *mseam.Manifest, mode, qGate string) bool {
	if maxTotal := s.policy.Ceilings().MaxTotalAssemblyLines; maxTotal > 0 {
		if s.countGlobalActiveLines() >= maxTotal {
			return true
		}
	}
	maxLines := s.effectiveMaxLines(m)
	active, err := s.listRunsByStatuses(bayID, []string{"running", "awaiting_approval", "awaiting_pr_merge"})
	if err != nil {
		return false
	}
	usedLines := map[string]bool{}
	var blockingPRRun *engseam.Run
	var blockingActiveRun *engseam.Run
	for i := range active {
		if active[i].LineID != "" {
			usedLines[active[i].LineID] = true
		}
		if active[i].Status == "awaiting_pr_merge" && active[i].BranchName != "" {
			blockingPRRun = &active[i]
		} else if active[i].Status == "running" || active[i].Status == "awaiting_approval" || active[i].Status == "awaiting_pr_merge" {
			blockingActiveRun = &active[i]
		}
	}
	if mode != "parallel" {
		stackTarget := blockingPRRun
		if stackTarget == nil && blockingActiveRun != nil && blockingActiveRun.BranchName != "" {
			stackTarget = blockingActiveRun
		}
		if qGate == "stack" && stackTarget != nil {
			maxStack := 2
			if m.Bay.AssemblyLines != nil && m.Bay.AssemblyLines.MaxStackDepth > 0 {
				maxStack = m.Bay.AssemblyLines.MaxStackDepth
			}
			if stackTarget.StackDepth+1 <= maxStack && len(usedLines) < maxLines {
				return false
			}
		}
		return blockingPRRun != nil || blockingActiveRun != nil
	}
	return len(usedLines) >= maxLines
}

func (s *scheduler) Enqueue(req engseam.EnqueueRequest) (engseam.Run, error) {
	bay, m, err := s.loadBayManifest(req.BayID)
	if err != nil {
		return engseam.Run{}, err
	}
	mode := req.Mode
	if mode == "" {
		if m.Bay.AssemblyLines != nil && m.Bay.AssemblyLines.DefaultMode != "" {
			mode = m.Bay.AssemblyLines.DefaultMode
		} else {
			mode = "queue"
		}
	}
	if m.Bay.Workspace != nil && m.Bay.Workspace.Strategy == "in-place" && mode == "parallel" {
		return engseam.Run{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("F21: bay %q uses workspace.strategy 'in-place' and forbids parallel mode", bay.ID))
	}
	qGate := req.QueueGate
	if qGate == "" {
		if m.Bay.AssemblyLines != nil && m.Bay.AssemblyLines.QueueGate != "" {
			qGate = m.Bay.AssemblyLines.QueueGate
		} else {
			qGate = "wait-merge"
		}
	}
	if req.TriggerType == "" {
		req.TriggerType = "cli"
	}

	inputs := make(map[string]any, len(req.Inputs)+1)
	for k, v := range req.Inputs {
		inputs[k] = v
	}
	// Item 04 / SPEC-22: Validate non-handoff trigger payloads against top-level inputs schema BEFORE inserting into the queue.
	if len(m.Inputs) > 0 && !req.Preflight && !req.Simulate && req.TriggerType != "bay-handoff" && req.TriggerType != "handoff" && req.HandoffID == "" {
		if sch, ok := cordis.Use[schemaseam.Registry](s.ctx, schemaseam.ServiceKey); ok {
			if findings := sch.ValidateSchema(m.Inputs, inputs); len(findings) > 0 {
				var msgs []string
				for _, f := range findings {
					msgs = append(msgs, fmt.Sprintf("%s: %s", f.Path, f.Message))
				}
				return engseam.Run{}, exitcode.Wrap(exitcode.Contract, fmt.Errorf("inputs failed bay inputs schema validation: %s", strings.Join(msgs, "; ")))
			}
		}
	}

	// Item 05 / SPEC-14: Enforce min(assembly_lines.max_queue_depth, [security.limits].max_queue_depth_per_bay) BEFORE inserting into the queue.
	if !req.Simulate && !req.Preflight {
		ceilDepth := s.policy.Ceilings().MaxQueueDepthPerBay
		if ceilDepth <= 0 {
			ceilDepth = 50
		}
		maxDepth := ceilDepth
		if m.Bay.AssemblyLines != nil && m.Bay.AssemblyLines.MaxQueueDepth > 0 && m.Bay.AssemblyLines.MaxQueueDepth < maxDepth {
			maxDepth = m.Bay.AssemblyLines.MaxQueueDepth
		}
		if s.wouldQueue(bay.ID, m, mode, qGate) {
			if pending := s.countPendingQueued(bay.ID); pending >= maxDepth {
				return engseam.Run{}, exitcode.Wrap(exitcode.Budget, fmt.Errorf("429 queue_full: bay %q pending queue depth %d reached max_queue_depth %d", bay.ID, pending, maxDepth))
			}
		}
	}

	id := newRunID()
	rootID := req.RootRunID
	if rootID == "" {
		rootID = id
	}
	now := time.Now().UTC().Format(time.RFC3339)

	if req.Event != "" {
		if existing, ok := inputs["event"].(string); !ok || existing == "" {
			inputs["event"] = req.Event
		}
	}
	var inpOut map[string]any
	if len(inputs) > 0 {
		inpOut = inputs
	}

	run := engseam.Run{
		ID:             id,
		RootRunID:      rootID,
		BayID:          bay.ID,
		TriggerType:    req.TriggerType,
		Event:          req.Event,
		InitiatorID:    req.InitiatorID,
		GitAuthorEmail: req.GitAuthorEmail,
		HandoffID:      req.HandoffID,
		Mode:           mode,
		QueueGate:      qGate,
		BranchName:     req.BranchName,
		Status:         "queued",
		Inputs:         inpOut,
		CreatedAt:      now,
	}
	if err := s.insertRun(&run, req.Simulate, req.Preflight, req.Environment); err != nil {
		return engseam.Run{}, err
	}
	s.ctx.Emit(engseam.EventRun, engseam.RunEventPayload{
		RootRunID: run.RootRunID,
		RunID:     run.ID,
		BayID:     run.BayID,
		Kind:      "run_queued",
		Status:    "queued",
	})

	// Decide whether to start now or hold on queue/gate.
	if req.Simulate || req.Preflight {
		// Simulations and preflights run in an isolated ephemeral line without blocking the bay queue.
		if err := s.startRunNow(&run, bay, m, "sim-1", "", req.Simulate, req.Preflight, req.AutoApprove); err != nil {
			return run, err
		}
		return run, nil
	}

	return s.scheduleOrHold(&run, bay, m, req.AutoApprove)
}

func (s *scheduler) scheduleOrHold(run *engseam.Run, bay *policyseam.BayRecord, m *mseam.Manifest, autoApprove bool) (engseam.Run, error) {
	if maxTotal := s.policy.Ceilings().MaxTotalAssemblyLines; maxTotal > 0 {
		if s.countGlobalActiveLines() >= maxTotal {
			return *run, nil
		}
	}
	maxLines := s.effectiveMaxLines(m)
	active, err := s.listRunsByStatuses(bay.ID, []string{"running", "awaiting_approval", "awaiting_pr_merge"})
	if err != nil {
		return *run, err
	}
	usedLines := map[string]bool{}
	var blockingPRRun *engseam.Run
	var blockingActiveRun *engseam.Run
	for i := range active {
		if active[i].ID == run.ID {
			continue
		}
		if active[i].LineID != "" {
			usedLines[active[i].LineID] = true
		}
		if active[i].Status == "awaiting_pr_merge" && active[i].BranchName != "" {
			blockingPRRun = &active[i]
		} else if active[i].Status == "running" || active[i].Status == "awaiting_approval" || active[i].Status == "awaiting_pr_merge" {
			blockingActiveRun = &active[i]
		}
	}

	// Default serial queue mode (F21, Q1, P0.8).
	if run.Mode != "parallel" {
		stackTarget := blockingPRRun
		if stackTarget == nil && blockingActiveRun != nil && blockingActiveRun.BranchName != "" {
			stackTarget = blockingActiveRun
		}
		if run.QueueGate == "stack" && stackTarget != nil {
			maxStack := 2
			if m.Bay.AssemblyLines != nil && m.Bay.AssemblyLines.MaxStackDepth > 0 {
				maxStack = m.Bay.AssemblyLines.MaxStackDepth
			}
			if stackTarget.StackDepth+1 <= maxStack && len(usedLines) < maxLines {
				lineID := nextFreeLine(usedLines, maxLines)
				run.StackParentRunID = stackTarget.ID
				run.StackDepth = stackTarget.StackDepth + 1
				if err := s.startRunNow(run, bay, m, lineID, stackTarget.BranchName, false, false, autoApprove); err != nil {
					return *run, err
				}
				return *run, nil
			}
		}
		if blockingPRRun != nil {
			// Q1 wait-merge: hold queued task explicitly referencing the open PR run.
			run.Status = "awaiting_merge:" + blockingPRRun.ID
			_ = s.updateRun(run)
			return *run, nil
		}
		if blockingActiveRun != nil {
			// P0.8: Active run has NO open PR — stay queued instead of deadlocking on awaiting_merge!
			run.Status = "queued"
			_ = s.updateRun(run)
			return *run, nil
		}
		// No blocking run: start on line-1 immediately.
		if err := s.startRunNow(run, bay, m, "line-1", "", false, false, autoApprove); err != nil {
			return *run, err
		}
		return *run, nil
	}

	// Parallel mode (F21, Q4): allocate up to min(max_lines, ceiling).
	if len(usedLines) >= maxLines {
		run.Status = "queued"
		_ = s.updateRun(run)
		return *run, nil
	}
	lineID := nextFreeLine(usedLines, maxLines)
	if err := s.startRunNow(run, bay, m, lineID, "", false, false, autoApprove); err != nil {
		return *run, err
	}
	return *run, nil
}

func nextFreeLine(used map[string]bool, maxLines int) string {
	for i := 1; i <= maxLines; i++ {
		id := fmt.Sprintf("line-%d", i)
		if !used[id] {
			return id
		}
	}
	return fmt.Sprintf("line-%d", maxLines)
}

// checkStartAuthority implements Q3: re-verifies principal role and approval expiry right before starting.
func (s *scheduler) checkStartAuthority(run *engseam.Run) (cancelCode string, ok bool) {
	if run.InitiatorID != "" && !s.auth.IsServiceID(run.InitiatorID) {
		p, err := s.auth.GetPrincipal(run.InitiatorID)
		if err != nil || p == nil || !p.Enabled {
			return "principal_unauthorized", false
		}
		hasRole, err := s.auth.CheckRole(run.InitiatorID, authseam.RoleOperator, "bay", run.BayID)
		if err != nil || !hasRole {
			return "principal_unauthorized", false
		}
	}
	if run.ApprovalID != "" {
		a, err := s.approv.Get(run.ApprovalID)
		if err == nil && a != nil {
			if exp, err := time.Parse(time.RFC3339, a.ExpiresAt); err == nil && time.Now().UTC().After(exp) {
				return "approval_expired", false
			}
			if a.Status == "expired" || a.Status == "rejected" {
				return "approval_expired", false
			}
		}
	}
	return "", true
}

func (s *scheduler) startRunNow(run *engseam.Run, bay *policyseam.BayRecord, m *mseam.Manifest, lineID, stackBase string, simulate, preflight, autoApprove bool) error {
	// Q3 authority re-check at start time.
	if reason, ok := s.checkStartAuthority(run); !ok {
		run.Status = "canceled"
		run.CancelReason = reason
		run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		_ = s.updateRun(run)
		_, _ = s.audit.Append("svc_engine", "service", "run_canceled_q3", run.ID, map[string]any{"reason": reason, "bay_id": run.BayID})
		return nil
	}

	baseRef := bay.TrustedBranch
	if baseRef == "" {
		baseRef = "main"
	}
	if stackBase != "" {
		baseRef = stackBase
	}
	branchName := run.BranchName
	if branchName == "" {
		prefix := fmt.Sprintf("faktri/%s/", bay.ID)
		if m.Bay.Landing != nil && m.Bay.Landing.BranchPrefix != "" {
			prefix = m.Bay.Landing.BranchPrefix
		}
		branchName = prefix + run.ID
	}

	wt, err := s.wt.Acquire(bay.ID, bay.RepoPath, run.ID, lineID, baseRef, branchName)
	if err != nil {
		run.Status = "failed"
		run.CancelReason = err.Error()
		_ = s.updateRun(run)
		return err
	}

	run.LineID = lineID
	run.BranchName = wt.Branch
	run.Status = "running"
	run.StartedAt = time.Now().UTC().Format(time.RFC3339)
	_ = s.updateRun(run)

	s.mu.Lock()
	s.worktrees[run.ID] = wt
	s.mu.Unlock()

	execErr := s.runner.Execute(enginerunner.ExecuteOpts{
		Run:         run,
		Manifest:    m,
		Worktree:    wt,
		Simulate:    simulate,
		Preflight:   preflight,
		AutoApprove: autoApprove,
	})
	_ = s.updateRun(run)

	// Release worktree on terminal state (keep open while awaiting_approval or awaiting_pr_merge).
	if run.Status == "completed" || run.Status == "failed" || run.Status == "canceled" || run.Status == "rejected" {
		s.releaseWorktree(run.ID, wt)
		s.releaseBlockedAndDrain(run.BayID, run.ID)
	}
	return execErr
}

func (s *scheduler) releaseBlockedAndDrain(bayID, terminalRunID string) {
	if db, err := s.store.DB(); err == nil && terminalRunID != "" {
		_, _ = db.Exec(`UPDATE runs SET status = 'queued' WHERE bay_id = ? AND status = ?`, bayID, "awaiting_merge:"+terminalRunID)
	}
	s.mu.Lock()
	if s.draining == nil {
		s.draining = map[string]bool{}
	}
	if s.draining[bayID] {
		s.mu.Unlock()
		return
	}
	s.draining[bayID] = true
	s.mu.Unlock()

	defer func() {
		s.mu.Lock()
		delete(s.draining, bayID)
		s.mu.Unlock()
	}()
	_, _ = s.ProcessQueue(bayID)
}

func (s *scheduler) releaseWorktree(runID string, wt *wtseam.Worktree) {
	s.mu.Lock()
	if existing, ok := s.worktrees[runID]; ok {
		wt = existing
		delete(s.worktrees, runID)
	}
	s.mu.Unlock()
	if wt != nil {
		_ = s.wt.Release(wt)
	}
}

func (s *scheduler) getOrReopenWorktree(run *engseam.Run, bay *policyseam.BayRecord) (*wtseam.Worktree, error) {
	s.mu.Lock()
	wt, ok := s.worktrees[run.ID]
	s.mu.Unlock()
	if ok && wt != nil {
		return wt, nil
	}
	lineID := run.LineID
	if lineID == "" {
		lineID = "line-1"
	}
	existingPath := filepath.Join(s.store.HomeDir(), "worktrees", bay.ID, fmt.Sprintf("%s-%s", lineID, run.ID))
	if fi, err := os.Stat(existingPath); err == nil && fi.IsDir() {
		head, _ := s.wt.HeadCommit(bay.RepoPath, bay.TrustedBranch)
		wt = &wtseam.Worktree{
			BayID:      bay.ID,
			RunID:      run.ID,
			LineID:     lineID,
			RepoPath:   bay.RepoPath,
			Path:       existingPath,
			Branch:     run.BranchName,
			BaseRef:    bay.TrustedBranch,
			BaseCommit: head,
		}
		s.mu.Lock()
		s.worktrees[run.ID] = wt
		s.mu.Unlock()
		return wt, nil
	}
	baseRef := run.BranchName
	if baseRef == "" {
		baseRef = bay.TrustedBranch
	}
	wt, err := s.wt.Acquire(bay.ID, bay.RepoPath, run.ID, lineID, baseRef, run.BranchName)
	if err != nil {
		return nil, err
	}
	if head, err := s.wt.HeadCommit(bay.RepoPath, bay.TrustedBranch); err == nil {
		wt.BaseCommit = head
	}
	s.mu.Lock()
	s.worktrees[run.ID] = wt
	s.mu.Unlock()
	return wt, nil
}

func (s *scheduler) ResumeAfterApproval(runID string) (engseam.Run, error) {
	run, err := s.RunDetail(runID)
	if err != nil || run == nil {
		return engseam.Run{}, fmt.Errorf("run %q not found", runID)
	}
	bay, m, err := s.loadBayManifest(run.BayID)
	if err != nil {
		return *run, err
	}
	if run.ApprovalID != "" {
		if err := s.approv.VerifyBound(run.ApprovalID, run.BoundDigest); err != nil {
			return *run, err
		}
	}
	// P0.9: Mark paused human-gate stage(s) as passed before re-entering runner so approval never loops.
	if db, err := s.store.DB(); err == nil {
		for _, stg := range run.Stages {
			if stg.Status != "paused" {
				continue
			}
			isGate := stg.Role == "gate"
			if !isGate {
				for _, ms := range m.Flow {
					if ms.ID == stg.StageID {
						if hcfg, ok := m.Harnesses[ms.Harness]; ok && hcfg.Type == "human-gate" {
							isGate = true
						} else if ms.Harness == "human-gate" {
							isGate = true
						}
						break
					}
				}
			}
			if isGate {
				_, _ = db.Exec(`UPDATE run_stages SET status = 'passed' WHERE id = ?`, stg.ID)
			}
		}
		if refreshed, err := s.RunDetail(runID); err == nil && refreshed != nil {
			run = refreshed
		}
	}
	wt, err := s.getOrReopenWorktree(run, bay)
	if err != nil {
		return *run, err
	}
	run.Status = "running"
	_ = s.updateRun(run)

	execErr := s.runner.Execute(enginerunner.ExecuteOpts{
		Run:            run,
		Manifest:       m,
		Worktree:       wt,
		ResumeApproved: true,
	})
	_ = s.updateRun(run)
	if run.Status == "completed" || run.Status == "failed" || run.Status == "canceled" || run.Status == "rejected" {
		s.releaseWorktree(run.ID, wt)
		s.releaseBlockedAndDrain(run.BayID, run.ID)
	}
	return *run, execErr
}

func (s *scheduler) MarkPRMerged(runID, reviewerID string) (engseam.Run, error) {
	run, err := s.RunDetail(runID)
	if err != nil || run == nil {
		return engseam.Run{}, fmt.Errorf("run %q not found", runID)
	}
	// R10: Require a mapped human principal to merge (never a bot/service identity).
	if reviewerID == "" || s.auth.IsServiceID(reviewerID) {
		return *run, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R10: PR merge requires a mapped human reviewer, not %q", reviewerID))
	}
	if allow, _, err := s.auth.CanApprove(reviewerID, run.InitiatorID); err != nil || !allow {
		return *run, exitcode.Wrap(exitcode.Auth, fmt.Errorf("R10: reviewer %q cannot self-approve/merge under team profile", reviewerID))
	}
	bay, m, err := s.loadBayManifest(run.BayID)
	if err != nil {
		return *run, err
	}
	method := "squash"
	if m.Bay.Landing != nil && m.Bay.Landing.MergeMethod != "" {
		method = m.Bay.Landing.MergeMethod
	}
	// Release worktree (in-memory or persisted from an earlier CLI process) before merging branch on main repo.
	lineID := run.LineID
	if lineID == "" {
		lineID = "line-1"
	}
	s.releaseWorktree(run.ID, &wtseam.Worktree{
		RepoPath: bay.RepoPath,
		Path:     filepath.Join(s.store.HomeDir(), "worktrees", bay.ID, fmt.Sprintf("%s-%s", lineID, run.ID)),
	})
	if _, err := s.wt.MergeBranch(bay.RepoPath, run.BranchName, bay.TrustedBranch, method); err != nil {
		return *run, fmt.Errorf("merge PR branch %s: %w", run.BranchName, err)
	}
	_, _ = s.audit.Append(reviewerID, "approver", "pr_merged", run.ID, map[string]any{"branch": run.BranchName, "bay_id": run.BayID})

	// Mark the paused land stage as passed so post-land stages (release) execute next.
	if db, err := s.store.DB(); err == nil {
		_, _ = db.Exec(`UPDATE run_stages SET status = 'passed' WHERE run_id = ? AND role = 'land' AND status = 'paused'`, run.ID)
	}
	run, _ = s.RunDetail(runID)

	// Reopen worktree on merged trusted_branch to run post-land stages (e.g., release).
	wt, err := s.wt.Acquire(bay.ID, bay.RepoPath, run.ID, run.LineID, bay.TrustedBranch, run.BranchName+"-post")
	if err != nil {
		return *run, err
	}
	run.Status = "running"
	_ = s.updateRun(run)

	execErr := s.runner.Execute(enginerunner.ExecuteOpts{
		Run:          run,
		Manifest:     m,
		Worktree:     wt,
		ResumeMerged: true,
	})
	_ = s.updateRun(run)
	s.releaseWorktree(run.ID, wt)

	// Release any awaiting_merge:<runID> tasks in the bay queue (Q1)!
	s.releaseBlockedAndDrain(run.BayID, run.ID)
	return *run, execErr
}

func (s *scheduler) ProcessQueue(bayID string) ([]engseam.Run, error) {
	bay, m, err := s.loadBayManifest(bayID)
	if err != nil {
		return nil, err
	}
	queued, err := s.listRunsByStatuses(bayID, []string{"queued"})
	if err != nil {
		return nil, err
	}
	var started []engseam.Run
	for i := range queued {
		r, err := s.scheduleOrHold(&queued[i], bay, m, false)
		started = append(started, r)
		if err != nil {
			return started, err
		}
		if r.Status == "queued" || strings.HasPrefix(r.Status, "awaiting_merge:") {
			break
		}
	}
	return started, nil
}

func (s *scheduler) finalizeTerminal(runID, status, eventKind, reason string) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	var bayID, rootRunID, lineID string
	_ = db.QueryRow(`SELECT bay_id, root_run_id, line_id FROM runs WHERE id = ?`, runID).Scan(&bayID, &rootRunID, &lineID)
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := db.Exec(`UPDATE runs SET status = ?, cancel_reason = ?, finished_at = ? WHERE id = ? AND status NOT IN ('completed', 'failed', 'canceled', 'rejected')`, status, reason, now, runID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("run %q not found or already terminal", runID)
	}
	var fallbackWT *wtseam.Worktree
	if bayID != "" {
		if bay, _, bErr := s.loadBayManifest(bayID); bErr == nil && bay != nil {
			if lineID == "" {
				lineID = "line-1"
			}
			fallbackWT = &wtseam.Worktree{
				BayID:    bay.ID,
				RunID:    runID,
				LineID:   lineID,
				RepoPath: bay.RepoPath,
				Path:     filepath.Join(s.store.HomeDir(), "worktrees", bay.ID, fmt.Sprintf("%s-%s", lineID, runID)),
			}
		}
	}
	s.releaseWorktree(runID, fallbackWT)
	s.ctx.Emit(engseam.EventRun, engseam.RunEventPayload{
		RootRunID: rootRunID,
		RunID:     runID,
		BayID:     bayID,
		Kind:      eventKind,
		Status:    status,
		Detail:    map[string]any{"reason": reason},
	})
	if bayID != "" {
		s.releaseBlockedAndDrain(bayID, runID)
	}
	return nil
}

func (s *scheduler) Cancel(runID, reason string) error {
	return s.finalizeTerminal(runID, "canceled", "run_canceled", reason)
}

func (s *scheduler) Reject(runID, reason string) error {
	if strings.TrimSpace(reason) == "" {
		reason = "approval_rejected"
	}
	return s.finalizeTerminal(runID, "rejected", "run_rejected", reason)
}

func (s *scheduler) QueueStatus(bayID string) (engseam.QueueView, error) {
	_, m, err := s.loadBayManifest(bayID)
	maxLines := 1
	if err == nil {
		maxLines = s.effectiveMaxLines(m)
	}
	// Query active, queued, and awaiting_merge rows directly with stable FIFO ordering (rowid ASC)
	// and no 100-row cap, while keeping ListRuns newest-first for run history (Item 3).
	active, err := s.listRunsByStatuses(bayID, []string{"running", "awaiting_approval", "awaiting_pr_merge"})
	if err != nil {
		return engseam.QueueView{}, err
	}
	queued, err := s.listRunsByStatuses(bayID, []string{"queued"})
	if err != nil {
		return engseam.QueueView{}, err
	}
	awaiting, err := s.listAwaitingMergeRuns(bayID)
	if err != nil {
		return engseam.QueueView{}, err
	}
	return engseam.QueueView{
		BayID:         bayID,
		MaxLines:      maxLines,
		ActiveLines:   active,
		QueuedRuns:    queued,
		AwaitingMerge: awaiting,
	}, nil
}

func (s *scheduler) RunDetail(runID string) (*engseam.Run, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	row := db.QueryRow(`SELECT id, root_run_id, bay_id, trigger_type, initiator_id, git_author_email, handoff_id,
		mode, queue_gate, stack_parent_run_id, stack_depth, line_id, branch_name, pr_url, status, cancel_reason,
		bound_digest, approval_id, cost_usd, conflict_retries, inputs_json, outputs_json, created_at, started_at, finished_at
		FROM runs WHERE id = ?`, runID)
	r, err := scanRun(row)
	if err != nil || r == nil {
		return r, err
	}
	rows, err := db.Query(`SELECT id, run_id, stage_id, role, status, attempt, exit_code, cost_usd, logs, started_at, finished_at
		FROM run_stages WHERE run_id = ? ORDER BY rowid ASC`, runID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var sr engseam.StageRecord
			if rows.Scan(&sr.ID, &sr.RunID, &sr.StageID, &sr.Role, &sr.Status, &sr.Attempt, &sr.ExitCode, &sr.CostUSD, &sr.Logs, &sr.StartedAt, &sr.FinishedAt) == nil {
				r.Stages = append(r.Stages, sr)
			}
		}
	}
	return r, nil
}

func (s *scheduler) ListRuns(bayID string, limit int) ([]engseam.Run, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 50
	}
	q := `SELECT id, root_run_id, bay_id, trigger_type, initiator_id, git_author_email, handoff_id,
		mode, queue_gate, stack_parent_run_id, stack_depth, line_id, branch_name, pr_url, status, cancel_reason,
		bound_digest, approval_id, cost_usd, conflict_retries, inputs_json, outputs_json, created_at, started_at, finished_at
		FROM runs`
	var args []any
	if bayID != "" {
		q += ` WHERE bay_id = ?`
		args = append(args, bayID)
	}
	q += ` ORDER BY rowid DESC LIMIT ?`
	args = append(args, limit)
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engseam.Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *scheduler) listRunsByStatuses(bayID string, statuses []string) ([]engseam.Run, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	ph := make([]string, len(statuses))
	args := []any{bayID}
	for i, st := range statuses {
		ph[i] = "?"
		args = append(args, st)
	}
	q := fmt.Sprintf(`SELECT id, root_run_id, bay_id, trigger_type, initiator_id, git_author_email, handoff_id,
		mode, queue_gate, stack_parent_run_id, stack_depth, line_id, branch_name, pr_url, status, cancel_reason,
		bound_digest, approval_id, cost_usd, conflict_retries, inputs_json, outputs_json, created_at, started_at, finished_at
		FROM runs WHERE bay_id = ? AND status IN (%s) ORDER BY rowid ASC`, strings.Join(ph, ","))
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engseam.Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *scheduler) listAwaitingMergeRuns(bayID string) ([]engseam.Run, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT id, root_run_id, bay_id, trigger_type, initiator_id, git_author_email, handoff_id,
		mode, queue_gate, stack_parent_run_id, stack_depth, line_id, branch_name, pr_url, status, cancel_reason,
		bound_digest, approval_id, cost_usd, conflict_retries, inputs_json, outputs_json, created_at, started_at, finished_at
		FROM runs WHERE bay_id = ? AND status LIKE 'awaiting_merge:%' ORDER BY rowid ASC`, bayID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []engseam.Run
	for rows.Next() {
		r, err := scanRun(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *r)
	}
	return out, rows.Err()
}

func (s *scheduler) Logs(runID, stageID string) (string, error) {
	r, err := s.RunDetail(runID)
	if err != nil {
		return "", err
	}
	if r == nil {
		return "", fmt.Errorf("run %q not found", runID)
	}
	var sb strings.Builder
	for _, st := range r.Stages {
		if stageID != "" && st.StageID != stageID {
			continue
		}
		sb.WriteString(fmt.Sprintf("=== stage %s (role=%s attempt=%d status=%s exit=%d) ===\n%s\n",
			st.StageID, st.Role, st.Attempt, st.Status, st.ExitCode, st.Logs))
	}
	return sb.String(), nil
}

func (s *scheduler) insertRun(r *engseam.Run, simulate, preflight bool, env string) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	inp, _ := json.Marshal(r.Inputs)
	outp, _ := json.Marshal(r.Outputs)
	simI, preI := 0, 0
	if simulate {
		simI = 1
	}
	if preflight {
		preI = 1
	}
	_, err = db.Exec(`INSERT INTO runs
		(id, root_run_id, bay_id, trigger_type, initiator_id, git_author_email, handoff_id,
		 mode, queue_gate, stack_parent_run_id, stack_depth, line_id, branch_name, pr_url,
		 status, cancel_reason, bound_digest, approval_id, cost_usd, conflict_retries,
		 inputs_json, outputs_json, simulate, preflight, environment, created_at, started_at, finished_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ID, r.RootRunID, r.BayID, r.TriggerType, r.InitiatorID, r.GitAuthorEmail, r.HandoffID,
		r.Mode, r.QueueGate, r.StackParentRunID, r.StackDepth, r.LineID, r.BranchName, r.PRURL,
		r.Status, r.CancelReason, r.BoundDigest, r.ApprovalID, r.CostUSD, r.ConflictRetries,
		string(inp), string(outp), simI, preI, env, r.CreatedAt, r.StartedAt, r.FinishedAt)
	return err
}

func (s *scheduler) updateRun(r *engseam.Run) error {
	db, err := s.store.DB()
	if err != nil {
		return err
	}
	outp, _ := json.Marshal(r.Outputs)
	_, err = db.Exec(`UPDATE runs SET
		stack_parent_run_id=?, stack_depth=?, line_id=?, branch_name=?, pr_url=?, status=?,
		cancel_reason=?, bound_digest=?, approval_id=?, cost_usd=?, conflict_retries=?,
		outputs_json=?, started_at=?, finished_at=? WHERE id=?`,
		r.StackParentRunID, r.StackDepth, r.LineID, r.BranchName, r.PRURL, r.Status,
		r.CancelReason, r.BoundDigest, r.ApprovalID, r.CostUSD, r.ConflictRetries,
		string(outp), r.StartedAt, r.FinishedAt, r.ID)
	return err
}

type scanner interface {
	Scan(dest ...any) error
}

func scanRun(sc scanner) (*engseam.Run, error) {
	var r engseam.Run
	var inpJSON, outJSON string
	err := sc.Scan(&r.ID, &r.RootRunID, &r.BayID, &r.TriggerType, &r.InitiatorID, &r.GitAuthorEmail, &r.HandoffID,
		&r.Mode, &r.QueueGate, &r.StackParentRunID, &r.StackDepth, &r.LineID, &r.BranchName, &r.PRURL,
		&r.Status, &r.CancelReason, &r.BoundDigest, &r.ApprovalID, &r.CostUSD, &r.ConflictRetries,
		&inpJSON, &outJSON, &r.CreatedAt, &r.StartedAt, &r.FinishedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(inpJSON), &r.Inputs)
	_ = json.Unmarshal([]byte(outJSON), &r.Outputs)
	if ev, ok := r.Inputs["event"].(string); ok && ev != "" {
		r.Event = ev
	}
	return &r, nil
}

func (s *scheduler) registerRoutes(ctx *cordis.Context, srv ipcseam.Server) {
	writeJSON := func(w http.ResponseWriter, code int, v any) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(v)
	}
	ctx.Effect(srv.RegisterRoute("GET /api/v1/bays/{id}/runs", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer, ScopeType: "bay"}, func(w http.ResponseWriter, r *http.Request) {
		runs, err := s.ListRuns(r.PathValue("id"), 50)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, runs)
	}))
	ctx.Effect(srv.RegisterRoute("POST /api/v1/bays/{id}/runs", ipcseam.RoutePolicy{MinRole: authseam.RoleOperator, ScopeType: "bay"}, func(w http.ResponseWriter, r *http.Request) {
		var req engseam.EnqueueRequest
		_ = json.NewDecoder(r.Body).Decode(&req)
		req.BayID = r.PathValue("id")
		run, err := s.Enqueue(req)
		if err != nil {
			status := http.StatusBadRequest
			if strings.Contains(err.Error(), "queue_full") {
				status = http.StatusTooManyRequests
			}
			writeJSON(w, status, map[string]any{"error": err.Error(), "run": run})
			return
		}
		writeJSON(w, http.StatusOK, run)
	}))
	ctx.Effect(srv.RegisterRoute("GET /api/v1/bays/{id}/queue", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer, ScopeType: "bay"}, func(w http.ResponseWriter, r *http.Request) {
		qv, err := s.QueueStatus(r.PathValue("id"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, qv)
	}))
	ctx.Effect(srv.RegisterRoute("DELETE /api/v1/bays/{id}/queue/{run_id}", ipcseam.RoutePolicy{MinRole: authseam.RoleOperator, ScopeType: "bay"}, func(w http.ResponseWriter, r *http.Request) {
		if err := s.Cancel(r.PathValue("run_id"), "canceled_by_user"); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"canceled": true})
	}))
	ctx.Effect(srv.RegisterRoute("GET /api/v1/runs/{id}", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, r *http.Request) {
		run, err := s.RunDetail(r.PathValue("id"))
		if err != nil || run == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "run not found"})
			return
		}
		writeJSON(w, http.StatusOK, run)
	}))
	ctx.Effect(srv.RegisterRoute("POST /api/v1/runs/{id}/cancel", ipcseam.RoutePolicy{MinRole: authseam.RoleOperator}, func(w http.ResponseWriter, r *http.Request) {
		if err := s.Cancel(r.PathValue("id"), "canceled_by_user"); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]bool{"canceled": true})
	}))
	ctx.Effect(srv.RegisterRoute("GET /api/v1/approvals", ipcseam.RoutePolicy{MinRole: authseam.RoleViewer}, func(w http.ResponseWriter, r *http.Request) {
		list, err := s.approv.List(r.URL.Query().Get("bay"), r.URL.Query().Get("status"))
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, list)
	}))
	ctx.Effect(srv.RegisterRoute("POST /api/v1/approvals/{id}/decision", ipcseam.RoutePolicy{MinRole: authseam.RoleApprover}, func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Decision    string `json:"decision"`
			BoundDigest string `json:"bound_digest"`
			ActorID     string `json:"actor_id"`
			Note        string `json:"note"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid json"})
			return
		}
		apr, err := s.approv.Decide(r.PathValue("id"), body.BoundDigest, body.ActorID, body.Decision == "approve", body.Note)
		if err != nil {
			code := http.StatusForbidden
			if errors.Is(err, appseam.ErrDigestConflict) {
				code = http.StatusConflict
			}
			writeJSON(w, code, map[string]string{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, apr)
	}))
}
