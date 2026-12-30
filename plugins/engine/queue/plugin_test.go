package enginequeue_test

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func setupEngineCtx(t *testing.T, govProfile string) (*cordis.Context, string) {
	t.Helper()
	home := t.TempDir()
	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	reg.Flags().Home = home
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	if _, err := authSvc.InitAdmin("usr_admin", govProfile); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	return ctx, home
}

func initGitBay(t *testing.T, ctx *cordis.Context, manifestYAML string, extraFiles map[string]string) string {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	_ = os.WriteFile(filepath.Join(repo, "faktri.yml"), []byte(manifestYAML), 0o644)
	for rel, content := range extraFiles {
		full := filepath.Join(repo, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte(content), 0o644)
	}
	runGit("add", "-A")
	runGit("commit", "-m", "initial commit")

	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	tr, _ := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	lm, err := ldr.LoadFile(filepath.Join(repo, "faktri.yml"))
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	rec, pend, err := pol.RegisterBay("usr_admin", lm)
	if err != nil {
		t.Fatalf("RegisterBay: %v", err)
	}
	if pend != nil {
		if _, err := pol.DecidePending("usr_admin", rec.ID, true, "test"); err != nil {
			t.Fatalf("DecidePending: %v", err)
		}
	}
	if _, err := tr.Pin("usr_admin", rec.ID); err != nil {
		t.Fatalf("Trust Pin: %v", err)
	}
	return repo
}

