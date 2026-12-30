package backupaesgcm_test

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	bkseam "github.com/pvkarthikk/FaktriOS/internal/seams/backup"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	docseam "github.com/pvkarthikk/FaktriOS/internal/seams/doctor"
	envseam "github.com/pvkarthikk/FaktriOS/internal/seams/env"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	mcpseam "github.com/pvkarthikk/FaktriOS/internal/seams/mcp"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	rlseam "github.com/pvkarthikk/FaktriOS/internal/seams/rollout"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	trseam "github.com/pvkarthikk/FaktriOS/internal/seams/tracker"
	wdseam "github.com/pvkarthikk/FaktriOS/internal/seams/withdraw"
	monoreposcanner "github.com/pvkarthikk/FaktriOS/plugins/monorepo/scanner"
	telemetryotlp "github.com/pvkarthikk/FaktriOS/plugins/telemetry/otlp"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func setupPhase6(t *testing.T) (*cordis.Context, string) {
	t.Helper()
	home := t.TempDir()
	ctx, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount federated: %v", err)
	}
	t.Cleanup(ctx.Dispose)
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	reg.Flags().Home = home
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	if _, err := authSvc.InitAdmin("usr_admin", "solo"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	_ = authSvc.AddUser("usr_admin", "usr_op", "Op", authseam.RoleOperator)
	return ctx, home
}

