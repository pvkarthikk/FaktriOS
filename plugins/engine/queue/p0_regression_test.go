package enginequeue_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func setupP0Engine(t *testing.T) *cordis.Context {
	t.Helper()
	home := t.TempDir()
	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	reg.Flags().Home = home
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	if _, err := au.InitAdmin("usr_admin", "solo"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	return ctx
}

func registerP0Bay(t *testing.T, ctx *cordis.Context, manifestYAML string) string {
	t.Helper()
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		c := exec.Command("git", args...)
		c.Dir = repo
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com")
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	_ = os.WriteFile(filepath.Join(repo, "faktri.yml"), []byte(manifestYAML), 0o644)
	runGit("add", "-A")
	runGit("commit", "-m", "init")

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
		if _, err := pol.DecidePending("usr_admin", rec.ID, true, "ok"); err != nil {
			t.Fatalf("DecidePending: %v", err)
		}
	}
	_, _ = tr.Pin("usr_admin", rec.ID)
	return repo
}

// P0.1: Successful release stage automatically emits handoff envelope & triggers consumer.
// P0.7: Completed consumer run automatically generates signed receipt without manual rc.Record.
func TestP0_1_And_P0_7_AutoReleaseHandoffAndAutoReceipt(t *testing.T) {
	ctx := setupP0Engine(t)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)

	providerYML := `apiVersion: faktri/v1
bay:
  id: prov-auto
  name: Auto Provider
  repo: { url: https://github.com/acme/prov-auto, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
outputs:
  release:
    source: .faktri/outputs/release.json
    schema:
      type: object
      required: [version]
      properties:
        version: { type: string }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/release.json", `{\"version\":\"v2.3.4\"}`) + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
  - id: release
    role: release
    harness: ci-shell
    needs: [verify]
    outputs_file: .faktri/outputs/release.json
    command: "` + testutil.CmdTrue() + `"
`
	consumerYML := `apiVersion: faktri/v1
bay:
  id: cons-auto
  name: Auto Consumer
  repo: { url: https://github.com/acme/cons-auto, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: prov-auto
    alias: prov
    on: [release]
    mode: auto
    map:
      ver: $.payload.version
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdCheckFileExists(".faktri/run-context/inputs.json") + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
`
	registerP0Bay(t, ctx, providerYML)
	registerP0Bay(t, ctx, consumerYML)

	run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "prov-auto", InitiatorID: "usr_admin", AutoApprove: true})
	if err != nil || run.Status != "completed" {
		t.Fatalf("P0.1 provider run failed: %+v (%v)", run, err)
	}
	envs, err := hb.Ledger("prov-auto", 10)
	if err != nil || len(envs) != 1 || envs[0].Source.ReleaseTag != "v2.3.4" {
		t.Fatalf("P0.1 expected 1 automatically emitted handoff envelope with tag v2.3.4, got %+v (%v)", envs, err)
	}
	ru, err := rc.Rollup(envs[0].HandoffID)
	if err != nil || ru.Succeeded != 1 || ru.Total != 1 {
		t.Fatalf("P0.7 expected automatic succeeded receipt (1/1), got %+v (%v)", ru, err)
	}
}

// P0.2: Missing, malformed, or schema-invalid release outputs must fail the run and emit zero handoffs.
func TestP0_2_OutputValidationFailuresBlockHandoff(t *testing.T) {
	cases := []struct {
		name string
		cmd  string
	}{
		{"missing", testutil.CmdTrue()},
		{"malformed", testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/release.json", "{not-json")},
		{"schema_invalid", testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/release.json", `{\"version\":123}`)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx := setupP0Engine(t)
			eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
			hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
			yml := `apiVersion: faktri/v1
bay:
  id: prov-bad
  name: Bad Output Provider
  repo: { url: https://github.com/acme/prov-bad, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
outputs:
  release:
    source: .faktri/outputs/release.json
    schema:
      type: object
      required: [version]
      properties:
        version: { type: string }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + tc.cmd + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
  - id: release
    role: release
    harness: ci-shell
    needs: [verify]
    outputs_file: .faktri/outputs/release.json
    command: "` + testutil.CmdTrue() + `"
`
			registerP0Bay(t, ctx, yml)
			run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "prov-bad", InitiatorID: "usr_admin", AutoApprove: true})
			if err == nil || run.Status != "failed" {
				t.Fatalf("P0.2 (%s) expected failed run, got status=%s err=%v", tc.name, run.Status, err)
			}
			envs, _ := hb.Ledger("prov-bad", 5)
			if len(envs) != 0 {
				t.Fatalf("P0.2 (%s) must emit 0 handoffs on invalid output, got %d", tc.name, len(envs))
			}
		})
	}
}