func TestPhase3_M1Exit_RepairLoop_CombinedReview_Land_Release(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	approv, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	// AC-3.1: build writes buggy file on round 1, verify fails round 1 -> writes repair-feedback.json ->
	// build reads repair-feedback.json on round 2 and fixes file -> verify passes -> combined run_review -> land -> merge-pr -> release!
	yaml := `apiVersion: faktri/v1
bay:
  id: m1-bay
  name: M1 Bay
  repo:
    url: https://github.com/acme/m1-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
  landing:
    strategy: pr-only
    wait_for_merge: true
    merge_method: squash
  review:
    mode: combined
  assembly_lines:
    max_lines: 2
    default_mode: queue
    queue_gate: wait-merge
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: implement
    role: build
    harness: ci-shell
    command: "` + testutil.CmdRepairBuild(".faktri/run-context/repair-feedback.json", "app.txt", "BUG", "FIXED") + `"
  - id: verify-tests
    role: verify
    harness: ci-shell
    needs: [implement]
    command: "` + testutil.CmdCheckFileContains("app.txt", "FIXED") + `"
    repair:
      target_stage: implement
      max_rounds: 2
      include_logs: true
  - id: land-pr
    role: land
    harness: git-land
    needs: [verify-tests]
  - id: publish-release
    role: release
    harness: ci-shell
    needs: [land-pr]
    command: "` + testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/release.json", `{\"version\":\"1.0.0\"}`) + `"
    outputs_file: .faktri/outputs/release.json
`
	repo := initGitBay(t, ctx, yaml, map[string]string{"app.txt": "INIT\n"})

	run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "m1-bay", InitiatorID: "usr_admin"})
	if err != nil {
		t.Fatalf("Enqueue: %v", err)
	}
	if run.Status != "awaiting_approval" || run.ApprovalID == "" || run.BoundDigest == "" {
		t.Fatalf("expected awaiting_approval with digest, got %+v", run)
	}

	// AC-3.10 (S16): Wrong digest fails with ErrDigestConflict!
	if _, err := approv.Decide(run.ApprovalID, "sha256:wrong", "usr_admin", true, "bad"); !errors.Is(err, appseam.ErrDigestConflict) {
		t.Fatalf("expected ErrDigestConflict for wrong digest, got %v", err)
	}

	// Approve with matching digest -> resumes into git-land -> awaiting_pr_merge!
	if _, err := approv.Decide(run.ApprovalID, run.BoundDigest, "usr_admin", true, "LGTM"); err != nil {
		t.Fatalf("Decide: %v", err)
	}
	run2, err := eng.ResumeAfterApproval(run.ID)
	if err != nil {
		t.Fatalf("ResumeAfterApproval: %v", err)
	}
	if run2.Status != "awaiting_pr_merge" || run2.PRURL == "" {
		t.Fatalf("expected awaiting_pr_merge, got %+v", run2)
	}

	// AC-3.4 (Q1): Second serial task enters awaiting_merge:<run.ID>.
	queued, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "m1-bay", InitiatorID: "usr_admin"})
	if err != nil {
		t.Fatalf("Enqueue second: %v", err)
	}
	if queued.Status != "awaiting_merge:"+run.ID {
		t.Fatalf("expected awaiting_merge:%s, got %s", run.ID, queued.Status)
	}

	// AC-3.6 (R10): Service identity rejected from PR merge; human succeeds and runs release!
	if _, err := eng.MarkPRMerged(run.ID, "svc_git"); err == nil {
		t.Fatal("expected service identity rejected from PR merge")
	}
	done, err := eng.MarkPRMerged(run.ID, "usr_admin")
	if err != nil {
		t.Fatalf("MarkPRMerged: %v", err)
	}
	if done.Status != "completed" {
		t.Fatalf("expected completed run after merge+release, got %+v", done)
	}
	// Verify provenance trailers on landed git commit (F1, N4).
	out, _ := exec.Command("git", "-C", repo, "log", "-n", "1", "--format=%B").CombinedOutput()
	if !strings.Contains(string(out), "Faktri-Bot-Commit: true") {
		t.Fatalf("expected Faktri-Bot-Commit trailer on landed commit, got:\n%s", out)
	}

	// Verify audit chain is intact!
	if vr, err := aud.Verify(); err != nil || !vr.Valid {
		t.Fatalf("audit verify failed: %+v (%v)", vr, err)
	}
}

func TestPhase3_Parallel_Stack_Q2Rebase_Q3Revoke_N5Paths_F10Artifacts_S10Sandbox_CordisSwap(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "team")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	approv, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	sb, _ := cordis.MustUse[sbseam.Runner](ctx, sbseam.ServiceKey)
	hr, _ := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)

	_ = authSvc.AddUser("usr_admin", "usr_dev", "Dev", authseam.RoleOperator)
	_ = authSvc.LinkExternalID("usr_admin", "usr_dev", "git", "dev@example.com")
	_ = authSvc.AddUser("usr_admin", "usr_rev", "Reviewer", authseam.RoleApprover)

	// 1. AC-3.3 (F21, Q4) Parallel lines + AC-3.4 (Q1) Stack + AC-3.9 (R1/R13) Team no-self-approval.
	stackYAML := `apiVersion: faktri/v1
bay:
  id: stack-bay
  name: Stack Bay
  repo:
    url: https://github.com/acme/stack-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
  assembly_lines:
    max_lines: 2
    default_mode: queue
    queue_gate: stack
    max_stack_depth: 2
    on_conflict: rebase
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdWriteFile("out.txt", "ok") + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdCheckFileExists("out.txt") + `"
  - id: land
    role: land
    harness: git-land
    needs: [verify]
`
	initGitBay(t, ctx, stackYAML, map[string]string{"out.txt": "base\n"})

	// Run initiated by svc_git with mapped git author dev@example.com -> usr_dev cannot self-approve (R13)!
	r1, err := eng.Enqueue(engseam.EnqueueRequest{
		BayID:          "stack-bay",
		TriggerType:    "git",
		InitiatorID:    "svc_git",
		GitAuthorEmail: "dev@example.com",
	})
	if err != nil || r1.LineID != "line-1" {
		t.Fatalf("r1 failed: %+v (%v)", r1, err)
	}
	if _, err := approv.Decide(r1.ApprovalID, r1.BoundDigest, "usr_dev", true, "self"); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-3.9 expected exit 4 self-approval denial for mapped git author usr_dev, got %v", err)
	}

	// Second task stacks onto r1 on line-2!
	r2, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "stack-bay", InitiatorID: "usr_dev", QueueGate: "stack"})
	if err != nil || r2.LineID != "line-2" || r2.StackParentRunID != r1.ID || r2.StackDepth != 1 {
		t.Fatalf("AC-3.4 expected stacked run on line-2 parent=%s, got %+v (%v)", r1.ID, r2, err)
	}

	// Third parallel task queues because max_lines == 2 (Q4)!
	r3, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "stack-bay", InitiatorID: "usr_dev", Mode: "parallel"})
	if err != nil || r3.Status != "queued" {
		t.Fatalf("AC-3.3 expected 3rd parallel task queued when max_lines=2, got %+v (%v)", r3, err)
	}

	// AC-3.8 (Q3): Revoke usr_dev role while r3 is queued -> when queue drains, r3 cancels with principal_unauthorized!
	_ = authSvc.RevokeRole("usr_admin", "usr_dev", authseam.RoleOperator, "factory", "*")
	_ = eng.Cancel(r1.ID, "done")
	_ = eng.Cancel(r2.ID, "done")
	_, _ = eng.ProcessQueue("stack-bay")
	r3After, _ := eng.RunDetail(r3.ID)
	if r3After.Status != "canceled" || r3After.CancelReason != "principal_unauthorized" {
		t.Fatalf("AC-3.8 expected r3 canceled with principal_unauthorized, got %+v", r3After)
	}

	// 2. AC-3.11 (N5): immutable_paths hard-fail vs protected_paths pause before verify.
	n5YAML := `apiVersion: faktri/v1
bay:
  id: n5-bay
  name: N5 Bay
  repo:
    url: https://github.com/acme/n5-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
` + testutil.ShellHarnessYAML() + `policy:
  immutable_paths:
    - Makefile
  protected_paths:
    - package.json
flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdAppendFile("Makefile", "hacked") + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
`
	initGitBay(t, ctx, n5YAML, map[string]string{"Makefile": "all:\n", "package.json": "{}\n"})
	n5Run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "n5-bay", InitiatorID: "usr_admin"})
	if exitcode.Code(err) != exitcode.Auth || n5Run.CancelReason != "immutable_path_violation" {
		t.Fatalf("AC-3.11 expected immutable_path_violation (exit 4), got err=%v run=%+v", err, n5Run)
	}

	// 3. AC-3.2 (F10): produces/consumes SHA-256 tamper detection.
	f10YAML := `apiVersion: faktri/v1
bay:
  id: art-bay
  name: Artifact Bay
  repo:
    url: https://github.com/acme/art-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdWriteFile("bundle.txt", "v1") + `"
    produces:
      artifacts:
        - name: bundle
          path: bundle.txt
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    consumes:
      - from_stage: build
        artifact: bundle
    command: "` + testutil.CmdCheckFileContains("bundle.txt", "v1") + `"
