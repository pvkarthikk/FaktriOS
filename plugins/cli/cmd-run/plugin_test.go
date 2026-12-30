package cmdrun_test

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func execCLI(t *testing.T, ctx *cordis.Context, home string, args ...string) (string, error) {
	t.Helper()
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	root := reg.Root()
	var buf bytes.Buffer
	root.SetOut(&buf)
	root.SetErr(&buf)
	full := append([]string{"--home", home}, args...)
	root.SetArgs(full)
	err := root.Execute()
	return buf.String(), err
}

func makeGitManifest(t *testing.T, yml string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "faktri.yml")
	if err := os.WriteFile(p, []byte(yml), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "ci@example.com"},
		{"config", "user.name", "CI"},
		{"add", "faktri.yml"},
		{"commit", "-m", "init"},
	} {
		c := exec.Command("git", args...)
		c.Dir = dir
		if out, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return p
}

// TestQA01_ReleaseAndDeploySeparateTriggerTypeFromLifecycleEvent verifies that
// `faktri release` and `faktri deploy` set trigger_type="cli" (valid under
// handoff-envelope.v1.schema.json) while preserving the lifecycle event
// ("release" / "deploy") on the run and when-expression evaluation.
func TestQA01_ReleaseAndDeploySeparateTriggerTypeFromLifecycleEvent(t *testing.T) {
	home := t.TempDir()
	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	defer ctx.Dispose()

	if out, err := execCLI(t, ctx, home, "admin", "init", "--user", "usr_admin", "--profile", "solo"); err != nil {
		t.Fatalf("admin init: %v\n%s", err, out)
	}
	if out, err := execCLI(t, ctx, home, "login", "--user", "usr_admin"); err != nil {
		t.Fatalf("login: %v\n%s", err, out)
	}

	relManifest := makeGitManifest(t, `apiVersion: faktri/v1
bay:
  id: qa01-rel
  name: QA01 Release Bay
  repo:
    url: https://github.com/acme/qa01-rel
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
outputs:
  release:
    version: 1.0.0
    source: .faktri/outputs/release.json
    schema:
      type: object
      required: [version]
      properties:
        version: { type: string }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: verify
    role: verify
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: release
    role: release
    harness: ci-shell
    needs: [verify]
    when: "run.event == 'release' && trigger.type == 'cli'"
    outputs_file: .faktri/outputs/release.json
    command: "`+testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/release.json", `{\"version\":\"1.0.0\"}`)+`"
`)
	depManifest := makeGitManifest(t, `apiVersion: faktri/v1
bay:
  id: qa01-dep
  name: QA01 Deploy Bay
  repo:
    url: https://github.com/acme/qa01-dep
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
outputs:
  deploy:
    version: 1.0.0
    source: .faktri/outputs/deploy.json
    schema:
      type: object
      required: [version]
      properties:
        version: { type: string }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: verify
    role: verify
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: deploy
    role: deploy
    harness: ci-shell
    needs: [verify]
    when: "run.event == 'deploy' && trigger.type == 'cli'"
    outputs_file: .faktri/outputs/deploy.json
    command: "`+testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/deploy.json", `{\"version\":\"2.0.0\"}`)+`"
`)

	for _, tc := range []struct {
		bayID    string
		manifest string
		cmd      string
		event    string
	}{
		{bayID: "qa01-rel", manifest: relManifest, cmd: "release", event: "release"},
		{bayID: "qa01-dep", manifest: depManifest, cmd: "deploy", event: "deploy"},
	} {
		t.Run(tc.cmd, func(t *testing.T) {
			if out, err := execCLI(t, ctx, home, "register", tc.manifest); err != nil {
				t.Fatalf("register %s: %v\n%s", tc.bayID, err, out)
			}
			if out, err := execCLI(t, ctx, home, "trust", tc.bayID); err != nil {
				t.Fatalf("trust %s: %v\n%s", tc.bayID, err, out)
			}
			out, err := execCLI(t, ctx, home, tc.cmd, tc.bayID, "--auto-approve", "--json")
			if err != nil {
				t.Fatalf("faktri %s %s failed: %v\n%s", tc.cmd, tc.bayID, err, out)
			}
			var run engseam.Run
			if err := json.Unmarshal([]byte(out), &run); err != nil {
				t.Fatalf("decode run json: %v\n%s", err, out)
			}
			if run.Status != "completed" {
				t.Fatalf("expected completed run, got status=%q cancel_reason=%q", run.Status, run.CancelReason)
			}
			if run.TriggerType != "cli" {
				t.Fatalf("expected trigger_type=cli, got %q", run.TriggerType)
			}
			if run.Event != tc.event {
				t.Fatalf("expected event=%q, got %q", tc.event, run.Event)
			}
			hid, _ := run.Outputs["_emitted_handoff_id"].(string)
			if hid == "" {
				t.Fatalf("expected emitted handoff id in run outputs, got %+v", run.Outputs)
			}
			hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
			env, err := hb.Get(hid)
			if err != nil || env == nil {
				t.Fatalf("load emitted envelope %s: %v", hid, err)
			}
			if env.Event != tc.event {
				t.Fatalf("expected envelope.event=%q, got %q", tc.event, env.Event)
			}
			if env.Provenance == nil || env.Provenance.TriggerType != "cli" {
				t.Fatalf("expected envelope.provenance.trigger_type=cli, got %+v", env.Provenance)
			}
		})
	}
}
