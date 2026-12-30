package enginequeue_test

import (
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
)

func TestItem12_ShellArgvExecutionAndLogCapture(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	val, _ := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)

	// 1. argv: [git, --version] executes without shell wrapper and captures stdout in logs.
	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: argv-bay
  name: Argv Bay
  repo: { url: https://github.com/acme/argv-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: verify
    role: verify
    harness: ci-shell
    argv: [git, --version]
`, nil)

	run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "argv-bay", InitiatorID: "usr_admin"})
	if err != nil {
		t.Fatalf("item 12 enqueue failed: %v", err)
	}
	if run.Status != "completed" {
		t.Fatalf("item 12 expected run completed, got %s (reason=%s)", run.Status, run.CancelReason)
	}
	logs, err := eng.Logs(run.ID, "verify")
	if err != nil {
		t.Fatalf("item 12 get logs failed: %v", err)
	}
	if !strings.Contains(strings.ToLower(logs), "git version") {
		t.Fatalf("item 12 expected captured stdout containing 'git version', got %q", logs)
	}

	// 2. S2 rejects forbidden interpolation inside stage argv elements.
	badManifest := `apiVersion: faktri/v1
bay:
  id: bad-argv
  name: Bad Argv
  repo: { url: https://github.com/acme/bad-argv, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: verify
    role: verify
    harness: ci-shell
    argv: [git, "${inputs.ref}"]
`
	lm, err := ldr.LoadBytes("faktri.yml", []byte(badManifest))
	if err != nil {
		t.Fatalf("load bad-argv: %v", err)
	}
	diags := val.Validate(lm, mseam.ValidateOptions{Tier: "all"})
	foundS2 := false
	for _, d := range diags {
		if d.Rule == "S2" && strings.Contains(d.Path, "argv") {
			foundS2 = true
			break
		}
	}
	if !foundS2 {
		t.Fatalf("item 12 expected S2 error on argv interpolation, got %+v", diags)
	}
}

func TestItem16_SimulationRecordsSimulatedSkipped(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: sim-16
  name: Sim 16
  repo: { url: https://github.com/acme/sim-16, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
  - { id: land, role: land, harness: ci-shell, needs: [verify], command: "`+testutil.CmdFalse()+`" }
  - { id: release, role: release, harness: ci-shell, needs: [land], command: "`+testutil.CmdFalse()+`" }
  - { id: deploy, role: deploy, harness: ci-shell, needs: [release], command: "`+testutil.CmdFalse()+`" }
  - { id: rollback, role: rollback, harness: ci-shell, needs: [deploy], command: "`+testutil.CmdFalse()+`" }
`, nil)

	run, err := eng.Enqueue(engseam.EnqueueRequest{
		BayID:       "sim-16",
		TriggerType: "simulate",
		InitiatorID: "svc_simulate",
		Simulate:    true,
	})
	if err != nil {
		t.Fatalf("item 16 simulate failed: %v", err)
	}
	if run.Status != "completed" {
		t.Fatalf("item 16 expected simulated run completed, got %s", run.Status)
	}
	byStage := map[string]string{}
	for _, st := range run.Stages {
		byStage[st.StageID] = st.Status
	}
	for _, id := range []string{"build", "verify"} {
		if byStage[id] != "passed" {
			t.Fatalf("item 16 stage %s expected passed, got %q (%+v)", id, byStage[id], byStage)
		}
	}
	for _, id := range []string{"land", "release", "deploy", "rollback"} {
		if byStage[id] != "simulated_skipped" {
			t.Fatalf("item 16 stage %s expected simulated_skipped, got %q (%+v)", id, byStage[id], byStage)
		}
	}
}
