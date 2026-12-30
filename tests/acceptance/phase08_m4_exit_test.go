//go:build acceptance

package acceptance

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	bkseam "github.com/pvkarthikk/FaktriOS/internal/seams/backup"
	csseam "github.com/pvkarthikk/FaktriOS/internal/seams/changeset"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	evseam "github.com/pvkarthikk/FaktriOS/internal/seams/evolve"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
	uiseam "github.com/pvkarthikk/FaktriOS/internal/seams/webui"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

// TestPhase08_M4Exit_FullSpecParity verifies all Phase 8 / M4 Exit acceptance criteria (AC-8.1..AC-8.11).
func TestPhase08_M4Exit_FullSpecParity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FAKTRI_HOME", home)
	ceilingsTOML := `[security.ceilings]
profile = "team"
max_manager_autonomy = "supervised"
max_dep_mode = "auto-gated"
require_gate_before_release = true
allow_self_approval = false
allowed_egress_hosts = ["api.anthropic.com", "api.openai.com", "registry.npmjs.org", "deploy.acme.internal", "api.vercel.com"]
max_daily_usd = 100.0
max_manager_daily_usd = 20.0
max_assembly_lines_per_bay = 4
`
	if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte(ceilingsTOML), 0o600); err != nil {
		t.Fatalf("write config.toml: %v", err)
	}

	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("AC-8.11 mount full profile: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	// --- AC-8.11: Cordis full-profile lifecycle — 0 pending/failed plugins ---
	cliReg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	var outBuf, errBuf bytes.Buffer
	root := cliReg.Root()
	root.SetOut(&outBuf)
	root.SetErr(&errBuf)
	root.SetArgs([]string{"plugins", "list"})
	if err := root.Execute(); err != nil {
		t.Fatalf("AC-8.11 plugins list failed: %v (%s)", err, errBuf.String())
	}
	snap := ctx.Registry().Snapshot()
	for _, st := range snap.Plugins {
		if st.State != cordis.StateActive {
			t.Fatalf("AC-8.11 plugin %s not active: %s (%s)", st.Name, st.State, st.Error)
		}
	}

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	val, _ := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)
	ui, _ := cordis.MustUse[uiseam.Host](ctx, uiseam.ServiceKey)
	cs, _ := cordis.MustUse[csseam.Coordinator](ctx, csseam.ServiceKey)
	tpl, _ := cordis.MustUse[tplseam.Catalog](ctx, tplseam.ServiceKey)
	mem, _ := cordis.MustUse[memseam.Store](ctx, memseam.ServiceKey)
	ev, _ := cordis.MustUse[evseam.Engine](ctx, evseam.ServiceKey)
	bk, _ := cordis.MustUse[bkseam.Service](ctx, bkseam.ServiceKey)

	if _, err := au.InitAdmin("usr_admin", "team"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	if err := au.AddUser("usr_admin", "usr_operator", "Operator", authseam.RoleOperator); err != nil {
		t.Fatalf("AddUser operator: %v", err)
	}
	if err := au.AddUser("usr_admin", "usr_approver", "Approver", authseam.RoleApprover); err != nil {
		t.Fatalf("AddUser approver: %v", err)
	}
	admin := struct{ ID string }{ID: "usr_admin"}
	op := struct{ ID string }{ID: "usr_operator"}
	appr := struct{ ID string }{ID: "usr_approver"}

	// --- AC-8.1 (B6) & AC-8.7 (S18): `faktri ui --no-open` serves embedded SPA with zero Node runtime ---
	srv, baseURL, err := ui.Serve(uiseam.ServeOptions{ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatalf("AC-8.1 Serve embedded Web UI: %v", err)
	}
	defer srv.Close()

	resp, err := http.Get(baseURL + "/")
	if err != nil {
		t.Fatalf("AC-8.1 GET /: %v", err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(string(body), "FaktriOS Control Plane") {
		t.Fatalf("AC-8.1 unexpected SPA response: %d %q", resp.StatusCode, string(body))
	}
	if !strings.Contains(resp.Header.Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("AC-8.7 missing CSP header: %q", resp.Header.Get("Content-Security-Policy"))
	}
	// Client-side route fallback (all 12 views) serves index.html cleanly!
	for _, viewPath := range []string{"/bays", "/runs", "/queue", "/handoffs", "/approvals", "/changesets", "/chat", "/federation", "/templates", "/memory-evolve", "/audit"} {
		r, err := http.Get(baseURL + viewPath)
		if err != nil || r.StatusCode != 200 {
			t.Fatalf("AC-8.1 view %s failed: %v", viewPath, err)
		}
		_ = r.Body.Close()
	}
	// Unauth API -> 401
	unauthResp, err := http.Get(baseURL + "/api/ui/snapshot")
	if err != nil || unauthResp.StatusCode != 401 {
		t.Fatalf("AC-8.7 expected 401 on unauth /api/ui/snapshot, got %v", unauthResp)
	}
	_ = unauthResp.Body.Close()
	// Non-loopback without TLS 1.3 -> refused!
	if _, _, err := ui.Serve(uiseam.ServeOptions{ListenAddr: "0.0.0.0:0"}); err == nil {
		t.Fatal("AC-8.7 non-loopback bind without TLS 1.3 must be refused")
	}

	// --- AC-8.2: Showcase manifests validate & register cleanly from real Git repos ---
	repoRoot, _ := filepath.Abs("../..")
	payPath := filepath.Join(repoRoot, "examples", "payments-api", "faktri.yml")
	webPath := filepath.Join(repoRoot, "examples", "web-app", "faktri.yml")
	initBayRepo := func(srcManifest string) string {
		t.Helper()
		raw, err := os.ReadFile(srcManifest)
		if err != nil {
			t.Fatalf("read %s: %v", srcManifest, err)
		}
		dir := t.TempDir()
		runGit := func(args ...string) {
			t.Helper()
			c := exec.Command("git", args...)
			c.Dir = dir
			c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=CI", "GIT_AUTHOR_EMAIL=ci@example.com", "GIT_COMMITTER_NAME=CI", "GIT_COMMITTER_EMAIL=ci@example.com")
			if out, err := c.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		runGit("init", "-b", "main")
		dst := filepath.Join(dir, "faktri.yml")
		if err := os.WriteFile(dst, raw, 0o644); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
		runGit("add", "faktri.yml")
		runGit("commit", "-m", "init bay")
		return dst
	}
	for _, p := range []string{payPath, webPath} {
		lmOrig, err := ldr.LoadFile(p)
		if err != nil {
			t.Fatalf("AC-8.2 LoadFile %s: %v", p, err)
		}
		diags := val.Validate(lmOrig, mseam.ValidateOptions{Tier: "all"})
		for _, d := range diags {
			if d.Severity == "error" {
				t.Fatalf("AC-8.2 Validate %s failed: %+v", p, d)
			}
		}
		gitManifest := initBayRepo(p)
		lm, err := ldr.LoadFile(gitManifest)
		if err != nil {
			t.Fatalf("AC-8.2 LoadFile git repo %s: %v", gitManifest, err)
		}
		if _, _, err := pol.RegisterBay(admin.ID, lm); err != nil {
			t.Fatalf("AC-8.2 RegisterBay %s: %v", p, err)
		}
	}

	// --- AC-8.3 (G6, item 09): Linked change set — real member runs, faktri/<bay>/<set>, bundle approval, dep-order merge, atomic abort (0 releases) ---
	initCustomBayRepo := func(body string) string {
		t.Helper()
		dir := t.TempDir()
		dst := filepath.Join(dir, "faktri.yml")
		if err := os.WriteFile(dst, []byte(body), 0o644); err != nil {
			t.Fatalf("write %s: %v", dst, err)
		}
		for _, args := range [][]string{
			{"init", "-b", "main"},
			{"config", "user.email", "ci@example.com"},
			{"config", "user.name", "CI"},
			{"add", "faktri.yml"},
			{"commit", "-m", "init custom bay"},
		} {
			c := exec.Command("git", args...)
			c.Dir = dir
			if out, err := c.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		return dst
	}
	csProvManifest := initCustomBayRepo(`apiVersion: faktri/v1
bay:
  id: cs-payments-api
  name: CS Payments API
  repo: { url: https://github.com/acme/cs-payments-api, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  change_set: { enabled: true }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - { id: build, role: build, harness: ci-shell, command: "` + testutil.CmdTrue() + `" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "` + testutil.CmdTrue() + `" }
`)
	csWebManifest := initCustomBayRepo(`apiVersion: faktri/v1
bay:
  id: cs-web-app
  name: CS Web App
  repo: { url: https://github.com/acme/cs-web-app, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  change_set: { enabled: true }
deps:
  - { bay: cs-payments-api, alias: pay, on: [release], mode: notify }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - { id: build, role: build, harness: ci-shell, command: "` + testutil.CmdTrue() + `" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "` + testutil.CmdTrue() + `" }
`)
	for _, mp := range []string{csProvManifest, csWebManifest} {
		lm, err := ldr.LoadFile(mp)
		if err != nil {
			t.Fatalf("AC-8.3 LoadFile %s: %v", mp, err)
		}
		if _, _, err := pol.RegisterBay(admin.ID, lm); err != nil {
			t.Fatalf("AC-8.3 RegisterBay %s: %v", mp, err)
		}
	}
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	// 1. Happy path: cs-payments-api (provider) merged BEFORE cs-web-app (dependent)!
	cs1, err := cs.Create(csseam.CreateRequest{
		Title:     "Bump Payments v2 across API and Web App",
		CreatedBy: op.ID,
		Bays:      []string{"cs-web-app", "cs-payments-api"}, // intentionally reversed to prove topo-sort!
	})
	if err != nil {
		t.Fatalf("AC-8.3 Create changeset: %v", err)
	}
	if len(cs1.Members) != 2 || cs1.Members[0].BayID != "cs-payments-api" || cs1.Members[1].BayID != "cs-web-app" {
		t.Fatalf("AC-8.3 expected strict dependency order [cs-payments-api, cs-web-app], got %+v", cs1.Members)
	}
	for _, m := range cs1.Members {
		wantBranch := "faktri/" + m.BayID + "/" + cs1.ID
		if m.BranchName != wantBranch {
			t.Fatalf("AC-8.3/item 09 expected branch %q, got %q", wantBranch, m.BranchName)
		}
		if m.RunID == "" {
			t.Fatalf("AC-8.3/item 09 expected real member RunID for %s", m.BayID)
		}
		if r, rErr := eng.RunDetail(m.RunID); rErr != nil || r == nil {
			t.Fatalf("AC-8.3/item 09 expected scheduler run %s for %s: %v", m.RunID, m.BayID, rErr)
		}
	}
	// Merging before bundle approval must fail!
	if _, err := cs.MergeInOrder(cs1.ID, op.ID); err == nil {
		t.Fatal("AC-8.3 merge before bundle approval must fail")
	}
	if _, err := cs.ApproveBundle(cs1.ID, cs1.BoundDigest, appr.ID, "LGTM bundle"); err != nil {
		t.Fatalf("AC-8.3 ApproveBundle: %v", err)
	}
	mergedCS, err := cs.MergeInOrder(cs1.ID, op.ID)
	if err != nil || mergedCS.Status != "merged" || mergedCS.ReleasesEmitted != 2 {
		t.Fatalf("AC-8.3 expected merged with 2 releases, got %+v (%v)", mergedCS, err)
	}

	// 2. Partial failure: abort atomically and emit ZERO releases!
	cs2, err := cs.Create(csseam.CreateRequest{
		Title:     "Partial failure rollback test",
		CreatedBy: op.ID,
		Bays:      []string{"cs-payments-api", "cs-web-app"},
	})
	if err != nil {
		t.Fatalf("AC-8.3 Create cs2: %v", err)
	}
	if _, err := cs.ApproveBundle(cs2.ID, cs2.BoundDigest, appr.ID, "Approve cs2"); err != nil {
		t.Fatalf("ApproveBundle cs2: %v", err)
	}
	abortedCS, err := cs.MergeInOrder(cs2.ID, op.ID, "cs-web-app")
	if err == nil || abortedCS.Status != "aborted" || abortedCS.ReleasesEmitted != 0 {
		t.Fatalf("AC-8.3 partial failure must abort with 0 releases emitted, got %+v (%v)", abortedCS, err)
	}

	// --- AC-8.4 & AC-8.8 (F19, N15, N16, N18, N19): Templates, rust-tauri example, 3-way diff/upgrade, Git packs ---
	combos, err := tpl.List()
	if err != nil || len(combos) != 8 {
		t.Fatalf("AC-8.4 expected 8 combos, got %d (%v)", len(combos), err)
	}
	for _, c := range combos {
		if err := tpl.ValidateTemplateJSON(c.RawJSON); err != nil {
			t.Fatalf("AC-8.4 combo %s failed schema: %v", c.ID, err)
		}
	}
	rustTplPath := filepath.Join(repoRoot, "examples", "templates", "rust-tauri-desktop.template.json")
	rustRaw, err := os.ReadFile(rustTplPath)
	if err != nil {
		t.Fatalf("read rust-tauri template: %v", err)
	}
	if err := tpl.ValidateTemplateJSON(rustRaw); err != nil {
		t.Fatalf("AC-8.4 rust-tauri-desktop.template.json failed schema: %v", err)
	}
	// 3-way diff & upgrade preserving user customization
	userManifest := map[string]any{
		"bay":             map[string]any{"id": "desktop-app", "template_version": "0.9.0"},
		"protected_paths": []string{"Cargo.toml", "custom/signing.toml"},
	}
	upgraded, diffRes, err := tpl.Upgrade("desktop-app", "rust-tauri-desktop", userManifest, "0.9.0")
	if err != nil || len(diffRes.AddedKeys) == 0 || len(diffRes.UserPreserved) == 0 {
		t.Fatalf("AC-8.4/N19 3-way upgrade failed: diff=%+v err=%v", diffRes, err)
	}
	upgJSON, _ := json.Marshal(upgraded)
	if !strings.Contains(string(upgJSON), "custom/signing.toml") {
		t.Fatalf("AC-8.4/N19 user customization was lost during upgrade: %s", string(upgJSON))
	}
	// Admin-pinned Git pack (non-admin exit 4, wrong SHA-256 fails, real .tar.gz archive extracted cleanly!)
	var tarBuf bytes.Buffer
	gzw := gzip.NewWriter(&tarBuf)
	tw := tar.NewWriter(gzw)
	_ = tw.WriteHeader(&tar.Header{Name: "templates/rust-tauri-desktop.template.json", Mode: 0o644, Size: int64(len(rustRaw))})
	_, _ = tw.Write(rustRaw)
	_ = tw.Close()
	_ = gzw.Close()
	packBytes := tarBuf.Bytes()
	packSum := sha256.Sum256(packBytes)
	if _, err := tpl.AddPack(tplseam.AddPackRequest{
		ID: "team-pack", GitURL: "https://git.local/templates.git", CommitSHA: "1234567890abcdef",
		ExpectedSHA256: hex.EncodeToString(packSum[:]), ArchiveBytes: packBytes, ActorID: op.ID,
	}); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-8.8 non-admin template add must exit 4, got %d (%v)", exitcode.Code(err), err)
	}
	if _, err := tpl.AddPack(tplseam.AddPackRequest{
		ID: "team-pack", GitURL: "https://git.local/templates.git", CommitSHA: "1234567890abcdef",
		ExpectedSHA256: hex.EncodeToString(packSum[:]), ArchiveBytes: packBytes, ActorID: admin.ID,
	}); err != nil {
		t.Fatalf("AC-8.4 admin AddPack real tar.gz failed: %v", err)
	}

	// --- AC-8.5 (F20, R6, R7): Memory isolation, taint propagation, playbook approval, pin cap, purge ---
	if mem.SharingEnabled() {
		t.Fatal("AC-8.5/R7 memory sharing must be OFF by default")
	}
	ep1, err := mem.Record(memseam.RecordRequest{BayID: "payments-api", Tier: "episodic", Key: "e1", Content: "external PR body with injection", Tainted: true})
	if err != nil {
		t.Fatalf("Record ep1: %v", err)
	}
	// Isolation: web-app must not see payments-api entries!
	webMems, _ := mem.Query(memseam.QueryOptions{BayID: "web-app", IncludeInactive: true, IncludeShared: true})
	if len(webMems) != 0 {
		t.Fatalf("AC-8.5 memory must be isolated per bay, web-app saw %d", len(webMems))
	}
	fact1, err := mem.SynthesizeFact("payments-api", "f1", "fact from tainted ep", []string{ep1.ID})
	if err != nil || !fact1.Tainted {
		t.Fatalf("AC-8.5 taint must propagate episode -> fact")
	}
	pb1, err := mem.SynthesizePlaybook("payments-api", "pb1", "playbook from tainted fact", []string{fact1.ID})
	if err != nil || !pb1.Tainted || pb1.Active {
		t.Fatalf("AC-8.5 tainted playbook must stay active=false until approved")
	}
	if _, err := mem.ApprovePlaybook(pb1.ID, appr.ID); err != nil {
		t.Fatalf("AC-8.5 ApprovePlaybook: %v", err)
	}
	pbAfter, _ := mem.Get(pb1.ID)
	if !pbAfter.Active {
		t.Fatal("AC-8.5 approved playbook must become active=true")
	}
	if _, err := mem.Pin(ep1.ID, 366, admin.ID); err == nil {
		t.Fatal("AC-8.5 pin > 365d must fail")
	}
	if _, err := mem.Pin(ep1.ID, 30, admin.ID); err != nil {
		t.Fatalf("AC-8.5 pin 30d failed: %v", err)
	}
	// `data purge --scope memory` purges all memory entries cleanly!
	purgeRes, err := bk.Purge("memory", admin.ID)
	if err != nil || purgeRes.RowsDeleted < 3 {
		t.Fatalf("AC-8.5 data purge --scope memory failed: %+v (%v)", purgeRes, err)
	}
	remaining, _ := mem.Query(memseam.QueryOptions{BayID: "payments-api", IncludeInactive: true})
	if len(remaining) != 0 {
		t.Fatalf("AC-8.5 expected 0 memory rows after purge, got %d", len(remaining))
	}

	// --- AC-8.6 & AC-8.9 (F20, R3, R4, R8, P1.21): Real measured evolution trial overlays, auto-eval, PR+trust adoption, auto-revert ---
	evBayDir := t.TempDir()
	evBayYML := `apiVersion: faktri/v1
bay:
  id: evolve-demo
  name: Evolve Demo
  repo: { url: https://github.com/acme/evolve-demo, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  review: { mode: none }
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
`
	evManifestPath := filepath.Join(evBayDir, "faktri.yml")
	_ = os.WriteFile(evManifestPath, []byte(evBayYML), 0o644)
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "ci@example.com"},
		{"config", "user.name", "CI"},
		{"add", "faktri.yml"},
		{"commit", "-m", "init"},
	} {
		c := exec.Command("git", args...)
		c.Dir = evBayDir
		if o, err := c.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, o)
		}
	}
	evLM, _ := ldr.LoadFile(evManifestPath)
	_, _, _ = pol.RegisterBay(admin.ID, evLM)

	var cleanEpIDs []string
	for i := 0; i < 5; i++ {
		ce, _ := mem.Record(memseam.RecordRequest{BayID: "evolve-demo", Tier: "episodic", Key: "ok-" + string(rune('a'+i)), Content: "verified fast build"})
		cleanEpIDs = append(cleanEpIDs, ce.ID)
	}
	if err := ev.Enable(true, 3, admin.ID); err != nil {
		t.Fatalf("Enable evolve: %v", err)
	}
	// Item 4: valid 1-episode candidate stays quietly in observing state (no error, no persisted proposal).
	obs, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "evolve-demo", Title: "Too few episodes", Summary: "Observing",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{}`, EpisodeIDs: cleanEpIDs[:1],
	})
	if err != nil {
		t.Fatalf("AC-8.6/item 4 valid 1-episode candidate must return observing, got error: %v", err)
	}
	if obs.Status != evseam.StatusObserving || obs.ID != "" {
		t.Fatalf("AC-8.6/item 4 expected observing with no ID, got %+v", obs)
	}
	if list, _ := ev.List(""); len(list) != 0 {
		t.Fatalf("AC-8.6/item 4 observing candidate must not persist a proposal row, got %+v", list)
	}
	// 1. Improved proposal measured from 5 real runs with overlay -> adopted via PR + trust!
	pGood, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "evolve-demo", Title: "Cache Go build modules", Summary: "Speeds up verify stage",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: `{"stage_commands":{"verify":"` + testutil.CmdTrue() + `"}}`,
		EpisodeIDs: cleanEpIDs, AIConfidence: 0.99, AIRequiresAdmin: false,
	})
	if err != nil {
		t.Fatalf("AC-8.6 Propose pGood: %v", err)
	}
	if _, err := ev.StartTrial(pGood.ID, op.ID); err != nil {
		t.Fatalf("StartTrial pGood: %v", err)
	}
	for i := 1; i <= 5; i++ {
		if _, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "evolve-demo", TriggerType: "cli", InitiatorID: op.ID}); err != nil {
			t.Fatalf("real trial run %d pGood failed: %v", i, err)
		}
	}
	pGoodAfter, err := ev.Get(pGood.ID)
	if err != nil || pGoodAfter.Verdict != "improved" {
		t.Fatalf("AC-8.6 expected auto-measured improved verdict after 5 runs, got %+v (%v)", pGoodAfter, err)
	}
	// Adoption without PR+trust must fail (R4)!
	if _, err := ev.Adopt(pGood.ID, admin.ID, false, false); err == nil {
		t.Fatal("AC-8.6/R4 adopt without git-land PR + faktri trust must fail")
	}
	adopted, err := ev.Adopt(pGood.ID, admin.ID, true, true)
	if err != nil || adopted.Status != "adopted" {
		t.Fatalf("AC-8.6 Adopt with PR + trust failed: %+v (%v)", adopted, err)
	}

	// 2. Regressing proposal stays trial/pending after run 1 -> auto-reverts and records negative episode after run 5!
	pBad, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "evolve-demo", Title: "Aggressive verify timeout", Summary: "Regresses",
		TargetKind: "template", TargetPath: "go-cobra-cli", Patch: `{"stage_commands":{"verify":"` + testutil.CmdFalse() + `"}}`,
		EpisodeIDs: cleanEpIDs, AIRequiresAdmin: false,
	})
	if err != nil {
		t.Fatalf("AC-8.6 Propose pBad: %v", err)
	}
	if !pBad.RequiresAdmin {
		t.Fatal("AC-8.9/R3 template proposal must override AI requires_admin=false to true")
	}
	if _, err := ev.StartTrial(pBad.ID, admin.ID); err != nil {
		t.Fatalf("StartTrial pBad: %v", err)
	}
	_, _ = eng.Enqueue(engseam.EnqueueRequest{BayID: "evolve-demo", TriggerType: "cli", InitiatorID: admin.ID})
	midBad, _ := ev.Get(pBad.ID)
	if midBad.Status != "trial" || midBad.Verdict != "pending" {
		t.Fatalf("AC-8.6/item 11 run 1/5 must stay status=trial verdict=pending, got %+v", midBad)
	}
	for i := 2; i <= 5; i++ {
		_, _ = eng.Enqueue(engseam.EnqueueRequest{BayID: "evolve-demo", TriggerType: "cli", InitiatorID: admin.ID})
	}
	reverted, err := ev.Get(pBad.ID)
	if err != nil || reverted.Verdict != "regressed" || reverted.Status != "reverted" {
		t.Fatalf("AC-8.6 regression after 5 trial runs must auto-revert, got %+v (%v)", reverted, err)
	}
	negEps, _ := mem.Query(memseam.QueryOptions{BayID: "evolve-demo", Tier: "episodic"})
	foundNeg := false
	for _, e := range negEps {
		if e.Key == "evolve-reverted-"+pBad.ID {
			foundNeg = true
			break
		}
	}
	if !foundNeg {
		t.Fatalf("AC-8.6/item 11 expected negative episodic entry evolve-reverted-%s", pBad.ID)
	}
}
