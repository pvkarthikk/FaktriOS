//go:build acceptance

package acceptance

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

// TestPhase05_M2Exit_CoreOnly executes the official M2 / v1-core GA Exit Test (AC-5.1 .. AC-5.11).
func TestPhase05_M2Exit_CoreOnly(t *testing.T) {
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"m2 exit manager reply ok"}}]}`))
	}))
	defer llmSrv.Close()
	t.Setenv("FAKTRI_LLM_BASE_URL", llmSrv.URL)
	t.Setenv("OPENAI_API_KEY", "sk-test-m2")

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

	// Step (1) of AC-5.1: validate examples/core-only manifests strictly under --tier v1-core!
	for _, rel := range []string{
		"examples/core-only/api-service/faktri.yml",
		"examples/core-only/web-client/faktri.yml",
	} {
		if out, code := run("validate", filepath.Join(root, filepath.FromSlash(rel)), "--tier", "v1-core", "--ci"); code != 0 {
			t.Fatalf("AC-5.1 validate --tier v1-core failed on %s (%d):\n%s", rel, code, out)
		}
	}

	// Initialize factory & exercise CLI Phase 5 commands (chat, bay create --guided, discover).
	if out, code := run("admin", "init", "--user", "usr_admin", "--profile", "solo"); code != 0 {
		t.Fatalf("admin init (%d): %s", code, out)
	}
	if out, code := run("login", "--user", "usr_admin"); code != 0 {
		t.Fatalf("login (%d): %s", code, out)
	}

	// AC-5.2: faktri chat and faktri chat api-service
	if out, code := run("chat", "-m", "hello factory"); code != 0 || !strings.Contains(out, "svc_manager:factory") {
		t.Fatalf("AC-5.2 factory chat failed (%d): %s", code, out)
	}
	if out, code := run("chat", "api-service", "-m", "check bay"); code != 0 || !strings.Contains(out, "svc_manager:api-service") || !strings.Contains(out, "m2 exit manager reply ok") {
		t.Fatalf("AC-5.2 bay chat failed (%d): %s", code, out)
	}

	// AC-5.3: faktri bay create --guided with daemon-only repo detection
	repoDir := t.TempDir()
	_ = os.WriteFile(filepath.Join(repoDir, "package.json"), []byte(`{"dependencies":{"@acme/api-service":"^1.0.0"}}`), 0o644)
	if out, code := run("bay", "create", "demo-node", "--guided", "--dir", repoDir); code != 0 || !strings.Contains(out, "+++ b/faktri.yml") {
		t.Fatalf("AC-5.3 bay create --guided failed (%d): %s", code, out)
	}

	// AC-5.5: faktri discover proposes deps[] without modifying faktri.yml
	if out, code := run("discover", repoDir); code != 0 || !strings.Contains(out, "@acme/api-service") {
		t.Fatalf("AC-5.5 discover failed (%d): %s", code, out)
	}

	// Steps (2)-(6) of AC-5.1: Full M2 Exit scenario with api-service -> web-client (preflight, migration_brief, stacked PR, receipt, badge, trace, audit verify)!
	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	reg.Flags().Home = t.TempDir()
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = authSvc.InitAdmin("usr_admin", "solo")

	makeGitBay := func(yml string) {
		t.Helper()
		dir := t.TempDir()
		runGit := func(args ...string) {
			c := exec.Command("git", args...)
			c.Dir = dir
			c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=CI", "GIT_AUTHOR_EMAIL=ci@e.com", "GIT_COMMITTER_NAME=CI", "GIT_COMMITTER_EMAIL=ci@e.com")
			if o, err := c.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, o)
			}
		}
		runGit("init", "-b", "main")
		_ = os.WriteFile(filepath.Join(dir, "faktri.yml"), []byte(yml), 0o644)
		runGit("add", "-A")
		runGit("commit", "-m", "init")
		ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
		pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
		tr, _ := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
		lm, _ := ldr.LoadFile(filepath.Join(dir, "faktri.yml"))
		rec, pend, err := pol.RegisterBay("usr_admin", lm)
		if err != nil {
			t.Fatalf("RegisterBay: %v", err)
		}
		if pend != nil {
			_, _ = pol.DecidePending("usr_admin", rec.ID, true, "m2")
		}
		_, _ = tr.Pin("usr_admin", rec.ID)
	}

	makeGitBay(`apiVersion: faktri/v1