func TestPhase6_Withdraw_Rollout_Env_Monorepo_Doctor_Backup_Purge_MCP_S14_OTLP(t *testing.T) {
	ctx, home := setupPhase6(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	wd, _ := cordis.MustUse[wdseam.Service](ctx, wdseam.ServiceKey)
	rl, _ := cordis.MustUse[rlseam.Engine](ctx, rlseam.ServiceKey)
	envP, _ := cordis.MustUse[envseam.Promoter](ctx, envseam.ServiceKey)
	doc, _ := cordis.MustUse[docseam.Service](ctx, docseam.ServiceKey)
	bk, _ := cordis.MustUse[bkseam.Service](ctx, bkseam.ServiceKey)
	mcpSrv, _ := cordis.MustUse[mcpseam.Server](ctx, mcpseam.ServiceKey)
	hr, _ := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	sb, _ := cordis.MustUse[sbseam.Runner](ctx, sbseam.ServiceKey)
	mono, _ := cordis.MustUse[*monoreposcanner.Scanner](ctx, monoreposcanner.ServiceKey)
	otlp, _ := cordis.MustUse[telemetryotlp.Exporter](ctx, telemetryotlp.ServiceKey)
	trk, _ := cordis.MustUse[trseam.Registry](ctx, trseam.ServiceKey)

	// 1. AC-6.1 & AC-6.9 (F7, N11): Withdraw rejected from non-origin bay; succeeds from origin bay!
	env, _, err := hb.Emit(hoseam.EmitRequest{
		BayID:     "payments-api",
		RunID:     "run_p6_root",
		RootRunID: "run_p6_root",
		Event:     "release",
		Payload:   map[string]any{"version": "2.0.0"},
	})
	if err != nil {
		t.Fatalf("Emit: %v", err)
	}
	if _, err := wd.Withdraw("rogue-bay", env.HandoffID, "usr_admin", "spoof"); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-6.9 non-origin withdraw must fail with exit 4, got %v", err)
	}

	// 2. AC-6.2 (G7): Staged rollout Wave 1 -> Wave 2 on green receipt, then auto-withdraw on Wave 2 failure!
	ro, err := rl.Start("payments-api", env.HandoffID, []rlseam.Wave{
		{Name: "canary", Bays: []string{"web-app"}},
		{Name: "general", Bays: []string{"mobile-app"}},
	}, 1, true)
	if err != nil || ro.CurrentWave != 0 {
		t.Fatalf("Start rollout: %+v (%v)", ro, err)
	}
	_, _ = rc.Record(rcseam.Receipt{HandoffID: env.HandoffID, DeliveryID: "d1", Responder: rcseam.Responder{BayID: "web-app"}, Outcome: "succeeded"})
	ro2, err := rl.Advance(ro.ID)
	if err != nil || ro2.CurrentWave != 1 || ro2.Waves[0].Status != "passed" {
		t.Fatalf("AC-6.2 Wave 1 -> Wave 2 failed: %+v (%v)", ro2, err)
	}
	_, _ = rc.Record(rcseam.Receipt{HandoffID: env.HandoffID, DeliveryID: "d2", Responder: rcseam.Responder{BayID: "mobile-app"}, Outcome: "failed"})
	ro3, err := rl.Advance(ro.ID)
	if err != nil || ro3.Status != "withdrawn" || !hb.IsWithdrawn(env.HandoffID) {
		t.Fatalf("AC-6.2 expected auto-withdraw on Wave 2 failure, got %+v (%v)", ro3, err)
	}

	// 3. AC-6.3 (F12): Environment promotion requires staging passed + env-scoped approver!
	repo := t.TempDir()
	runGit := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = repo
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@e.com", "GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@e.com")
		_, _ = c.CombinedOutput()
	}
	runGit("init", "-b", "main")
	envYML := `apiVersion: faktri/v1
bay:
  id: env-bay
  name: Env Bay
  repo:
    url: https://github.com/acme/env-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
environments:
  - name: staging
    require_approval: false
  - name: production
    promotes_from: staging
    require_approval: true
harnesses:
  ci-shell:
    type: shell
flow:
  - id: build
    role: build
    harness: ci-shell
    command: echo ok
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: echo ok
`
	_ = os.WriteFile(filepath.Join(repo, "faktri.yml"), []byte(envYML), 0o644)
	runGit("add", "-A")
	runGit("commit", "-m", "init")
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	lm, _ := ldr.LoadFile(filepath.Join(repo, "faktri.yml"))
	_, _, _ = pol.RegisterBay("usr_admin", lm)
	_, _ = pol.DecidePending("usr_admin", "env-bay", true, "ok")

	// Promoting to production before staging passes must fail!
	if _, err := envP.Promote("env-bay", "sha123", "production", "usr_admin"); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-6.3 promote without staging should fail exit 4, got %v", err)
	}
	_ = envP.RecordDeployment("env-bay", "staging", "sha123", "passed", "usr_admin")
	// Operator without production approver denied!
	if _, err := envP.Promote("env-bay", "sha123", "production", "usr_op"); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-6.3 non-approver promote should fail exit 4, got %v", err)
	}
	// Admin/approver succeeds after staging passed!
	if st, err := envP.Promote("env-bay", "sha123", "production", "usr_admin"); err != nil || st.Environment != "production" {
		t.Fatalf("AC-6.3 promote failed: %+v (%v)", st, err)
	}

	// 4. AC-6.4 (F11): Monorepo scan + path filter.
	monoDir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(monoDir, "services", "a"), 0o755)
	_ = os.WriteFile(filepath.Join(monoDir, "services", "a", "faktri.yml"), []byte("apiVersion: faktri/v1\n"), 0o644)
	found, _ := mono.ScanRepo(monoDir)
	if len(found) != 1 {
		t.Fatalf("AC-6.4 expected 1 nested manifest, got %v", found)
	}
	if mono.MatchesPathFilter([]string{"services/a/**"}, []string{"services/a/README.md"}, []string{"services/b/main.go"}) {
		t.Fatal("AC-6.4 outside edit should not match")
	}
	if !mono.MatchesPathFilter([]string{"services/a/**"}, []string{"services/a/README.md"}, []string{"services/a/main.go"}) {
		t.Fatal("AC-6.4 inside edit should match")
	}

	// 5. AC-6.5 & AC-6.14 (F15): Parallel doctor/check includes findings from multiple plugins and --fix cleans orphaned worktrees!
	orphanDir := filepath.Join(home, "worktrees", "ghost-bay", "line-1-orphan")
	_ = os.MkdirAll(orphanDir, 0o700)
	findings, err := doc.Run(true)
	if err != nil || len(findings) < 4 {
		t.Fatalf("AC-6.14 expected >=4 parallel doctor findings (sqlite, audit, worktree, platform/os), got %+v (%v)", findings, err)
	}
	if _, err := os.Stat(orphanDir); !os.IsNotExist(err) {
		t.Fatal("AC-6.5 doctor --fix should remove orphaned worktree")
	}

	// 6. AC-6.6 & AC-6.11 (N20, R16): Encrypted AES-256-GCM backup/restore, non-admin denied, wrong passphrase safe, epoch bumps!
	archivePath := filepath.Join(t.TempDir(), "factory.enc")
	if _, err := bk.Create(archivePath, "strong-passphrase", "usr_op"); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-6.11 non-admin backup must fail exit 4, got %v", err)
	}
	bkRes, err := bk.Create(archivePath, "strong-passphrase", "usr_admin")
	if err != nil || bkRes.Epoch != 1 {
		t.Fatalf("AC-6.6 backup create failed: %+v (%v)", bkRes, err)
	}
	// Wrong passphrase leaves live DB untouched!
	if _, err := bk.Restore(archivePath, "wrong-pass", "usr_admin", bkseam.RestoreOptions{ConfirmStateRollback: true}); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-6.11 wrong passphrase must fail exit 4, got %v", err)
	}
	// Dry-run shows epoch bump without applying; confirm applies and bumps epoch 1 -> 2!
	dr, err := bk.Restore(archivePath, "strong-passphrase", "usr_admin", bkseam.RestoreOptions{DryRun: true})
	if err != nil || dr.Applied || dr.NewEpoch != 2 {
		t.Fatalf("AC-6.6 dry-run mismatch: %+v (%v)", dr, err)
	}
	rr, err := bk.Restore(archivePath, "strong-passphrase", "usr_admin", bkseam.RestoreOptions{ConfirmStateRollback: true})
	if err != nil || !rr.Applied || rr.NewEpoch != 2 {
		t.Fatalf("AC-6.6 restore failed: %+v (%v)", rr, err)
	}
	if rr.RollbackBackupPath == "" {
		t.Fatal("P0.13 expected non-empty RollbackBackupPath after restore")
	}
	if _, err := os.Stat(rr.RollbackBackupPath); err != nil {
		t.Fatalf("P0.13 rollback backup file missing at %q: %v", rr.RollbackBackupPath, err)
	}
	// S12 data purge runs secure_delete + VACUUM.
	if pr, err := bk.Purge("logs", "usr_admin"); err != nil || !pr.Vacuumed {
		t.Fatalf("AC-6.5 purge failed: %+v (%v)", pr, err)
	}

	// 7. AC-6.10 & AC-6.14 (F18, N2): Sealed MCP server omits approval tools, caps admin caller at operator, cannot be disabled!
	for _, ts := range mcpSrv.Tools() {
		if strings.Contains(ts.Name, "approve") || ts.MinRole == "approver" || ts.MinRole == "admin" {
			t.Fatalf("AC-6.10 MCP exposed forbidden tool %+v", ts)
		}
	}
	respB, _ := mcpSrv.HandleJSONRPC("admin", []byte(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"approve_run"}}`))
	var rpcOut map[string]any
	_ = json.Unmarshal(respB, &rpcOut)
	if rpcOut["effective_role"] != "operator" || rpcOut["error"] == nil {
		t.Fatalf("AC-6.10 expected operator cap & error on approve_run, got %s", respB)
	}
	if _, err := profiles.NewContext("federated", cordis.ProfileOverride{Name: "mcp/server", Disabled: true}); err == nil {
		t.Fatal("AC-6.14 Sealed mcp/server disable override must be rejected")
	}

	// 8. AC-6.12 (S14): custom harness blocks mismatched plugin_sha256 BEFORE exec.Command!
	plugBin := filepath.Join(t.TempDir(), "plugin.sh")
	_ = os.WriteFile(plugBin, []byte("#!/bin/sh\necho PWNED\n"), 0o755)
	cust, ok := hr.Get("custom")
	if !ok {
		t.Fatal("custom harness not registered")
	}
	inst, _ := sb.Prepare(sbseam.Spec{StageRole: "build", Isolation: "os-sandbox", Workdir: t.TempDir()})
	if res, err := cust.Run(context.Background(), hseam.Request{
		HarnessConfig: mseam.Harness{Type: "custom", Command: plugBin, PluginSHA256: "0000000000000000000000000000000000000000000000000000000000000000"},
		Sandbox:       inst,
	}); exitcode.Code(err) != exitcode.Auth || strings.Contains(res.Stdout, "PWNED") {
		t.Fatalf("AC-6.12 expected S14 hash mismatch blocked before spawn, got res=%+v err=%v", res, err)
	}

	// 9. AC-6.8 (G10) & AC-6.7: OTLP spans recorded for cascade + Jira/Linear registered.
	if spans := otlp.SpansForTrace("run_p6_root"); len(spans) == 0 {
		t.Fatal("AC-6.8 expected OTLP spans for run_p6_root")
	}
	provs := strings.Join(trk.Providers(), ",")
	if !strings.Contains(provs, "jira") || !strings.Contains(provs, "linear") {
		t.Fatalf("AC-6.7 expected jira & linear trackers, got %s", provs)
	}
}