// P0.6: Stage `when`, `needs_policy: allow-skipped`, and S4 verify enforcement.
func TestP0_6_StageWhenAndAllowSkippedAndS4(t *testing.T) {
	ctx := setupP0Engine(t)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	yml := `apiVersion: faktri/v1
bay:
  id: when-bay
  name: When Bay
  repo: { url: https://github.com/acme/when-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdTrue() + `"
  - id: opt-skip
    role: build
    harness: ci-shell
    needs: [build]
    when: "inputs.run_opt == true"
    command: "` + testutil.CmdTrue() + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build, opt-skip]
    needs_policy: allow-skipped
    command: "` + testutil.CmdTrue() + `"
  - id: blocked-by-skip
    role: build
    harness: ci-shell
    needs: [opt-skip]
    command: "` + testutil.CmdTrue() + `"
`
	registerP0Bay(t, ctx, yml)
	run, err := eng.Enqueue(engseam.EnqueueRequest{
		BayID:       "when-bay",
		InitiatorID: "usr_admin",
		Inputs:      map[string]any{"run_opt": false},
		AutoApprove: true,
	})
	if err != nil || run.Status != "completed" {
		t.Fatalf("P0.6 run failed: %+v (%v)", run, err)
	}
	status := map[string]string{}
	for _, st := range run.Stages {
		status[st.StageID] = st.Status
	}
	if status["opt-skip"] != "skipped" {
		t.Fatalf("P0.6 expected opt-skip skipped, got %v", status)
	}
	if status["verify"] != "passed" {
		t.Fatalf("P0.6 allow-skipped verify must pass when build passed and opt-skip skipped, got %v", status)
	}
	if status["blocked-by-skip"] != "skipped" {
		t.Fatalf("P0.6 default all-succeeded downstream of skipped stage must skip, got %v", status)
	}

	// S4: if verify is skipped, release stage MUST fail!
	s4YML := `apiVersion: faktri/v1
bay:
  id: s4-bay
  name: S4 Bay
  repo: { url: https://github.com/acme/s4-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdTrue() + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    when: "false"
    command: "` + testutil.CmdTrue() + `"
  - id: release
    role: release
    harness: ci-shell
    needs: [build, verify]
    needs_policy: allow-skipped
    command: "` + testutil.CmdTrue() + `"
`
	registerP0Bay(t, ctx, s4YML)
	s4Run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "s4-bay", InitiatorID: "usr_admin", AutoApprove: true})
	if err == nil || s4Run.Status != "failed" || !strings.Contains(s4Run.CancelReason, "s4_missing_verify") {
		t.Fatalf("P0.6/S4 expected release blocked without passing verify, got status=%s reason=%s err=%v", s4Run.Status, s4Run.CancelReason, err)
	}
}

// P0.8: Serial task queued behind a run with NO PR stays `queued` (not `awaiting_merge`) and drains on completion.
// P0.9: Explicit human-gate pauses once, approves, and advances to completion without looping.
func TestP0_8_And_P0_9_NoQueueDeadlockAndHumanGateAdvances(t *testing.T) {
	ctx := setupP0Engine(t)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)

	yml := `apiVersion: faktri/v1
bay:
  id: gate-bay
  name: Gate Bay
  repo: { url: https://github.com/acme/gate-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  assembly_lines:
    max_lines: 1
    default_mode: queue
    queue_gate: wait-merge
harnesses:
` + testutil.ShellHarnessYAML() + `  approval:
    type: human-gate
flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdTrue() + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
  - id: gate
    role: gate
    harness: approval
    needs: [verify]
  - id: finish
    role: build
    harness: ci-shell
    needs: [gate]
    command: "` + testutil.CmdTrue() + `"
`
	registerP0Bay(t, ctx, yml)

	r1, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "gate-bay", InitiatorID: "usr_admin"})
	if err != nil || r1.Status != "awaiting_approval" || r1.ApprovalID == "" {
		t.Fatalf("P0.9 expected r1 awaiting_approval at human-gate, got %+v (%v)", r1, err)
	}
	// P0.8: Enqueue r2 while r1 is awaiting_approval (NO open PR branch!).
	r2, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "gate-bay", InitiatorID: "usr_admin"})
	if err != nil {
		t.Fatalf("enqueue r2: %v", err)
	}
	if r2.Status != "queued" || strings.HasPrefix(r2.Status, "awaiting_merge:") {
		t.Fatalf("P0.8 expected r2 status='queued' when r1 has no PR, got %q", r2.Status)
	}

	// P0.9: Approve r1 once -> resume -> MUST complete cleanly with NO second approval loop!
	if _, err := ap.Decide(r1.ApprovalID, r1.BoundDigest, "usr_admin", true, "LGTM"); err != nil {
		t.Fatalf("decide r1: %v", err)
	}
	r1Done, err := eng.ResumeAfterApproval(r1.ID)
	if err != nil || r1Done.Status != "completed" {
		t.Fatalf("P0.9 expected r1 completed after single gate approval, got status=%s err=%v stages=%+v", r1Done.Status, err, r1Done.Stages)
	}
	allApprovals, _ := ap.List("gate-bay", "")
	r1Approvals := 0
	for _, a := range allApprovals {
		if a.RunID == r1.ID {
			r1Approvals++
		}
	}
	if r1Approvals != 1 {
		t.Fatalf("P0.9 human-gate looped: expected exactly 1 approval for r1, got %d", r1Approvals)
	}

	// P0.8: Completing r1 automatically drained r2 into awaiting_approval (NOT stuck in queued/awaiting_merge)!
	r2Now, _ := eng.RunDetail(r2.ID)
	if r2Now == nil || r2Now.Status != "awaiting_approval" {
		t.Fatalf("P0.8 expected r2 auto-drained to awaiting_approval after r1 finished, got %+v", r2Now)
	}
}
