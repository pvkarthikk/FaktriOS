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
	"path/filepath"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
	enginerepair "github.com/pvkarthikk/FaktriOS/plugins/engine/repair"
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
		ctx:     ctx,
		store:   st,
		wt:      wt,
		sb:      sb,
		harness: hr,
		approv:  ap,
		auth:    au,
		audit:   aud,
		redact:  red,
		ks:      ks,
		repair:  rep,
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
}

// ExecuteOpts controls partial/resumed execution of a run.
type ExecuteOpts struct {
	Run             *engseam.Run
	Manifest        *mseam.Manifest
	Worktree        *wtseam.Worktree
	Simulate        bool
	Preflight       bool
	ResumeApproved  bool
	ResumeMerged    bool
	AutoApprove     bool
}

// Execute runs the stage DAG, handling repair loops, N5 path protection, combined run_review, Q2 rebase, and landing.
func (r *Runner) Execute(opts ExecuteOpts) error {
	run := opts.Run
	m := opts.Manifest
	wt := opts.Worktree
	inputsPath, _ := r.repair.WriteInputs(wt.Path, run.Inputs)

	// Determine already-passed stages when resuming after approval or PR merge.
	passedStages := map[string]bool{}
	skippedStages := map[string]bool{}
	for _, stg := range run.Stages {
		if stg.Status == "passed" {
			passedStages[stg.StageID] = true
		} else if stg.Status == "skipped" {
			skippedStages[stg.StageID] = true
		}
	}

	// Build stage index by ID for repair loop target lookup.
	stageByID := map[string]mseam.Stage{}
	for _, s := range m.Flow {
		stageByID[s.ID] = s
	}

	reviewCreated := opts.ResumeApproved || opts.ResumeMerged
	for idx := 0; idx < len(m.Flow); idx++ {
		stage := m.Flow[idx]
		if passedStages[stage.ID] {
			continue
		}

		// N12: Simulation or preflight stops before land / release / deploy / rollback.
		if (opts.Simulate || opts.Preflight) && isSideEffectRole(stage.Role) {
			r.recordStage(run, stage, 1, "skipped", 0, 0, "skipped in simulation/preflight mode (N12)")
			skippedStages[stage.ID] = true
			continue
		}

		// N13: Skip propagation when a required `needs` stage was skipped.
		if shouldSkipFromNeeds(stage, skippedStages) {
			r.recordStage(run, stage, 1, "skipped", 0, 0, "skipped because upstream dependency was skipped (N13)")
			skippedStages[stage.ID] = true
			continue
		}

		// Before entering land/release/deploy/gate, enforce combined run_review (R1, S16) if not yet approved.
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
		maxRounds := 0
		if stage.Repair != nil && stage.Repair.MaxRounds > 0 {
			maxRounds = stage.Repair.MaxRounds
		}
		attempt := 1
		for {
			// Run pre-stage waterfall (Q3, artifacts, pause, etc.).
			hook := &engseam.StageHookPayload{
				Run:      run,
				Stage:    stage,
				Manifest: m,
				Workdir:  wt.Path,
				Attempt:  attempt,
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
				break
			}

			// Execute stage via harness + sandbox.
			res, stageErr := r.execStageHarness(run, m, wt, stage, inputsPath, attempt, opts.Simulate || opts.Preflight)
			run.CostUSD += res.CostUSD
			logs := r.redact.Scrub(strings.TrimSpace(res.Stdout + "\n" + res.Stderr))

			// Check timeout or budget exceeded -> exit code 5.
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

				// Run post-stage waterfall (F10 produces artifacts, metrics, etc.).
				postHook := &engseam.StageHookPayload{
					Run:      run,
					Stage:    stage,
					Manifest: m,
					Workdir:  wt.Path,
					Attempt:  attempt,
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
						run.Status = "awaiting_pr_merge"
						r.emitEvent(run, stage.ID, "run_paused", "awaiting_pr_merge", res.CostUSD, map[string]any{"pr_url": run.PRURL})
						return nil
					}
					r.recordStage(run, stage, attempt, "paused", 0, res.CostUSD, logs)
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
				break
			}

			// Stage failed: check F2 repair loop!
			errMsg := logs
			if stageErr != nil {
				errMsg = strings.TrimSpace(errMsg + "\n" + stageErr.Error())
			}
			r.recordStage(run, stage, attempt, "failed", maxInt(res.ExitCode, 1), res.CostUSD, errMsg)
			if stage.Repair != nil && attempt <= maxRounds {
				target, ok := stageByID[stage.Repair.TargetStage]
				if ok {
					includeLogs := stage.Repair.IncludeLogs == nil || *stage.Repair.IncludeLogs
					fbLogs := ""
					if includeLogs {
						fbLogs = errMsg
					}
					_, _ = r.repair.WriteRepairFeedback(wt.Path, enginerepair.RepairFeedback{
						RunID:         run.ID,
						FailedStageID: stage.ID,
						Round:         attempt,
						ExitCode:      maxInt(res.ExitCode, 1),
						Logs:          fbLogs,
					})
					// Run repair target stage, then re-verify!
					repRes, repErr := r.execStageHarness(run, m, wt, target, inputsPath, attempt+1, opts.Simulate || opts.Preflight)
					run.CostUSD += repRes.CostUSD
					repLogs := r.redact.Scrub(strings.TrimSpace(repRes.Stdout + "\n" + repRes.Stderr))
					if repErr != nil || repRes.ExitCode != 0 {
						r.recordStage(run, target, attempt+1, "failed", maxInt(repRes.ExitCode, 1), repRes.CostUSD, repLogs)
						run.Status = "failed"
						return fmt.Errorf("repair target stage %s failed on round %d", target.ID, attempt)
					}
					// Re-check immutable_paths after repair edit (N5)!
					if imm, _ := r.checkPathProtection(wt, m); len(imm) > 0 {
						run.Status = "failed"
						run.CancelReason = "immutable_path_violation"
						return exitcode.Wrap(exitcode.Auth, fmt.Errorf("N5 immutable_paths modified during repair: %v", imm))
					}
					r.recordStage(run, target, attempt+1, "passed", 0, repRes.CostUSD, repLogs)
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
	res, err := r.execStageHarness(run, m, wt, stage, inputsPath, attempt, sim)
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

func (r *Runner) execStageHarness(run *engseam.Run, m *mseam.Manifest, wt *wtseam.Worktree, stage mseam.Stage, inputsPath string, attempt int, sim bool) (hseam.Result, error) {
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
	res, err := adapter.Run(context.Background(), hseam.Request{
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

func shouldSkipFromNeeds(stage mseam.Stage, skipped map[string]bool) bool {
	if len(stage.Needs) == 0 {
		return false
	}
	if stage.NeedsPolicy == "any_completed" || stage.NeedsPolicy == "always" {
		return false
	}
	for _, n := range stage.Needs {
		if skipped[n] {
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