`
	initGitBay(t, ctx, f10YAML, nil)
	artRun, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "art-bay", InitiatorID: "usr_admin", AutoApprove: true})
	if err != nil || artRun.Status != "completed" {
		t.Fatalf("AC-3.2 clean artifact pass failed: %+v (%v)", artRun, err)
	}

	// Tamper with bundle.txt via a pre-stage hook right before verify -> F10 must reject!
	var hookOrder []string
	disp := ctx.Effect
	_ = disp
	unsub, _ := ctx.Waterfall(engseam.EventPreStage, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		p := payload.(*engseam.StageHookPayload)
		hookOrder = append(hookOrder, p.Stage.ID)
		if p.Stage.ID == "verify" {
			_ = os.WriteFile(filepath.Join(p.Workdir, "bundle.txt"), []byte("TAMPERED"), 0o644)
		}
		return next(p)
	}, cordis.ListenerOptions{Prepend: true})
	artTamper, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "art-bay", InitiatorID: "usr_admin", AutoApprove: true})
	unsub()
	if err == nil || !strings.Contains(err.Error(), "tampered") || artTamper.Status != "failed" {
		t.Fatalf("AC-3.2 expected tamper detection failure, got err=%v run=%+v", err, artTamper)
	}
	if len(hookOrder) < 2 {
		t.Fatalf("AC-3.15 expected run/pre-stage waterfall interception, got %v", hookOrder)
	}

	// 4. AC-3.7: Stage timeout returns exit code 5 (Budget).
	toYAML := `apiVersion: faktri/v1
bay:
  id: timeout-bay
  name: Timeout Bay
  repo:
    url: https://github.com/acme/timeout-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    timeout: 100ms
    command: "` + testutil.CmdSleep(2) + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
