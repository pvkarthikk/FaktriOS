package rolloutstaged_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	rlseam "github.com/pvkarthikk/FaktriOS/internal/seams/rollout"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func initTestBay(t *testing.T, ctx *cordis.Context, yml string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "faktri.yml")
	if err := os.WriteFile(p, []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-b", "main")
	runGit("config", "user.email", "test@faktri.local")
	runGit("config", "user.name", "Faktri Test")
	runGit("add", "faktri.yml")
	runGit("commit", "-m", "init")
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	lm, err := ldr.LoadFile(p)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	rec, pend, err := pol.RegisterBay("usr_admin", lm)
	if err != nil {
		t.Fatalf("register bay %s: %v", lm.Manifest.Bay.ID, err)
	}
	if pend != nil {
		if _, err := pol.DecidePending("usr_admin", rec.ID, true, "ok"); err != nil {
			t.Fatalf("DecidePending %s: %v", rec.ID, err)
		}
	}
}

// P1.16: Staged rollout delivers Wave 0 only, auto-advances to Wave 1 on auto-receipt,
// delivers Wave 1, and auto-completes when Wave 1 succeeds; failing Wave 0 auto-withdraws
// before Wave 1 is ever delivered.
func TestP1_16_StagedRolloutWaveDeliveryAndAutoAdvance(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount federated: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rl, _ := cordis.MustUse[rlseam.Engine](ctx, rlseam.ServiceKey)

	initTestBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: rl-prov
  name: Rollout Provider
  repo: { url: https://github.com/acme/rl-prov, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdTrue()+`"
`)

	for _, id := range []string{"wave-a", "wave-b"} {
		initTestBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: `+id+`
  name: `+id+`
  repo: { url: https://github.com/acme/`+id+`, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: rl-prov
    alias: prov
    on: [release]
    mode: auto
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdTrue()+`"
`)
	}

	initTestBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: wave-fail
  name: Wave Fail
  repo: { url: https://github.com/acme/wave-fail, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: rl-prov
    alias: prov
    on: [release]
    mode: auto
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdFalse()+`"
`)

	// 1. Happy path: Emit with DeferDelivery -> Start([wave-a], [wave-b]) -> auto-receipts advance Wave 0 -> Wave 1 -> completed!
	env1, dels1, err := hb.Emit(hoseam.EmitRequest{
		BayID: "rl-prov", RunID: "rl_r1", Event: "release",
		Payload: map[string]any{"version": "1.0.0"}, DeferDelivery: true,
	})
	if err != nil || len(dels1) != 0 {
		t.Fatalf("expected deferred emit with 0 deliveries, got dels=%d err=%v", len(dels1), err)
	}
	out1, err := rl.Start("rl-prov", env1.HandoffID, []rlseam.Wave{
		{Name: "canary", Bays: []string{"wave-a"}},
		{Name: "general", Bays: []string{"wave-b"}},
	}, 1, true)
	if err != nil {
		t.Fatalf("Start rollout 1: %v", err)
	}
	if out1.Status != "completed" {
		dels, _ := hb.Deliveries(env1.HandoffID)
		t.Fatalf("P1.16 expected rollout auto-advanced and completed via EventReceipt, got %+v dels=%+v", out1, dels)
	}
	delivered1, _ := hb.Deliveries(env1.HandoffID)
	seen := map[string]string{}
	for _, d := range delivered1 {
		seen[d.TargetBayID] = d.Status
	}
	if seen["wave-a"] != "delivered" || seen["wave-b"] != "delivered" {
		t.Fatalf("P1.16 expected both wave-a and wave-b delivered, got %+v", seen)
	}

	// 2. Failure path: Wave 0 fails -> auto-withdraws handoff BEFORE Wave 1 is ever delivered!
	env2, _, err := hb.Emit(hoseam.EmitRequest{
		BayID: "rl-prov", RunID: "rl_r2", Event: "release",
		Payload: map[string]any{"version": "1.1.0"}, DeferDelivery: true,
	})
	if err != nil {
		t.Fatalf("Emit 2: %v", err)
	}
	out2, err := rl.Start("rl-prov", env2.HandoffID, []rlseam.Wave{
		{Name: "canary", Bays: []string{"wave-fail"}},
		{Name: "general", Bays: []string{"wave-b"}},
	}, 1, true)
	if err != nil {
		t.Fatalf("Start rollout 2: %v", err)
	}
	if out2.Status != "withdrawn" || !hb.IsWithdrawn(env2.HandoffID) {
		t.Fatalf("P1.16 expected failing Wave 0 to auto-withdraw rollout and handoff, got status=%s withdrawn=%v", out2.Status, hb.IsWithdrawn(env2.HandoffID))
	}
	delivered2, _ := hb.Deliveries(env2.HandoffID)
	for _, d := range delivered2 {
		if d.TargetBayID == "wave-b" {
			t.Fatalf("P1.16 wave-b must NEVER be delivered after Wave 0 failed and auto-withdrew!")
		}
	}
}
