// Package enginerunner executes a single Bay run DAG: build -> N5 path check -> verify (with F2 repair loop)
// -> combined run_review (R1/S16) -> rebase check (Q2) -> land (F1/R10/R11) -> release.
package enginerunner

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/whenexpr"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
	enginerepair "github.com/pvkarthikk/FaktriOS/plugins/engine/repair"
	"gopkg.in/yaml.v3"
)

// ServiceKey names the single-run executor inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "engine.runner"

// Plugin provides engine.runner consumed by engine/queue.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "engine/runner" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(wtseam.ServiceKey),
		cordis.Require(sbseam.ServiceKey),
		cordis.Require(hseam.ServiceKey),
		cordis.Require(appseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Require(redactseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(enginerepair.ServiceKey),
		cordis.Optional(schemaseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	wt, _ := cordis.MustUse[wtseam.Pool](ctx, wtseam.ServiceKey)
	sb, _ := cordis.MustUse[sbseam.Runner](ctx, sbseam.ServiceKey)
	hr, _ := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	red, _ := cordis.MustUse[redactseam.Scrubber](ctx, redactseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	rep, _ := cordis.MustUse[*enginerepair.Writer](ctx, enginerepair.ServiceKey)
	_, err := ctx.Provide(ServiceKey, &Runner{
		ctx:    ctx,
		store:  st,
		wt:     wt,
		sb:     sb,
		harness: hr,
		approv: ap,
		auth:   au,
		audit:  aud,
		redact: red,
		ks:     ks,
		repair: rep,
	})
	return err
}

// Runner executes stages for a single bay run.
type Runner struct {
	ctx     *cordis.Context
	store   storeseam.Store
	wt      wtseam.Pool
	sb      sbseam.Runner
	harness hseam.Registry
	approv  appseam.Service
	auth    authseam.Service
	audit   auditseam.Service
	redact  redactseam.Scrubber
	ks      ksseam.Store
	repair  *enginerepair.Writer
	schemas schemaseam.Registry
	nowFn   func() time.Time
	sleepFn func(ctx context.Context, d time.Duration) error
}

// SetClock overrides time.Now and sleep backoff for deterministic tests (Item 2).
func (r *Runner) SetClock(nowFn func() time.Time, sleepFn func(ctx context.Context, d time.Duration) error) {
	r.nowFn = nowFn
	r.sleepFn = sleepFn
}

func (r *Runner) now() time.Time {
	if r.nowFn != nil {
		return r.nowFn()
	}
	return time.Now()
}

func (r *Runner) waitBackoff(ctx context.Context, d time.Duration) error {
	if r.sleepFn != nil {
		return r.sleepFn(ctx, d)
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

// RetryBackoff returns the SPEC-19 exponential backoff for zero-indexed retry attempt:
// 5s, 10s, 20s, 40s, capped at 60s maximum.
func RetryBackoff(retryIndex int) time.Duration {
	if retryIndex < 0 {
		retryIndex = 0
	}
	d := 5 * time.Second
	for i := 0; i < retryIndex && d < 60*time.Second; i++ {
		d *= 2
	}
	if d > 60*time.Second {
		return 60 * time.Second
	}
	return d
}

// ExecuteOpts controls partial/resumed execution of a run.
type ExecuteOpts struct {
	Ctx            context.Context
	Run            *engseam.Run
	Manifest       *mseam.Manifest
	Worktree       *wtseam.Worktree
	Simulate       bool
	Preflight      bool
	ResumeApproved bool
	ResumeMerged   bool
	AutoApprove    bool
}

func (r *Runner) isTerminalInDB(runID string) (string, bool) {
	db, err := r.store.DB()
	if err != nil {
		return "", false
	}
	var st string
	if db.QueryRow(`SELECT status FROM runs WHERE id = ?`, runID).Scan(&st) != nil {
		return "", false
	}
	switch st {
	case "completed", "failed", "canceled", "rejected":
		return st, true
	default:
		return st, false
	}
}

func isRetryableTransientFailure(stage mseam.Stage, adapter hseam.Adapter, res hseam.Result, stageErr error) bool {
	if stage.Retries <= 0 || stage.Role == "gate" || res.TimedOut || res.Paused {
		return false
	}
	// Never automatically replay irreversible side-effect stages unless the adapter explicitly opts in.
	if isSideEffectRole(stage.Role) {
		ir, ok := adapter.(hseam.IdempotentRetryer)
		if !ok || !ir.SupportsIdempotentRetry() {
			return false
		}
	}
	if res.ExitCode == 75 || res.Transient || hseam.IsTransientError(stageErr) {
		return true
	}
	return false
}

// Execute runs the stage DAG, handling repair loops, N5 path protection, combined run_review, Q2 rebase, and landing.
func (r *Runner) Execute(opts ExecuteOpts) error {
	run := opts.Run
	m := opts.Manifest
	wt := opts.Worktree
	inputsPath, _ := r.repair.WriteInputs(wt.Path, run.Inputs)

	// Determine already-passed, skipped, and paused stages when resuming after approval or PR merge.
	passedStages := map[string]bool{}
	skippedStages := map[string]bool{}
	pausedGateStages := map[string]string{} // stageID -> run_stages.id
	stageStatuses := map[string]string{}
	for _, stg := range run.Stages {
		stageStatuses[stg.StageID] = stg.Status
		switch stg.Status {
		case "passed":
			passedStages[stg.StageID] = true
			delete(pausedGateStages, stg.StageID)
		case "skipped", "simulated_skipped":
			skippedStages[stg.StageID] = true
		case "paused":
			pausedGateStages[stg.StageID] = stg.ID
		}
	}

	// P1.21 / R4: Apply active evolution trial overlay in memory (never touches repo faktri.yml, S13).
	if !opts.Simulate && !opts.Preflight {
		if propID := r.applyTrialOverlay(run, m); propID != "" {
			_, _ = r.audit.Append("svc_evolve", "service", "evolve_trial_overlay_applied", run.ID, map[string]any{
				"bay_id":      m.Bay.ID,
				"proposal_id": propID,
			})
		}
	}

	// Build stage index by ID for repair loop target lookup and S4 verify presence check.
	stageByID := map[string]mseam.Stage{}
	hasVerifyStage := false
	for _, s := range m.Flow {
		stageByID[s.ID] = s
		if s.Role == "verify" {
			hasVerifyStage = true
		}
	}

	reviewCreated := opts.ResumeApproved || opts.ResumeMerged
	for idx := 0; idx < len(m.Flow); idx++ {
		stage := m.Flow[idx]
		if passedStages[stage.ID] {
			continue
		}
		hType := stage.Harness
		if cfg, ok := m.Harnesses[stage.Harness]; ok && cfg.Type != "" {
			hType = cfg.Type
		}
		// P0.9: When resuming after approval, advance past a previously paused human-gate stage instead of looping.
		if opts.ResumeApproved && (stage.Role == "gate" || hType == "human-gate") {
			if stgRowID, isPaused := pausedGateStages[stage.ID]; isPaused {
				if db, err := r.store.DB(); err == nil {
					_, _ = db.Exec(`UPDATE run_stages SET status = 'passed' WHERE id = ?`, stgRowID)
				}
				passedStages[stage.ID] = true
				stageStatuses[stage.ID] = "passed"
				delete(pausedGateStages, stage.ID)
				continue
			}
		}

		// N12: Simulation or preflight stops before land / release / deploy / rollback.
		if (opts.Simulate || opts.Preflight) && isSideEffectRole(stage.Role) {
			r.recordStage(run, stage, 1, "simulated_skipped", 0, 0, "skipped in simulation/preflight mode (N12)")
			skippedStages[stage.ID] = true
			stageStatuses[stage.ID] = "simulated_skipped"
			continue
		}

		// N13 / P0.6: Skip propagation honoring needs_policy (all-succeeded vs allow-skipped).
		if shouldSkipFromNeeds(stage, passedStages, skippedStages) {
			r.recordStage(run, stage, 1, "skipped", 0, 0, "skipped because upstream dependency was skipped (N13)")
			skippedStages[stage.ID] = true
			stageStatuses[stage.ID] = "skipped"
			continue
		}

		// P0.6: Evaluate stage `when` expression safely before execution.
		if strings.TrimSpace(stage.When) != "" {
			okWhen, err := whenexpr.Eval(stage.When, buildStageWhenVars(run, m, stageStatuses))
			if err != nil {
				r.recordStage(run, stage, 1, "failed", exitcode.Manifest, 0, fmt.Sprintf("invalid stage when expression %q: %v", stage.When, err))
				run.Status = "failed"
				run.CancelReason = "invalid_when_expression"
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			if !okWhen {
				r.recordStage(run, stage, 1, "skipped", 0, 0, fmt.Sprintf("skipped by when condition: %s", stage.When))
				skippedStages[stage.ID] = true
				stageStatuses[stage.ID] = "skipped"
				continue
			}
		}

		// S4 / N13: Require at least one executed passing verify stage before land/release/deploy.
		if !opts.Simulate && !opts.Preflight && hasVerifyStage && (stage.Role == "land" || stage.Role == "release" || stage.Role == "deploy") {
			anyVerifyPassed := false
			for _, stg := range m.Flow {
				if stg.Role == "verify" && passedStages[stg.ID] {
					anyVerifyPassed = true
					break
				}
			}
			if !anyVerifyPassed {
				msg := fmt.Sprintf("S4: cannot execute %s stage %q without at least one executed passing verify stage", stage.Role, stage.ID)
				r.recordStage(run, stage, 1, "failed", exitcode.Auth, 0, msg)
				run.Status = "failed"
				run.CancelReason = "s4_missing_verify"
				return exitcode.Wrap(exitcode.Auth, fmt.Errorf("%s", msg))
			}
		}

		// P1.15 / G3: Enforce bay.preflight.require_all_pass before executing any release stage.
		if !opts.Simulate && !opts.Preflight && stage.Role == "release" && m.Bay.Preflight != nil && m.Bay.Preflight.RequireAllPass {
			if pf, ok := cordis.Use[pfseam.Runner](r.ctx, pfseam.ServiceKey); ok {
				rep, pfErr := pf.Run(m.Bay.ID, run.BranchName, nil, nil)
				if pfErr != nil || !rep.AllPassed {
					msg := fmt.Sprintf("G3 preflight require_all_pass failed: %s", rep.Summary)
					if pfErr != nil {
						msg = fmt.Sprintf("G3 preflight require_all_pass error: %v", pfErr)
					}
					_, _ = r.audit.Append("svc_preflight", "service", "preflight_gate_blocked", run.ID, map[string]any{
						"bay_id":  m.Bay.ID,
						"stage":   stage.ID,
						"summary": rep.Summary,
					})
					r.recordStage(run, stage, 1, "failed", exitcode.Runtime, 0, msg)
					run.Status = "failed"
					run.CancelReason = "preflight_failed"
					return exitcode.Wrap(exitcode.Runtime, fmt.Errorf("%s", msg))
				}
			}
		}

		// Before entering land/release/deploy, enforce combined run_review (R1, S16) if not yet approved.
		if !opts.Simulate && !opts.Preflight && !reviewCreated && (stage.Role == "land" || stage.Role == "release" || stage.Role == "deploy") {
			needsReview := m.Bay.Review == nil || m.Bay.Review.Mode != "none"
			if needsReview {
				digest, _ := r.computeBoundDigest(wt, m, run)
				run.BoundDigest = digest
				if opts.AutoApprove {
					reviewCreated = true
				} else {
					inits := r.collectInitiators(run)
					apr, err := r.approv.CreateCombined(appseam.CreateRequest{
						RunID:        run.ID,
						BayID:        run.BayID,
						Kind:         "run_review",
						BoundDigest:  digest,
						InitiatorIDs: inits,
					})
					if err != nil {
						return err
					}
					run.ApprovalID = apr.ID
					run.Status = "awaiting_approval"
					r.emitEvent(run, stage.ID, "run_paused", "awaiting_approval", 0, map[string]any{"approval_id": apr.ID, "bound_digest": digest})
					return nil
				}
			}
		}

		// When resuming into land after approval, verify S16 bound_digest and handle Q2 rebase if base moved.
		if !opts.Simulate && !opts.Preflight && stage.Role == "land" && run.ApprovalID != "" && !opts.ResumeMerged {
			if err := r.approv.VerifyBound(run.ApprovalID, run.BoundDigest); err != nil {
				run.Status = "failed"
				run.CancelReason = err.Error()
				return err
			}
			// Q2: Check if trusted_branch moved since baseCommit; if so, rebase!
			targetBranch := "main"
			if m.Bay.Repo != nil && m.Bay.Repo.TrustedBranch != "" {
				targetBranch = m.Bay.Repo.TrustedBranch
			}
			if curHead, err := r.wt.HeadCommit(wt.RepoPath, targetBranch); err == nil && wt.BaseCommit != "" && curHead != wt.BaseCommit {
				onConflict := "rebase"
				maxRetries := 2
				if m.Bay.AssemblyLines != nil {
					if m.Bay.AssemblyLines.OnConflict != "" {
						onConflict = m.Bay.AssemblyLines.OnConflict
					}
					if m.Bay.AssemblyLines.MaxConflictRetries != nil {
						maxRetries = *m.Bay.AssemblyLines.MaxConflictRetries
					}
				}
				if onConflict == "fail" {
					run.Status = "failed"
					run.CancelReason = "base_conflict"
					return fmt.Errorf("base_conflict: base branch %s advanced", targetBranch)
				}
				reb, err := r.wt.Rebase(wt, targetBranch)
				if err != nil {
					return err
				}
				if !reb.Clean {
					run.ConflictRetries++
					_, _ = r.repair.WriteConflictFeedback(wt.Path, enginerepair.ConflictFeedback{
						RunID:         run.ID,
						BaseBranch:    targetBranch,
						Retry:         run.ConflictRetries,
						ConflictFiles: reb.ConflictFiles,
						Message:       reb.Message,
					})
					if run.ConflictRetries > maxRetries {
						run.Status = "failed"
						run.CancelReason = "base_conflict"
						return fmt.Errorf("base_conflict: rebase failed after %d retries on %v", run.ConflictRetries, reb.ConflictFiles)
					}
					run.Status = "queued"
					run.CancelReason = "conflict_requeued"
					r.emitEvent(run, stage.ID, "run_queued", "queued", 0, map[string]any{"conflict_files": reb.ConflictFiles, "retry": run.ConflictRetries})
					return nil
				}
				// Clean rebase: update BaseCommit, re-verify, and recompute bound_digest (Q2).
				wt.BaseCommit = curHead
				newDigest, _ := r.computeBoundDigest(wt, m, run)
				run.BoundDigest = newDigest
				_ = r.approv.UpdateDigest(run.ApprovalID, newDigest)
				// Re-run verify stages after clean rebase.
				for _, vs := range m.Flow {
					if vs.Role == "verify" {
						if err := r.runSingleStage(run, m, wt, vs, inputsPath, 2, opts.Simulate || opts.Preflight); err != nil {
							run.Status = "failed"
							return err
						}
					}
				}
			}
		}

		// Execute the stage with F2 repair loop support on verify stages.
		execCtx := opts.Ctx
		if execCtx == nil {
			execCtx = context.Background()
		}
		var hcfg mseam.Harness
		if cfg, ok := m.Harnesses[stage.Harness]; ok {
			hcfg = cfg
		}
		stageTimeout := parseDuration(stage.Timeout)
		if stageTimeout <= 0 {
			stageTimeout = parseDuration(hcfg.Timeout)
		}
		stageStart := r.now()
		maxRounds := 0
		if stage.Repair != nil && stage.Repair.MaxRounds > 0 {
			maxRounds = stage.Repair.MaxRounds
		}
		attempt := 1
		retryCount := 0
		repairRound := 0
		for {
			// Run pre-stage waterfall (Q3, artifacts, pause, etc.).
			hook := &engseam.StageHookPayload{
				Run:      run,
				Stage:    stage,
				Manifest: m,
				Workdir:  wt.Path,
				Attempt:  attempt,
				Simulate: opts.Simulate || opts.Preflight,
			}
			_, err := r.ctx.DispatchWaterfall(engseam.EventPreStage, hook, func(p any) (any, error) {
				return p, nil
			})
			if err != nil {
				run.Status = "failed"
				run.CancelReason = err.Error()
				return err
			}
			if hook.Cancel {
				run.Status = "canceled"
				run.CancelReason = hook.CancelCode
				r.emitEvent(run, stage.ID, "run_canceled", "canceled", 0, map[string]any{"reason": hook.CancelCode})
				return nil
			}
			if hook.Skipped {
				r.recordStage(run, stage, attempt, "skipped", 0, 0, hook.SkipReason)
				skippedStages[stage.ID] = true
				stageStatuses[stage.ID] = "skipped"
				break
			}

			// Execute stage via harness + sandbox.
			res, stageErr := r.execStageHarness(execCtx, run, m, wt, stage, inputsPath, attempt, opts.Simulate || opts.Preflight)
			run.CostUSD += res.CostUSD
			logs := r.redact.Scrub(strings.TrimSpace(res.Stdout + "\n" + res.Stderr))

			// Check timeout or budget exceeded -> exit code 5 (never retried).
			if res.TimedOut {
				r.recordStage(run, stage, attempt, "failed", 124, res.CostUSD, logs+"\nstage timed out")
				run.Status = "failed"
				run.CancelReason = "stage_timeout"
				return exitcode.Wrap(exitcode.Budget, fmt.Errorf("stage %s timed out", stage.ID))
			}
			if m.Budget != nil && m.Budget.MaxUSD > 0 && run.CostUSD > m.Budget.MaxUSD {
				r.recordStage(run, stage, attempt, "failed", exitcode.Budget, res.CostUSD, logs+"\nbudget max_usd exceeded")
				run.Status = "failed"
				run.CancelReason = "budget_exceeded"
				return exitcode.Wrap(exitcode.Budget, fmt.Errorf("run cost $%.2f exceeded budget.max_usd $%.2f", run.CostUSD, m.Budget.MaxUSD))
			}

			if stageErr == nil && res.ExitCode == 0 {
				if res.PRBranch != "" {
					run.BranchName = res.PRBranch
				}
				if res.PRURL != "" {
					run.PRURL = res.PRURL
				}

				// P0.2 / F10: Strictly validate and copy produces.values_file before EventPostStage (also available to verify in simulate/preflight).
				if stage.Produces != nil && stage.Produces.ValuesFile != "" {
					if err := r.copyValidatedValuesFile(wt.Path, stage.ID, stage.Produces.ValuesFile); err != nil {
						r.recordStage(run, stage, attempt, "failed", exitcode.Contract, res.CostUSD, logs+"\n"+err.Error())
						run.Status = "failed"
						run.CancelReason = "invalid_values_file"
						return exitcode.Wrap(exitcode.Contract, err)
					}
				}
				if !opts.Simulate && !opts.Preflight {
					if stage.Role == "release" || stage.Role == "deploy" {
						payloadObj, err := r.loadAndValidateStageOutput(wt.Path, m, stage, res.Outputs)
						if err != nil {
							r.recordStage(run, stage, attempt, "failed", exitcode.Contract, res.CostUSD, logs+"\n"+err.Error())
							run.Status = "failed"
							run.CancelReason = "invalid_release_output"
							return exitcode.Wrap(exitcode.Contract, err)
						}
						if payloadObj != nil {
							res.Outputs = payloadObj
						}
					}
				}

				if len(res.Outputs) > 0 {
					if run.Outputs == nil {
						run.Outputs = map[string]any{}
					}
					for k, v := range res.Outputs {
						run.Outputs[k] = v
					}
				}

				// Post-build N5 two-tier path protection check before verify!
				if stage.Role == "build" {
					imm, prot := r.checkPathProtection(wt, m)
					if len(imm) > 0 {
						r.recordStage(run, stage, attempt, "failed", exitcode.Auth, res.CostUSD, fmt.Sprintf("N5 immutable_paths violation: %v", imm))
						run.Status = "failed"
						run.CancelReason = "immutable_path_violation"
						_, _ = r.audit.Append(run.InitiatorID, "operator", "immutable_path_violation", run.ID, map[string]any{"paths": imm})
						return exitcode.Wrap(exitcode.Auth, fmt.Errorf("N5 immutable_paths modified: %v", imm))
					}
					if len(prot) > 0 && !opts.ResumeApproved && !opts.AutoApprove && !opts.Simulate && !opts.Preflight {
						r.recordStage(run, stage, attempt, "passed", 0, res.CostUSD, logs)
						passedStages[stage.ID] = true
						stageStatuses[stage.ID] = "passed"
						digest, _ := r.computeBoundDigest(wt, m, run)
						run.BoundDigest = digest
						apr, err := r.approv.CreateCombined(appseam.CreateRequest{
							RunID:          run.ID,
							BayID:          run.BayID,
							Kind:           "run_review",
							BoundDigest:    digest,
							ProtectedPaths: prot,
							InitiatorIDs:   r.collectInitiators(run),
						})
						if err != nil {
							return err
						}
						run.ApprovalID = apr.ID
						run.Status = "awaiting_approval"
						r.emitEvent(run, stage.ID, "run_paused", "awaiting_approval", 0, map[string]any{"protected_paths": prot, "approval_id": apr.ID})
						return nil
					}
				}

				// Run post-stage waterfall (F10 produces artifacts, P0.1 handoff emission, metrics, etc.).
				postHook := &engseam.StageHookPayload{
					Run:      run,
					Stage:    stage,
					Manifest: m,
					Workdir:  wt.Path,
					Attempt:  attempt,
					Simulate: opts.Simulate || opts.Preflight,
					ExitCode: 0,
					CostUSD:  res.CostUSD,
					Outputs:  res.Outputs,
				}
				if _, err := r.ctx.DispatchWaterfall(engseam.EventPostStage, postHook, func(p any) (any, error) {
					return p, nil
				}); err != nil {
					r.recordStage(run, stage, attempt, "failed", 1, res.CostUSD, logs+"\n"+err.Error())
					run.Status = "failed"
					return err
				}

				if res.Paused {
					if stage.Role == "land" {
						r.recordStage(run, stage, attempt, "paused", 0, res.CostUSD, logs)
						stageStatuses[stage.ID] = "paused"
						run.Status = "awaiting_pr_merge"
						r.emitEvent(run, stage.ID, "run_paused", "awaiting_pr_merge", res.CostUSD, map[string]any{"pr_url": run.PRURL})
						return nil
					}
					r.recordStage(run, stage, attempt, "paused", 0, res.CostUSD, logs)
					stageStatuses[stage.ID] = "paused"
					digest, _ := r.computeBoundDigest(wt, m, run)
					run.BoundDigest = digest
					apr, err := r.approv.CreateCombined(appseam.CreateRequest{
						RunID:        run.ID,
						BayID:        run.BayID,
						Kind:         "run_review",
						BoundDigest:  digest,
						InitiatorIDs: r.collectInitiators(run),
					})
					if err != nil {
						return err
					}
					run.ApprovalID = apr.ID
					run.Status = "awaiting_approval"
					return nil
				}

				r.recordStage(run, stage, attempt, "passed", 0, res.CostUSD, logs)
				passedStages[stage.ID] = true
				stageStatuses[stage.ID] = "passed"
				break
			}

			// Stage failed: record this attempt first.
			errMsg := logs
			if stageErr != nil {
				errMsg = strings.TrimSpace(errMsg + "\n" + stageErr.Error())
			}
			r.recordStage(run, stage, attempt, "failed", maxInt(res.ExitCode, 1), res.CostUSD, errMsg)

			// Item 2 (SPEC-19): Bounded transient retry loop (strictly separate from F2 repair rounds).
			adapter, _ := r.harness.Get(hType)
			if isRetryableTransientFailure(stage, adapter, res, stageErr) && retryCount < stage.Retries {
				if st, term := r.isTerminalInDB(run.ID); term {
					run.Status = st
					return fmt.Errorf("run %s reached terminal state %s during retry", run.ID, st)
				}
				if execCtx.Err() != nil {
					run.Status = "canceled"
					run.CancelReason = "canceled_during_retry"
					r.emitEvent(run, stage.ID, "run_canceled", "canceled", 0, map[string]any{"reason": run.CancelReason})
					return execCtx.Err()
				}
				if m.Budget != nil && m.Budget.MaxUSD > 0 && run.CostUSD >= m.Budget.MaxUSD {
					run.Status = "failed"
					run.CancelReason = "budget_exceeded"
					return exitcode.Wrap(exitcode.Budget, fmt.Errorf("run cost $%.2f exhausted budget.max_usd $%.2f", run.CostUSD, m.Budget.MaxUSD))
				}
				delay := RetryBackoff(retryCount)
				if stageTimeout > 0 && r.now().Add(delay).Sub(stageStart) >= stageTimeout {
					run.Status = "failed"
					run.CancelReason = "stage_timeout"
					return exitcode.Wrap(exitcode.Budget, fmt.Errorf("stage %s retry backoff %s would exceed timeout %s", stage.ID, delay, stageTimeout))
				}
				if err := r.waitBackoff(execCtx, delay); err != nil {
					if st, term := r.isTerminalInDB(run.ID); term {
						run.Status = st
						return err
					}
					run.Status = "canceled"
					run.CancelReason = "canceled_during_retry"
					r.emitEvent(run, stage.ID, "run_canceled", "canceled", 0, map[string]any{"reason": run.CancelReason})
					return err
				}
				retryCount++
				attempt++
				continue
			}

			// F2 repair loop (only after non-transient failure or transient retries exhausted).
			if stage.Repair != nil && repairRound < maxRounds {
				target, ok := stageByID[stage.Repair.TargetStage]
				if ok {
					includeLogs := stage.Repair.IncludeLogs == nil || *stage.Repair.IncludeLogs
					fbLogs := ""
					if includeLogs {
						fbLogs = errMsg
					}
					nextRound := repairRound + 1
					_, _ = r.repair.WriteRepairFeedback(wt.Path, enginerepair.RepairFeedback{
						RunID:         run.ID,
						FailedStageID: stage.ID,
						Round:         nextRound,
						ExitCode:      maxInt(res.ExitCode, 1),
						Logs:          fbLogs,
					})
					// Run repair target stage, then re-verify!
					repRes, repErr := r.execStageHarness(execCtx, run, m, wt, target, inputsPath, attempt+1, opts.Simulate || opts.Preflight)
					run.CostUSD += repRes.CostUSD
					repLogs := r.redact.Scrub(strings.TrimSpace(repRes.Stdout + "\n" + repRes.Stderr))
					if repErr != nil || repRes.ExitCode != 0 {
						r.recordStage(run, target, attempt+1, "failed", maxInt(repRes.ExitCode, 1), repRes.CostUSD, repLogs)
						run.Status = "failed"
						return fmt.Errorf("repair target stage %s failed on round %d", target.ID, nextRound)
					}
					// Re-check immutable_paths after repair edit (N5)!
					if imm, _ := r.checkPathProtection(wt, m); len(imm) > 0 {
						run.Status = "failed"
						run.CancelReason = "immutable_path_violation"
						return exitcode.Wrap(exitcode.Auth, fmt.Errorf("N5 immutable_paths modified during repair: %v", imm))
					}
					r.recordStage(run, target, attempt+1, "passed", 0, repRes.CostUSD, repLogs)
					repairRound = nextRound
					retryCount = 0
					attempt++
					continue
				}
			}

			if stage.AllowFailure != nil && *stage.AllowFailure && stage.Role != "verify" {
				break
			}
			run.Status = "failed"
			run.CancelReason = fmt.Sprintf("stage %s failed (exit %d)", stage.ID, maxInt(res.ExitCode, 1))
			r.emitEvent(run, stage.ID, "run_failed", "failed", res.CostUSD, map[string]any{"error": errMsg})
			if stageErr != nil {
				return stageErr
			}
			return fmt.Errorf("stage %s failed (exit %d): %s", stage.ID, res.ExitCode, errMsg)
		}
	}

	run.Status = "completed"
	run.FinishedAt = time.Now().UTC().Format(time.RFC3339)
	r.emitEvent(run, "", "run_completed", "completed", run.CostUSD, nil)
	return nil
}

func (r *Runner) runSingleStage(run *engseam.Run, m *mseam.Manifest, wt *wtseam.Worktree, stage mseam.Stage, inputsPath string, attempt int, sim bool) error {
	res, err := r.execStageHarness(context.Background(), run, m, wt, stage, inputsPath, attempt, sim)
	logs := r.redact.Scrub(strings.TrimSpace(res.Stdout + "\n" + res.Stderr))
	if err != nil || res.ExitCode != 0 {
		r.recordStage(run, stage, attempt, "failed", maxInt(res.ExitCode, 1), res.CostUSD, logs)
		if err != nil {
			return err
		}
		return fmt.Errorf("stage %s failed (exit %d)", stage.ID, res.ExitCode)
	}
	r.recordStage(run, stage, attempt, "passed", 0, res.CostUSD, logs)
	return nil
}

func (r *Runner) execStageHarness(execCtx context.Context, run *engseam.Run, m *mseam.Manifest, wt *wtseam.Worktree, stage mseam.Stage, inputsPath string, attempt int, sim bool) (hseam.Result, error) {
	if execCtx == nil {
		execCtx = context.Background()
	}
	// Resolve harness configuration.
	var hcfg mseam.Harness
	hType := stage.Harness
	if cfg, ok := m.Harnesses[stage.Harness]; ok {
		hcfg = cfg
		hType = cfg.Type
	}
	adapter, ok := r.harness.Get(hType)
	if !ok {
		return hseam.Result{ExitCode: 2}, fmt.Errorf("unknown harness type %q for stage %s", hType, stage.ID)
	}

	// Build Sandbox Spec with R2 per-role network rules and S10 secret isolation.
	spec := sbseam.Spec{
		RunID:        run.ID,
		BayID:        run.BayID,
		StageID:      stage.ID,
		StageRole:    stage.Role,
		Workdir:      wt.Path,
		Isolation:    "container",
		Network:      "none",
		BlockedPorts: []int{7421, 7422},
		Env: map[string]string{
			"FAKTRI_RUN_ID":  run.ID,
			"FAKTRI_BAY_ID":  run.BayID,
			"FAKTRI_STAGE":   stage.ID,
			"FAKTRI_ATTEMPT": fmt.Sprintf("%d", attempt),
		},
		Secrets: map[string]string{},
	}
	if m.Bay.Workspace != nil && m.Bay.Workspace.Sandbox != nil {
		sb := m.Bay.Workspace.Sandbox
		if sb.Isolation != "" {
			spec.Isolation = sb.Isolation
		}
		spec.Image = sb.Image
		if sb.Network != "" {
			spec.Network = sb.Network
		}
		spec.AllowedHosts = append([]string(nil), sb.AllowedHosts...)
		if nr, ok := sb.NetworkByRole[stage.Role]; ok {
			if nr.Network != "" {
				spec.Network = nr.Network
			}
			spec.AllowedHosts = append([]string(nil), nr.AllowedHosts...)
		}
	}
	if spec.Network == "none" {
		spec.AllowedHosts = nil
	}
	if stage.SandboxImage != "" {
		spec.Image = stage.SandboxImage
	}
	if d := parseDuration(stage.Timeout); d > 0 {
		spec.Timeout = d
	} else if d := parseDuration(hcfg.Timeout); d > 0 {
		spec.Timeout = d
	}
	// Resolve declared stage secrets from keystore ONLY when not simulating/preflight and not build (S10, N12, K12).
	if !sim && stage.Role != "build" {
		for _, secName := range stage.Secrets {
			val, err := r.ks.Get("secret." + secName)
			if err != nil || len(val) == 0 {
				msg := fmt.Sprintf("S10/K12: required secret %q for stage %q is missing from keystore (store it via `faktri secret set %s`)", secName, stage.ID, secName)
				_, _ = r.audit.Append(run.InitiatorID, "system", "stage_secret_missing", run.BayID+"/"+run.ID+"/"+stage.ID, map[string]any{
					"secret": secName,
					"stage":  stage.ID,
				})
				return hseam.Result{ExitCode: exitcode.Auth, Stderr: msg + "\n"}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("%s", msg))
			}
			spec.Secrets[secName] = string(val)
			r.redact.RegisterSecret(string(val))
		}
	}

	inst, err := r.sb.Prepare(spec)
	if err != nil {
		return hseam.Result{ExitCode: 2}, err
	}
	defer func() { _ = inst.Cleanup() }()

	r.emitEvent(run, stage.ID, "stage_started", "running", 0, map[string]any{"attempt": attempt, "role": stage.Role})
	res, err := adapter.Run(execCtx, hseam.Request{
		RunID:         run.ID,
		BayID:         run.BayID,
		Stage:         stage,
		HarnessConfig: hcfg,
		Manifest:      m,
		Worktree:      wt,
		Sandbox:       inst,
		InputsPath:    inputsPath,
		Attempt:       attempt,
		ActorID:       run.InitiatorID,
		Simulate:      sim,
	})
	r.emitEvent(run, stage.ID, "stage_finished", statusFromExit(res.ExitCode, err), res.CostUSD, map[string]any{"attempt": attempt, "exit_code": res.ExitCode})
	return res, err
}

func (r *Runner) checkPathProtection(wt *wtseam.Worktree, m *mseam.Manifest) (immutableHit, protectedHit []string) {
	if m.Policy == nil {
		return nil, nil
	}
	changed, err := r.wt.ChangedFiles(wt)
	if err != nil {
		return nil, nil
	}
	for _, f := range changed {
		for _, pat := range m.Policy.ImmutablePaths {
			if matchGlob(pat, f) {
				immutableHit = append(immutableHit, f)
				break
			}
		}
		for _, pat := range m.Policy.ProtectedPaths {
			if matchGlob(pat, f) {
				protectedHit = append(protectedHit, f)
				break
			}
		}
	}
	return immutableHit, protectedHit
}

func matchGlob(pattern, name string) bool {
	p := filepath.ToSlash(strings.TrimSpace(pattern))
	n := filepath.ToSlash(strings.TrimSpace(name))
	if p == n {
		return true
	}
	if ok, _ := filepath.Match(p, n); ok {
		return true
	}
	if ok, _ := filepath.Match(p, filepath.Base(n)); ok {
		return true
	}
	if strings.HasSuffix(p, "/**") {
		prefix := strings.TrimSuffix(p, "/**")
		return strings.HasPrefix(n, prefix+"/")
	}
	return false
}

func (r *Runner) computeBoundDigest(wt *wtseam.Worktree, m *mseam.Manifest, run *engseam.Run) (string, error) {
	diffDig, _ := r.wt.DiffDigest(wt)
	inpBytes, _ := json.Marshal(run.Inputs)
	h := sha256.New()
	h.Write([]byte(run.BayID + "\n" + diffDig + "\n" + string(inpBytes)))
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func (r *Runner) collectInitiators(run *engseam.Run) []string {
	ids := []string{}
	if run.InitiatorID != "" {
		ids = append(ids, run.InitiatorID)
	}
	// R13: Map Git push author email to a FaktriOS principal so they cannot self-approve under team profile.
	if run.GitAuthorEmail != "" {
		if pid, err := r.auth.ResolveExternalID("git", run.GitAuthorEmail); err == nil && pid != "" {
			ids = append(ids, pid)
		}
	}
	return ids
}

func (r *Runner) recordStage(run *engseam.Run, stage mseam.Stage, attempt int, status string, exitCode int, cost float64, logs string) {
	now := time.Now().UTC().Format(time.RFC3339)
	var idb [6]byte
	_, _ = rand.Read(idb[:])
	rec := engseam.StageRecord{
		ID:         "stg_" + hex.EncodeToString(idb[:]),
		RunID:      run.ID,
		StageID:    stage.ID,
		Role:       stage.Role,
		Status:     status,
		Attempt:    attempt,
		ExitCode:   exitCode,
		CostUSD:    cost,
		Logs:       logs,
		StartedAt:  now,
		FinishedAt: now,
	}
	run.Stages = append(run.Stages, rec)
	if db, err := r.store.DB(); err == nil {
		_, _ = db.Exec(`INSERT INTO run_stages (id, run_id, stage_id, role, status, attempt, exit_code, cost_usd, logs, started_at, finished_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			rec.ID, rec.RunID, rec.StageID, rec.Role, rec.Status, rec.Attempt, rec.ExitCode, rec.CostUSD, rec.Logs, rec.StartedAt, rec.FinishedAt)
	}
}

func (r *Runner) emitEvent(run *engseam.Run, stageID, kind, status string, cost float64, detail map[string]any) {
	r.ctx.Emit(engseam.EventRun, engseam.RunEventPayload{
		RootRunID: run.RootRunID,
		RunID:     run.ID,
		BayID:     run.BayID,
		StageID:   stageID,
		Kind:      kind,
		Status:    status,
		CostUSD:   cost,
		Detail:    detail,
	})
}

func isSideEffectRole(role string) bool {
	switch role {
	case "land", "release", "deploy", "rollback":
		return true
	default:
		return false
	}
}

func (r *Runner) copyValidatedValuesFile(workdir, stageID, relPath string) error {
	if err := mseam.CheckContainedPath(workdir, relPath); err != nil {
		return fmt.Errorf("S15 values_file invalid: %w", err)
	}
	full := filepath.Join(workdir, filepath.FromSlash(relPath))
	raw, err := os.ReadFile(full)
	if err != nil {
		return fmt.Errorf("values_file %q missing or unreadable: %w", relPath, err)
	}
	var doc any
	if err := json.Unmarshal(raw, &doc); err != nil {
		return fmt.Errorf("values_file %q is malformed JSON: %w", relPath, err)
	}
	dstDir := filepath.Join(workdir, ".faktri", "run-context", "stages", stageID)
	if err := os.MkdirAll(dstDir, 0o755); err != nil {
		return err
	}
	dst := filepath.Join(dstDir, "values.json")
	_ = os.Chmod(dst, 0o644)
	return os.WriteFile(dst, raw, 0o444)
}

func (r *Runner) loadAndValidateStageOutput(workdir string, m *mseam.Manifest, stage mseam.Stage, existing map[string]any) (map[string]any, error) {
	outDef, hasOut := m.Outputs[stage.Role]
	if !hasOut && stage.OutputsFile == "" {
		return existing, nil
	}
	outPath := strings.TrimSpace(stage.OutputsFile)
	if outPath == "" {
		outPath = strings.TrimSpace(outDef.Source)
	}
	if outPath == "" && stage.Produces != nil {
		outPath = strings.TrimSpace(stage.Produces.ValuesFile)
	}
	if outPath == "" {
		return nil, fmt.Errorf("P0.2: %s stage %q declares outputs.%s without outputs_file or outputs.%s.source", stage.Role, stage.ID, stage.Role, stage.Role)
	}
	if err := mseam.CheckContainedPath(workdir, outPath); err != nil {
		return nil, fmt.Errorf("S15 output path %q invalid: %w", outPath, err)
	}
	full := filepath.Join(workdir, filepath.FromSlash(outPath))
	raw, err := os.ReadFile(full)
	if err != nil {
		return nil, fmt.Errorf("P0.2: required %s output file %q missing or unreadable: %w", stage.Role, outPath, err)
	}
	var payloadObj map[string]any
	if err := json.Unmarshal(raw, &payloadObj); err != nil || payloadObj == nil {
		return nil, fmt.Errorf("P0.2: %s output file %q must contain a valid JSON object: %w", stage.Role, outPath, err)
	}
	if outDef.Schema != nil {
		sch := r.schemas
		if sch == nil && r.ctx != nil {
			sch, _ = cordis.Use[schemaseam.Registry](r.ctx, schemaseam.ServiceKey)
		}
		if sch != nil {
			if findings := sch.ValidateSchema(outDef.Schema, payloadObj); len(findings) > 0 {
				var msgs []string
				for _, f := range findings {
					msgs = append(msgs, fmt.Sprintf("%s: %s", f.Path, f.Message))
				}
				return nil, fmt.Errorf("P0.2: %s output failed outputs.%s.schema validation: %s", stage.Role, stage.Role, strings.Join(msgs, "; "))
			}
		}
	}
	return payloadObj, nil
}

func buildStageWhenVars(run *engseam.Run, m *mseam.Manifest, statuses map[string]string) map[string]any {
	event := run.Event
	if event == "" && run.Inputs != nil {
		if ev, ok := run.Inputs["event"].(string); ok && ev != "" {
			event = ev
		}
	}
	if event == "" {
		event = run.TriggerType
	}
	var payload any = map[string]any{}
	if run.Inputs != nil {
		if p, ok := run.Inputs["payload"]; ok && p != nil {
			payload = p
		}
	}
	stageMap := map[string]any{}
	for id, st := range statuses {
		stageMap[id] = map[string]any{"status": st}
	}
	root := map[string]any{
		"event":   event,
		"payload": payload,
		"inputs":  run.Inputs,
		"run":     map[string]any{"id": run.ID, "event": event},
		"trigger": map[string]any{"type": run.TriggerType, "event": event},
		"bay":     map[string]any{"id": m.Bay.ID},
		"stage":   stageMap,
	}
	vars := map[string]any{
		"event":         event,
		"run.event":     event,
		"trigger.event": event,
		"trigger.type":  run.TriggerType,
		"bay.id":        m.Bay.ID,
		"inputs":        run.Inputs,
		"payload":       payload,
		"stage":         stageMap,
		"$":             root,
	}
	for id, st := range statuses {
		vars["stage."+id+".status"] = st
	}
	return vars
}

func shouldSkipFromNeeds(stage mseam.Stage, passed, skipped map[string]bool) bool {
	if len(stage.Needs) == 0 {
		return false
	}
	if stage.NeedsPolicy == "allow-skipped" {
		anyPassed := false
		for _, n := range stage.Needs {
			if passed[n] {
				anyPassed = true
				continue
			}
			if skipped[n] {
				continue
			}
			// Upstream neither passed nor skipped (e.g. failed/unrun).
			return true
		}
		return !anyPassed
	}
	if stage.NeedsPolicy == "always" {
		return false
	}
	// Default: all-succeeded — skip if ANY dependency was skipped or did not pass.
	for _, n := range stage.Needs {
		if skipped[n] || !passed[n] {
			return true
		}
	}
	return false
}

func parseDuration(s string) time.Duration {
	if s == "" {
		return 0
	}
	d, err := time.ParseDuration(s)
	if err != nil {
		return 0
	}
	return d
}

func statusFromExit(code int, err error) string {
	if err != nil || code != 0 {
		return "failed"
	}
	return "passed"
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// applyTrialOverlay applies an active evolution trial overlay (JSON or YAML) to a shallow copy
// of m.Flow strictly in memory without touching the repository's faktri.yml (R4, S13, P1.21).
func (r *Runner) applyTrialOverlay(run *engseam.Run, m *mseam.Manifest) string {
	db, err := r.store.DB()
	if err != nil {
		return ""
	}
	var propID, overlayPath string
	if err := db.QueryRow(`SELECT id, trial_overlay_path FROM evolution_proposals WHERE bay_id = ? AND status = 'trial' ORDER BY updated_at DESC LIMIT 1`, run.BayID).
		Scan(&propID, &overlayPath); err != nil || propID == "" || overlayPath == "" {
		return ""
	}
	raw, err := os.ReadFile(overlayPath)
	if err != nil || len(strings.TrimSpace(string(raw))) == 0 {
		return ""
	}
	var ov struct {
		StageCommands map[string]string `json:"stage_commands" yaml:"stage_commands"`
		StageTimeouts map[string]string `json:"stage_timeouts" yaml:"stage_timeouts"`
		Flow          []mseam.Stage     `json:"flow" yaml:"flow"`
	}
	if jErr := json.Unmarshal(raw, &ov); jErr != nil {
		_ = yaml.Unmarshal(raw, &ov)
	}
	if len(ov.Flow) > 0 {
		m.Flow = append([]mseam.Stage(nil), ov.Flow...)
		return propID
	}
	if len(ov.StageCommands) == 0 && len(ov.StageTimeouts) == 0 {
		return ""
	}
	flowCopy := make([]mseam.Stage, len(m.Flow))
	copy(flowCopy, m.Flow)
	for i := range flowCopy {
		if cmd, ok := ov.StageCommands[flowCopy[i].ID]; ok {
			flowCopy[i].Command = cmd
		}
		if to, ok := ov.StageTimeouts[flowCopy[i].ID]; ok {
			flowCopy[i].Timeout = to
		}
	}
	m.Flow = flowCopy
	return propID
}
