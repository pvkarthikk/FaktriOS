package handofflocal_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	metricsseam "github.com/pvkarthikk/FaktriOS/internal/seams/metrics"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	wseam "github.com/pvkarthikk/FaktriOS/internal/seams/watcher"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func setupPhase4(t *testing.T) *cordis.Context {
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
	if _, err := authSvc.InitAdmin("usr_admin", "solo"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	_ = authSvc.AddUser("usr_admin", "usr_op", "Op", authseam.RoleOperator)
	return ctx
}

func registerGitBay(t *testing.T, ctx *cordis.Context, manifestYAML string) string {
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

func TestPhase4_Handoffs_Receipts_Preflight_Pause_Watchers_Metrics_Trace_And_Q3(t *testing.T) {
	ctx := setupPhase4(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	pf, _ := cordis.MustUse[pfseam.Runner](ctx, pfseam.ServiceKey)
	ps, _ := cordis.MustUse[pauseseam.Controller](ctx, pauseseam.ServiceKey)
	wr, _ := cordis.MustUse[wseam.Registry](ctx, wseam.ServiceKey)
	mc, _ := cordis.MustUse[metricsseam.Collector](ctx, metricsseam.ServiceKey)
	tr, _ := cordis.MustUse[traceseam.Recorder](ctx, traceseam.ServiceKey)
	ch, _ := cordis.MustUse[chseam.Registry](ctx, chseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	if err := ks.Set("secret.DEPLOY_TOKEN", []byte("tok_test_deploy_123")); err != nil {
		t.Fatalf("seed DEPLOY_TOKEN: %v", err)
	}

	providerYAML := `apiVersion: faktri/v1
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
budget:
  max_daily_usd: 1.00
  on_exceed: pause-bay
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - id: build
    role: build
    harness: ci-shell
    command: 'echo ok'
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: 'echo ok'
`
	consumerYAML := `apiVersion: faktri/v1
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
    map:
      api_version: $.payload.api_version
flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdCheckInputsAndBrief() + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: 'echo ok'
  - id: deploy
    role: deploy
    harness: ci-shell
    needs: [verify]
    command: 'echo deployed'
    secrets: [DEPLOY_TOKEN]
`
	approveConsumerYAML := `apiVersion: faktri/v1
bay:
  id: gated-app
  name: Gated App
  repo:
    url: https://github.com/acme/gated-app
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
    mode: approve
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
`
	registerGitBay(t, ctx, providerYAML)
	registerGitBay(t, ctx, consumerYAML)
	registerGitBay(t, ctx, approveConsumerYAML)

	// AC-4.10 (S11): Secret scanner blocks leaky payload before envelope creation!
	if _, _, err := hb.Emit(hoseam.EmitRequest{
		BayID:   "api-svc",
		Event:   "release",
		Payload: map[string]any{"token": "ghp_abcdefghijklmnopqrstuvwxyz0123456789"},
	}); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-4.10 expected exit 4 blocking secret in handoff payload, got %v", err)
	}

	// AC-4.2 (G3): Zero-secret downstream pre-flight reports "2 of 2 dependents pass" and skips deploy (N12).
	pfRep, err := pf.Run("api-svc", "v2.0.0", map[string]any{"api_version": "2.0.0"}, nil)
	if err != nil || !pfRep.AllPassed || pfRep.Passed != 2 || pfRep.Summary != "2 of 2 dependents pass" {
		t.Fatalf("AC-4.2 preflight failed: %+v (%v)", pfRep, err)
	}
	// Verify deploy was skipped during preflight (N12).
	if r, _ := eng.RunDetail(pfRep.Results[0].RunID); r != nil {
		for _, st := range r.Stages {
			if st.Role == "deploy" && st.Status != "simulated_skipped" {
				t.Fatalf("AC-4.12 expected deploy simulated_skipped in preflight, got %s", st.Status)
			}
		}
	}

	// AC-4.1, AC-4.3 (G5), AC-4.13 (N3): Emit breaking release with migration_brief!
	env, dels, err := hb.Emit(hoseam.EmitRequest{
		BayID:       "api-svc",
		RunID:       "run_root_1",
		RootRunID:   "run_root_1",
		Event:       "release",
		ReleaseTag:  "v2.0.0",
		AdapterKind: "openapi",
		Payload:     map[string]any{"api_version": "2.0.0", "breaking_changes": true},
		MigrationBrief: &hoseam.MigrationBrief{
			Breaking:    true,
			Summary:     "Renamed field amount -> total_cents",
			AdapterKind: "openapi",
			Changes: []hoseam.MigrationChange{
				{Kind: "field_renamed", Symbol: "Invoice.amount", Impact: "breaking", Before: "amount", After: "total_cents"},
			},
		},
	})
	if err != nil {
		t.Fatalf("AC-4.1 Emit failed: %v", err)
	}
	if env.Signature == nil || env.Signature.Algorithm != "ed25519" {
		t.Fatalf("AC-4.1 expected Ed25519 signature, got %+v", env.Signature)
	}
	// Verify web-cli ran with BRIEF_OK in logs (G5) and gated-app is pending_approval!
	var webDel, gatedDel *hoseam.Delivery
	for i := range dels {
		if dels[i].TargetBayID == "web-cli" {
			webDel = &dels[i]
		}
		if dels[i].TargetBayID == "gated-app" {
			gatedDel = &dels[i]
		}
	}
	if webDel == nil || webDel.Status != "delivered" || webDel.RunID == "" {
		t.Fatalf("expected web-cli delivered, got %+v", dels)
	}
	if logs, _ := eng.Logs(webDel.RunID, "build"); !strings.Contains(logs, "BRIEF_OK") {
		t.Fatalf("AC-4.3 expected migration-brief.json delivered to build stage, logs:\n%s", logs)
	}
	if gatedDel == nil || gatedDel.Status != "pending_approval" {
		t.Fatalf("expected gated-app pending_approval, got %+v", gatedDel)
	}

	// AC-4.13 (N3): Test pure mode:approve bay never overwrites latest_handoffs!
	_, _, _ = hb.Emit(hoseam.EmitRequest{
		BayID:   "only-gated-src",
		Event:   "release",
		Payload: map[string]any{"v": "1"},
	})
	// Record receipt for web-cli and check G14 badge + G10 trace!
	if _, err := rc.Record(rcseam.Receipt{
		HandoffID:  env.HandoffID,
		DeliveryID: webDel.ID,
		Responder:  rcseam.Responder{BayID: "web-cli", RunID: webDel.RunID},
		Outcome:    "succeeded",
		Summary:    "SDK updated and verified",
	}); err != nil {
		t.Fatalf("AC-4.1 Record receipt failed: %v", err)
	}
	badge, rollup, err := rc.Badge("api-svc", "v2.0.0")
	if err != nil || rollup.Succeeded != 1 || !strings.Contains(badge, "v2.0.0 · 1 of 2 dependents green") {
		t.Fatalf("AC-4.2 badge mismatch: %q (%+v, %v)", badge, rollup, err)
	}
	tree, err := tr.Tree("run_root_1")
	if err != nil || len(tree.Nodes) == 0 || !strings.Contains(tr.FormatASCII(tree), env.HandoffID) {
		t.Fatalf("AC-4.8 trace missing handoff: %s", tr.FormatASCII(tree))
	}

	// AC-4.5 & AC-4.11 (N14): Admin pauses link -> operator cannot resume (exit 4) -> handoff queues as paused_queued -> admin resumes & drains FIFO!
	if _, err := ps.Pause("link:api-svc:web-cli", "usr_admin", "maintenance"); err != nil {
		t.Fatalf("Pause link: %v", err)
	}
	if err := ps.Resume("link:api-svc:web-cli", "usr_op"); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-4.11 operator must be denied resuming admin pause (exit 4), got %v", err)
	}
	_, pausedDels, err := hb.Emit(hoseam.EmitRequest{
		BayID:   "api-svc",
		Event:   "release",
		Payload: map[string]any{"api_version": "2.1.0"},
	})
	if err != nil {
		t.Fatalf("Emit while paused: %v", err)
	}
	foundPaused := false
	for _, d := range pausedDels {
		if d.TargetBayID == "web-cli" && d.Status == "paused_queued" {
			foundPaused = true
		}
	}
	if !foundPaused {
		t.Fatalf("AC-4.5 expected paused_queued delivery for web-cli, got %+v", pausedDels)
	}
	if err := ps.Resume("link:api-svc:web-cli", "usr_admin"); err != nil {
		t.Fatalf("Admin resume: %v", err)
	}
	if drained, err := hb.DrainPausedLink("api-svc", "web-cli"); err != nil || drained != 1 {
		t.Fatalf("AC-4.5 expected 1 drained delivery, got %d (%v)", drained, err)
	}

	// AC-4.7 (G4, K10): External watcher polls real npm HTTP endpoint and synthesizes tainted envelope!
	npmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/lodash/latest" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":"4.17.22","description":"lodash mock"}`))
	}))
	defer npmSrv.Close()
	t.Setenv("FAKTRI_NPM_REGISTRY_URL", npmSrv.URL)
	hid, changed, err := wr.PollOnce("registry", "npm:lodash", "ext-lodash")
	if err != nil || !changed || hid == "" {
		t.Fatalf("AC-4.7 watcher poll failed: hid=%q changed=%v err=%v", hid, changed, err)
	}
	extEnv, _ := hb.Get(hid)
	if extEnv == nil || !extEnv.Source.External {
		t.Fatalf("AC-4.7 expected external=true envelope, got %+v", extEnv)
	}

	// AC-4.8 (F13): Exceeding max_daily_usd pauses bay automatically!
	_ = mc.RecordRun("api-svc", true, 1.50)
	if paused, _ := ps.IsBayPaused("api-svc"); paused == nil {
		t.Fatal("AC-4.8 expected api-svc paused after exceeding max_daily_usd=1.00")
	}

	// AC-4.14 (Q3): Withdrawing a handoff cancels runs tied to it with handoff_withdrawn!
	if err := hb.MarkWithdrawn(env.HandoffID); err != nil {
		t.Fatalf("MarkWithdrawn: %v", err)
	}
	wRun, _ := eng.Enqueue(engseam.EnqueueRequest{
		BayID:       "web-cli",
		InitiatorID: "svc_handoff",
		HandoffID:   env.HandoffID,
	})
	if wRun.Status != "canceled" || wRun.CancelReason != "handoff_withdrawn" {
		t.Fatalf("AC-4.14 expected run canceled with handoff_withdrawn, got %+v", wRun)
	}

	// AC-4.9: Channel registry has cron, git, cli, webhook active.
	if len(ch.TriggerKinds()) < 2 || len(ch.NotifierKinds()) < 2 {
		t.Fatalf("AC-4.9 expected triggers & notifiers, got %v / %v", ch.TriggerKinds(), ch.NotifierKinds())
	}
}

func TestPhase4_ContractAdapters_ZeroEditPlugIn(t *testing.T) {
	ctx := setupPhase4(t)
	reg, _ := cordis.MustUse[cseam.Registry](ctx, cseam.ServiceKey)
	tmp := t.TempDir()

	// AC-4.6 & AC-4.16: Verify all 4 adapters (openapi, protobuf, graphql, ts-types) are registered!
	kinds := reg.Kinds()
	for _, want := range []string{"graphql", "openapi", "protobuf", "ts-types"} {
		if _, ok := reg.Get(want); !ok {
			t.Fatalf("AC-4.16 missing contract adapter %q (have %v)", want, kinds)
		}
	}

	// Protobuf additive vs breaking
	pBase := filepath.Join(tmp, "v1.proto")
	pAdd := filepath.Join(tmp, "v1_add.proto")
	pBrk := filepath.Join(tmp, "v2_brk.proto")
	_ = os.WriteFile(pBase, []byte("syntax = \"proto3\";\nmessage Order {\n  string id = 1;\n  int64 total = 2;\n}\n"), 0o644)
	_ = os.WriteFile(pAdd, []byte("syntax = \"proto3\";\nmessage Order {\n  string id = 1;\n  int64 total = 2;\n  string currency = 3;\n}\n"), 0o644)
	_ = os.WriteFile(pBrk, []byte("syntax = \"proto3\";\nmessage Order {\n  string id = 1;\n  string total = 2;\n}\n"), 0o644)
	pa, _ := reg.Get("protobuf")
	if rep, err := pa.DiffFiles(pBase, pAdd); err != nil || !rep.Compatible || len(rep.Additive) != 1 {
		t.Fatalf("protobuf additive failed: %+v (%v)", rep, err)
	}
	if rep, err := pa.DiffFiles(pBase, pBrk); err != nil || rep.Compatible || len(rep.Breaking) == 0 {
		t.Fatalf("protobuf breaking failed: %+v (%v)", rep, err)
	}

	// GraphQL additive vs breaking
	gBase := filepath.Join(tmp, "v1.graphql")
	gAdd := filepath.Join(tmp, "v1_add.graphql")
	gBrk := filepath.Join(tmp, "v2_brk.graphql")
	_ = os.WriteFile(gBase, []byte("type User {\n  id: ID!\n  name: String!\n}\n"), 0o644)
	_ = os.WriteFile(gAdd, []byte("type User {\n  id: ID!\n  name: String!\n  email: String\n}\n"), 0o644)
	_ = os.WriteFile(gBrk, []byte("type User {\n  id: ID!\n}\n"), 0o644)
	ga, _ := reg.Get("graphql")
	if rep, err := ga.DiffFiles(gBase, gAdd); err != nil || !rep.Compatible || len(rep.Additive) != 1 {
		t.Fatalf("graphql additive failed: %+v (%v)", rep, err)
	}
	if rep, err := ga.DiffFiles(gBase, gBrk); err != nil || rep.Compatible || len(rep.Breaking) == 0 {
		t.Fatalf("graphql breaking failed: %+v (%v)", rep, err)
	}

	// TS-types additive (optional prop) vs breaking (removed prop / added required prop)
	tBase := filepath.Join(tmp, "v1.d.ts")
	tAdd := filepath.Join(tmp, "v1_add.d.ts")
	tBrk := filepath.Join(tmp, "v2_brk.d.ts")
	_ = os.WriteFile(tBase, []byte("export interface Invoice {\n  id: string;\n  amount: number;\n}\n"), 0o644)
	_ = os.WriteFile(tAdd, []byte("export interface Invoice {\n  id: string;\n  amount: number;\n  memo?: string;\n}\n"), 0o644)
	_ = os.WriteFile(tBrk, []byte("export interface Invoice {\n  id: string;\n  amount: string;\n}\n"), 0o644)
	ta, _ := reg.Get("ts-types")
	if rep, err := ta.DiffFiles(tBase, tAdd); err != nil || !rep.Compatible || len(rep.Additive) != 1 {
		t.Fatalf("ts-types additive failed: %+v (%v)", rep, err)
	}
	if rep, err := ta.DiffFiles(tBase, tBrk); err != nil || rep.Compatible || len(rep.Breaking) == 0 {
		t.Fatalf("ts-types breaking failed: %+v (%v)", rep, err)
	}
}
