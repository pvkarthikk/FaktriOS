//go:build acceptance

package acceptance

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/testutil"
)

func TestPhase04_MultiBay_Preflight_Simulate_Pause_Metrics_Badge(t *testing.T) {
	bin, root := buildTestBinary(t)
	home := t.TempDir()

	run := func(args ...string) (string, int) {
		t.Helper()
		full := append([]string{"--home", home}, args...)
		out, errOut, code := runCLI(t, bin, root, full...)
		if errOut != "" && out == "" {
			return errOut, code
		}
		if errOut != "" {
			return out + "\n" + errOut, code
		}
		return out, code
	}

	if out, code := run("admin", "init", "--user", "usr_admin", "--profile", "solo"); code != 0 {
		t.Fatalf("admin init: %s", out)
	}
	if out, code := run("login", "--user", "usr_admin"); code != 0 {
		t.Fatalf("login: %s", out)
	}
	_, _ = run("users", "add", "usr_op", "--role", "operator")

	makeRepo := func(yamlContent string) string {
		t.Helper()
		dir := t.TempDir()
		runGit := func(args ...string) {
			c := exec.Command("git", args...)
			c.Dir = dir
			c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=CI", "GIT_AUTHOR_EMAIL=ci@example.com", "GIT_COMMITTER_NAME=CI", "GIT_COMMITTER_EMAIL=ci@example.com")
			if o, err := c.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, o)
			}
		}
		runGit("init", "-b", "main")
		_ = os.WriteFile(filepath.Join(dir, "faktri.yml"), []byte(yamlContent), 0o644)
		runGit("add", "-A")
		runGit("commit", "-m", "init")
		return filepath.Join(dir, "faktri.yml")
	}

	provFile := makeRepo(`apiVersion: faktri/v1
bay:
  id: api-svc
  name: API Service
  repo:
    url: https://github.com/acme/api-svc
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
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdTrue() + `"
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
    command: "` + testutil.CmdWriteOutputsJSON(".faktri/outputs", ".faktri/outputs/release.json", `{\"version\":\"1.0.0\"}`) + `"
`)
	consFile := makeRepo(`apiVersion: faktri/v1
bay:
  id: web-cli
  name: Web Client
  repo:
    url: https://github.com/acme/web-cli
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
` + testutil.ShellHarnessYAML() + `deps:
  - bay: api-svc
    alias: api
    on: [release]
    mode: auto
    input_schema:
      type: object
      required: [version]
      properties:
        version: { type: string }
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
  - id: deploy
    role: deploy
    harness: ci-shell
    needs: [verify]
    command: "` + testutil.CmdNoop("should_not_run") + `"
`)
	for _, f := range []string{provFile, consFile} {
		if out, code := run("register", f); code != 0 {
			t.Fatalf("register %s (%d): %s", f, code, out)
		}
	}
	_, _ = run("policy", "approve", "web-cli")
	_, _ = run("trust", "api-svc")
	_, _ = run("trust", "web-cli")

	// AC-4.2: preflight reports "1 of 1 dependents pass".
	if out, code := run("preflight", "api-svc", "--ref", "v1.0.0"); code != 0 || !strings.Contains(out, "1 of 1 dependents pass") {
		t.Fatalf("AC-4.2 preflight failed (%d):\n%s", code, out)
	}

	// AC-4.12 (P1.15): simulate-handoff validates payload schema and skips deploy (N12).
	goodPayload := filepath.Join(t.TempDir(), "rel.json")
	_ = os.WriteFile(goodPayload, []byte(`{"version":"1.0.0"}`), 0o644)
	if out, code := run("simulate-handoff", "web-cli", "--from", "api-svc", "--payload", goodPayload); code != 0 || !strings.Contains(out, "deploy (deploy): simulated_skipped") {
		t.Fatalf("AC-4.12 simulate-handoff failed (%d):\n%s", code, out)
	}

	// Real end-to-end release workflow (P0.1 + P0.2 + P0.7):
	// `faktri run api-svc` executes release -> approve -> auto-emits handoff -> triggers web-cli -> approve -> auto-receipt recorded -> badge shows 1 of 1 dependents green!
	out, code := run("run", "api-svc", "--json")
	if code != 0 {
		t.Fatalf("real release run failed (%d):\n%s", code, out)
	}
	type runSummary struct {
		ID     string `json:"id"`
		Status string `json:"status"`
	}
	var relRun runSummary
	if err := json.Unmarshal([]byte(out), &relRun); err != nil || relRun.ID == "" {
		t.Fatalf("expected api-svc release run JSON, got %q (%v)", out, err)
	}
	if relRun.Status == "awaiting_approval" {
		if aOut, aCode := run("approve", relRun.ID); aCode != 0 {
			t.Fatalf("approve api-svc run %s failed (%d):\n%s", relRun.ID, aCode, aOut)
		}
		stOut, stCode := run("status", relRun.ID, "--json")
		if stCode != 0 {
			t.Fatalf("status api-svc run %s failed (%d):\n%s", relRun.ID, stCode, stOut)
		}
		if err := json.Unmarshal([]byte(stOut), &relRun); err != nil {
			t.Fatalf("decode api-svc status json %q: %v", stOut, err)
		}
	}
	if relRun.Status != "completed" {
		t.Fatalf("expected api-svc release run completed, got %+v", relRun)
	}

	// Verify handoff automatically triggered web-cli and approve it so auto-receipt is emitted (P0.7).
	webListOut, webListCode := run("status", "web-cli", "--json")
	if webListCode != 0 {
		t.Fatalf("status web-cli failed (%d):\n%s", webListCode, webListOut)
	}
	var webRuns []runSummary
	if err := json.Unmarshal([]byte(webListOut), &webRuns); err != nil || len(webRuns) == 0 {
		t.Fatalf("expected at least 1 handoff-triggered web-cli run, got %q (%v)", webListOut, err)
	}
	webRun := webRuns[0]
	if webRun.Status == "awaiting_approval" {
		if aOut, aCode := run("approve", webRun.ID); aCode != 0 {
			t.Fatalf("approve web-cli run %s failed (%d):\n%s", webRun.ID, aCode, aOut)
		}
	}

	// AC-4.11 (N14): Admin pauses link, operator denied resuming (exit 4), admin resumes cleanly.
	if out, code := run("pause", "--link", "api-svc:web-cli", "--reason", "window"); code != 0 {
		t.Fatalf("pause failed (%d): %s", code, out)
	}
	_, _ = run("login", "--user", "usr_op")
	if out, code := run("resume", "--link", "api-svc:web-cli"); code != 4 {
		t.Fatalf("AC-4.11 operator resume want exit 4, got %d:\n%s", code, out)
	}
	_, _ = run("login", "--user", "usr_admin")
	if out, code := run("resume", "--link", "api-svc:web-cli"); code != 0 {
		t.Fatalf("admin resume failed (%d): %s", code, out)
	}

	// AC-4.8 & AC-4.2: metrics and REAL release badge report "1 of 1 dependents green".
	if out, code := run("metrics", "web-cli"); code != 0 || !strings.Contains(out, "Metrics web-cli") {
		t.Fatalf("metrics failed (%d): %s", code, out)
	}
	if out, code := run("badge", "api-svc"); code != 0 || !strings.Contains(out, "1 of 1 dependents green") {
		t.Fatalf("badge failed (%d), expected '1 of 1 dependents green':\n%s", code, out)
	}
}