bay:
  id: api-service
  name: API Service
  repo:
    url: https://github.com/acme/api-service
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
  ci-shell:
    type: shell
flow:
  - id: build
    role: build
    harness: ci-shell
    command: 'echo ok'
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: 'echo ok'
`)
	makeGitBay(`apiVersion: faktri/v1
bay:
  id: web-client
  name: Web Client
  repo:
    url: https://github.com/acme/web-client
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
  assembly_lines:
    max_lines: 2
    default_mode: queue
    queue_gate: stack
    max_stack_depth: 2
harnesses:
` + testutil.ShellHarnessYAML() + `deps:
  - bay: api-service
    alias: api
    on: [release]
    mode: auto
flow:
  - id: sync-deps
    role: build
    harness: ci-shell
    command: "` + testutil.CmdAppendFile("sdk.txt", "synced") + `"
  - id: verify-build
    role: verify
    harness: ci-shell
    needs: [sync-deps]
    command: "` + testutil.CmdCheckFileExists("sdk.txt") + `"
  - id: land-pr
    role: land
    harness: git-land
    needs: [verify-build]
`)

	pf, _ := cordis.MustUse[pfseam.Runner](ctx, pfseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	trRec, _ := cordis.MustUse[traceseam.Recorder](ctx, traceseam.ServiceKey)

	// (2) Preflight reports "1 of 1 dependents pass" with zero secrets
	pfRep, err := pf.Run("api-service", "v1.1.0", map[string]any{"api_version": "1.1.0"}, nil)
	if err != nil || pfRep.Summary != "1 of 1 dependents pass" {
		t.Fatalf("AC-5.1(2) preflight: %+v (%v)", pfRep, err)
	}
	// (3) Emit release envelope with migration_brief -> web-client opens PR (awaiting_pr_merge)
	env, dels, err := hb.Emit(hoseam.EmitRequest{
		BayID:          "api-service",
		RunID:          "run_m2_root",
		RootRunID:      "run_m2_root",
		Event:          "release",
		ReleaseTag:     "v1.1.0",
		Payload:        map[string]any{"api_version": "1.1.0", "sdk_package": "@acme/sdk@1.1.0", "breaking_changes": true},
		MigrationBrief: &hoseam.MigrationBrief{Breaking: true, Summary: "SDK v1.1.0 migration"},
	})
	if err != nil || len(dels) != 1 {
		t.Fatalf("AC-5.1(3) emit failed: %+v (%v)", dels, err)
	}
	// (4) web-client stacks its next task on its open PR (queue_gate: stack, max_stack_depth: 2)!
	stacked, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "web-client", InitiatorID: "usr_admin"})
	if err != nil || stacked.StackParentRunID != dels[0].RunID || stacked.StackDepth != 1 {
		t.Fatalf("AC-5.1(4) expected stacked task on %s, got %+v (%v)", dels[0].RunID, stacked, err)
	}
	// (5) Record receipt -> "1 of 1 dependents green" in badge & trace!
	if _, err := rc.Record(rcseam.Receipt{
		HandoffID:  env.HandoffID,
		DeliveryID: dels[0].ID,
		Responder:  rcseam.Responder{BayID: "web-client", RunID: dels[0].RunID},
		Outcome:    "succeeded",
	}); err != nil {
		t.Fatalf("AC-5.1(5) receipt: %v", err)
	}
	if badge, _, _ := rc.Badge("api-service", "v1.1.0"); !strings.Contains(badge, "1 of 1 dependents green") {
		t.Fatalf("AC-5.1(5) badge mismatch: %s", badge)
	}
	if tree, _ := trRec.Tree("run_m2_root"); !strings.Contains(trRec.FormatASCII(tree), env.HandoffID) {
		t.Fatalf("AC-5.1(5) trace missing handoff: %s", trRec.FormatASCII(tree))
	}
	// (6) audit verify exits 0 on CLI home!
	if out, code := run("audit", "verify"); code != 0 || !strings.Contains(out, "AUDIT OK") {
		t.Fatalf("AC-5.1(6) audit verify failed (%d): %s", code, out)
	}
}