`
	initGitBay(t, ctx, toYAML, nil)
	_, toErr := eng.Enqueue(engseam.EnqueueRequest{BayID: "timeout-bay", InitiatorID: "usr_admin"})
	if exitcode.Code(toErr) != exitcode.Budget {
		t.Fatalf("AC-3.7 expected exit code 5 on timeout, got %d (%v)", exitcode.Code(toErr), toErr)
	}

	// 5. AC-3.12 (S3, S10, N1, R2): build sandbox strips secrets, blocks 7421/7422, denies deploy hosts.
	inst, err := sb.Prepare(sbseam.Spec{
		StageRole:    "build",
		Isolation:    "container",
		Image:        "ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d",
		Network:      "allowlist",
		AllowedHosts: []string{"api.anthropic.com"},
		Secrets:      map[string]string{"DEPLOY_KEY": "topsecret"},
	})
	if err != nil {
		t.Fatalf("Prepare build sandbox: %v", err)
	}
	if len(inst.Spec().Secrets) != 0 {
		t.Fatalf("S10: build sandbox must strip secrets, got %+v", inst.Spec().Secrets)
	}
	if err := inst.CheckHostAllowed("127.0.0.1", 7421); err == nil {
		t.Fatal("N1: 127.0.0.1:7421 must be blocked")
	}
	if err := inst.CheckHostAllowed("127.0.0.1", 7422); err == nil {
		t.Fatal("N1: 127.0.0.1:7422 must be blocked")
	}
	if err := inst.CheckHostAllowed("deploy.acme.internal", 443); err == nil {
		t.Fatal("R2: deploy host must be denied in build sandbox")
	}
	if err := inst.CheckHostAllowed("api.anthropic.com", 443); err != nil {
		t.Fatalf("R2: allowed host api.anthropic.com should pass: %v", err)
	}

	// 6. AC-3.15: Cordis Isolate execution-world swap & reversible harness registration.
	iso := ctx.Isolate(sbseam.ServiceKey)
	mockSB := &mockSandboxRunner{}
	_, _ = iso.Provide(sbseam.ServiceKey, mockSB)
	gotSB, err := cordis.MustUse[sbseam.Runner](iso, sbseam.ServiceKey)
	if err != nil || gotSB.Name() != "mock-world" {
		t.Fatalf("AC-3.15 expected mock-world sandbox in Isolate realm, got %v (%v)", gotSB, err)
	}
	unreg := hr.Register(dummyHarness{})
	if _, ok := hr.Get("dummy-test"); !ok {
		t.Fatal("expected dummy-test harness registered")
	}
	unreg()
	if _, ok := hr.Get("dummy-test"); ok {
		t.Fatal("expected dummy-test harness removed after Dispose")
	}
}

type mockSandboxRunner struct{}

func (*mockSandboxRunner) Name() string { return "mock-world" }
func (*mockSandboxRunner) Prepare(spec sbseam.Spec) (sbseam.Instance, error) {
	return &mockSandboxInst{spec: spec}, nil
}

type mockSandboxInst struct{ spec sbseam.Spec }

func (m *mockSandboxInst) Spec() sbseam.Spec { return m.spec }
func (*mockSandboxInst) Exec(_ context.Context, _ []string, _ string) (sbseam.ExecResult, error) {
	return sbseam.ExecResult{Stdout: "mock-ok"}, nil
}
func (*mockSandboxInst) CheckHostAllowed(_ string, _ int) error { return nil }
func (*mockSandboxInst) Cleanup() error                         { return nil }

type dummyHarness struct{}

func (dummyHarness) Type() string { return "dummy-test" }
func (dummyHarness) Run(_ context.Context, _ hseam.Request) (hseam.Result, error) {
	return hseam.Result{}, nil
}

func TestK12_MissingSecretFailsFast(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	y := `apiVersion: faktri/v1
bay:
  id: sec-bay
  name: Secret Bay
  repo:
    url: https://github.com/acme/sec-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdWriteFile("built.txt", "ok") + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdCheckFileExists("built.txt") + `"
  - id: deploy
    role: deploy
    harness: ci-shell
    needs: [verify]
    command: "` + testutil.CmdWriteFile("should_not_exist.txt", "bad") + `"
    secrets: [MISSING_DEPLOY_KEY]
`
	initGitBay(t, ctx, y, nil)
	run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "sec-bay", InitiatorID: "usr_admin", AutoApprove: true})
	if err == nil || exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("K12 expected exit code 4 (Auth) on missing secret, got err=%v run=%+v", err, run)
	}
	if !strings.Contains(err.Error(), "MISSING_DEPLOY_KEY") {
		t.Fatalf("K12 error should name missing secret, got: %v", err)
	}
}
