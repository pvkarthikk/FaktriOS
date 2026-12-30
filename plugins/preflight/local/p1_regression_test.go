package preflightlocal_test

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func regBay(t *testing.T, ctx *cordis.Context, yml string) {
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
	runGit("config", "user.email", "t@faktri.local")
	runGit("config", "user.name", "Faktri Test")
	runGit("add", "faktri.yml")
	runGit("commit", "-m", "init")
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	lm, err := ldr.LoadFile(p)
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	if _, _, err := pol.RegisterBay("usr_admin", lm); err != nil {
		t.Fatalf("register %s: %v", lm.Manifest.Bay.ID, err)
	}
}

func TestP1_15_PreflightRequireAllPassAndSimulateValidation(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	cliReg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)

	regBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: pf-prov
  name: PF Provider
  repo: { url: https://github.com/acme/pf-prov, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  review: { mode: none }
  preflight: { enabled: true, require_all_pass: true }
outputs:
  release:
    source: .faktri/outputs/release.json
    schema:
      type: object
      required: [version]
      properties:
        version: { type: string }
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
  - id: release
    role: release
    harness: ci-shell
    needs: [verify]
    outputs_file: .faktri/outputs/release.json
    command: "`+testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/release.json", `{\"version\":\"1.0.0\"}`)+`"
`)

	regBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: pf-dep-fail
  name: PF Failing Dependent
  repo: { url: https://github.com/acme/pf-dep-fail, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: pf-prov
    alias: prov
    on: [release]
    mode: notify
    when: "$.payload.env == 'prod'"
    input_schema:
      type: object
      required: [version, env]
      properties:
        version: { type: string }
        env: { type: string }
    map:
      ver: $.payload.version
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

	// 1. Release on pf-prov MUST be blocked by failing pf-dep-fail preflight and emit 0 handoffs!
	run, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "pf-prov", TriggerType: "cli", InitiatorID: "usr_admin"})
	if err == nil || run.Status != "failed" || run.CancelReason != "preflight_failed" {
		t.Fatalf("P1.15 expected preflight_failed blocking release, got run=%+v err=%v", run, err)
	}
	if envs, _ := hb.Ledger("pf-prov", 10); len(envs) != 0 {
		t.Fatalf("P1.15 blocked release emitted %d handoffs (want 0)", len(envs))
	}

	// 2. simulate-handoff rejects invalid schema payload with exitcode.Contract.
	tmp := t.TempDir()
	badFile := filepath.Join(tmp, "bad.json")
	_ = os.WriteFile(badFile, []byte(`{"version":123,"env":"prod"}`), 0o644)
	var out bytes.Buffer
	root := cliReg.Root()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"simulate-handoff", "pf-dep-fail", "--from", "pf-prov", "--payload", badFile})
	simErr := root.Execute()
	if exitcode.Code(simErr) != exitcode.Contract {
		t.Fatalf("P1.15 simulate-handoff bad schema expected exitcode.Contract, got %v out=%s", simErr, out.String())
	}

	// 3. simulate-handoff filters out non-matching when condition cleanly.
	devFile := filepath.Join(tmp, "dev.json")
	_ = os.WriteFile(devFile, []byte(`{"version":"1.0.0","env":"dev"}`), 0o644)
	out.Reset()
	root.SetArgs([]string{"simulate-handoff", "pf-dep-fail", "--from", "pf-prov", "--payload", devFile})
	if err := root.Execute(); err != nil || !strings.Contains(out.String(), "filtered_out") {
		t.Fatalf("P1.15 simulate-handoff expected filtered_out, got err=%v out=%s", err, out.String())
	}
}
