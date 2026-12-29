package authrbac_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func mountLocalDaemon(t *testing.T) (*cordis.Context, string) {
	t.Helper()
	home := t.TempDir()
	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		t.Fatalf("cli registry: %v", err)
	}
	reg.Flags().Home = home
	return ctx, home
}

func TestPhase2_RBAC_Recovery_ServiceIDs_And_Scopes(t *testing.T) {
	ctx, _ := mountLocalDaemon(t)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	// AC-2.1: Init admin in team profile; re-running fails.
	initRes, err := authSvc.InitAdmin("usr_admin", "team")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	if initRes.RecoveryKey == "" || initRes.Profile != "team" {
		t.Fatalf("unexpected init result: %+v", initRes)
	}
	if _, err := authSvc.InitAdmin("usr_admin2", "solo"); err == nil {
		t.Fatal("expected second InitAdmin to fail")
	}

	// Self-approval disabled in team profile (R1).
	if allow, _, _ := authSvc.CanApprove("usr_admin", "usr_admin"); allow {
		t.Fatal("team profile must reject self-approval")
	}
	if allow, _, _ := authSvc.CanApprove("usr_admin", "usr_dev"); !allow {
		t.Fatal("different approver should be allowed")
	}

	// N7: Scoped bay role.
	if err := authSvc.AddUser("usr_admin", "usr_dev", "Dev", authseam.RoleViewer); err != nil {
		t.Fatalf("AddUser: %v", err)
	}
	if err := authSvc.GrantRole("usr_admin", "usr_dev", authseam.RoleApprover, "bay", "api-service"); err != nil {
		t.Fatalf("GrantRole: %v", err)
	}
	if ok, _ := authSvc.CheckRole("usr_dev", authseam.RoleApprover, "bay", "api-service"); !ok {
		t.Fatal("expected approver on api-service")
	}
	if ok, _ := authSvc.CheckRole("usr_dev", authseam.RoleApprover, "bay", "web-app"); ok {
		t.Fatal("usr_dev must NOT have approver on web-app")
	}

	// N6: Service identities rejected from approver/admin.
	for _, svcID := range []string{"svc_cron", "svc_git", "svc_handoff", "svc_manager:api-service"} {
		if !authSvc.IsServiceID(svcID) {
			t.Fatalf("expected %s to be recognized as service ID", svcID)
		}
		if err := authSvc.EnsureServicePrincipal(svcID); err != nil {
			t.Fatalf("EnsureServicePrincipal(%s): %v", svcID, err)
		}
		if err := authSvc.GrantRole("usr_admin", svcID, authseam.RoleApprover, "factory", "*"); err == nil {
			t.Fatalf("service ID %s must be rejected from approver", svcID)
		}
		if err := authSvc.GrantRole("usr_admin", svcID, authseam.RoleAdmin, "factory", "*"); err == nil {
			t.Fatalf("service ID %s must be rejected from admin", svcID)
		}
	}

	// R13: External ID mapping.
	if err := authSvc.LinkExternalID("usr_admin", "usr_dev", "git", "dev@example.com"); err != nil {
		t.Fatalf("LinkExternalID: %v", err)
	}
	if pid, err := authSvc.ResolveExternalID("git", "dev@example.com"); err != nil || pid != "usr_dev" {
		t.Fatalf("ResolveExternalID got (%q, %v), want usr_dev", pid, err)
	}

	// R14: Break-glass recovery fails while running, succeeds stopped, rotates key.
	if _, err := authSvc.RecoverAdmin("usr_admin", initRes.RecoveryKey, true); err == nil {
		t.Fatal("RecoverAdmin must fail while daemon is running")
	}
	if _, err := authSvc.RecoverAdmin("usr_admin", "wrong-key", false); err == nil {
		t.Fatal("RecoverAdmin must fail with wrong key")
	}
	rec, err := authSvc.RecoverAdmin("usr_admin", initRes.RecoveryKey, false)
	if err != nil {
		t.Fatalf("RecoverAdmin stopped: %v", err)
	}
	if rec.NewRecoveryKey == "" || rec.NewRecoveryKey == initRes.RecoveryKey {
		t.Fatalf("expected rotated recovery key, got %+v", rec)
	}
	// Old key must no longer work.
	if _, err := authSvc.RecoverAdmin("usr_admin", initRes.RecoveryKey, false); err == nil {
		t.Fatal("old recovery key should be invalidated after rotation")
	}

	// Audit log contains admin_break_glass_recovery and verifies cleanly.
	events, err := aud.List(auditseam.Filter{Action: "admin_break_glass_recovery"})
	if err != nil || len(events) == 0 {
		t.Fatalf("expected admin_break_glass_recovery audit event, got %d (%v)", len(events), err)
	}
	vr, err := aud.Verify()
	if err != nil || !vr.Valid {
		t.Fatalf("audit verify failed: %+v (%v)", vr, err)
	}
}

func TestPhase2_Redact_AuditTamper_And_PolicyCeilings(t *testing.T) {
	ctx, _ := mountLocalDaemon(t)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	red, _ := cordis.MustUse[redactseam.Scrubber](ctx, redactseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)

	_, err := authSvc.InitAdmin("usr_admin", "solo")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}

	// S11: Redactor scrubs registered secret, PAT, API key, and PEM block from audit payloads.
	red.RegisterSecret("super-custom-token-9999")
	ev, err := aud.Append("usr_admin", "admin", "secret_test", "bay1", map[string]any{
		"custom": "super-custom-token-9999",
		"pat":    "ghp_abcdefghijklmnopqrstuvwxyz0123456789",
		"api":    "sk-ant-1234567890abcdefghijklmnop",
		"pem":    "-----BEGIN PRIVATE KEY-----\nMIIEvQIBADANBgkqhkiG9w0\n-----END PRIVATE KEY-----",
	})
	if err != nil {
		t.Fatalf("audit Append: %v", err)
	}
	for _, leaked := range []string{"super-custom-token-9999", "ghp_abcdef", "sk-ant-1234", "MIIEvQIBADAN"} {
		if strings.Contains(ev.PayloadJSON, leaked) {
			t.Fatalf("secret %q leaked into audit payload: %s", leaked, ev.PayloadJSON)
		}
	}

	// N8/N9: Safe Defaults bay activates immediately; escalated bay goes to pending_admin_approval.
	tmp := t.TempDir()
	safePath := filepath.Join(tmp, "safe.yml")
	safeYAML := `apiVersion: faktri/v1
bay:
  id: safe-bay
  name: Safe Bay
  repo:
    url: https://github.com/acme/safe-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
  sh:
    type: shell
    command: /bin/sh
flow:
  - id: build
    role: build
    harness: sh
    command: echo ok
`
	_ = os.WriteFile(safePath, []byte(safeYAML), 0o644)
	safeLM, err := ldr.LoadFile(safePath)
	if err != nil {
		t.Fatalf("load safe: %v", err)
	}
	rec, pend, err := pol.RegisterBay("usr_admin", safeLM)
	if err != nil {
		t.Fatalf("RegisterBay safe: %v", err)
	}
	if rec.Status != "active" || pend != nil {
		t.Fatalf("expected safe bay active, got status=%s pend=%+v", rec.Status, pend)
	}

	// Escalated bay (max_lines > 1, allowed_hosts, secrets, redact_secrets=false, trigger).
	escPath := filepath.Join(tmp, "esc.yml")
	escYAML := `apiVersion: faktri/v1
bay:
  id: esc-bay
  name: Escalated Bay
  repo:
    url: https://github.com/acme/esc-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: allowlist
      allowed_hosts:
        - api.anthropic.com
  assembly_lines:
    max_lines: 3
harnesses:
  sh:
    type: shell
    command: /bin/sh
triggers:
  - id: nightly
    type: cron
    schedule: "0 0 * * *"
    enabled: true
policy:
  redact_secrets: false
flow:
  - id: release
    role: release
    harness: sh
    command: echo ok
    secrets:
      - DEPLOY_KEY
`
	_ = os.WriteFile(escPath, []byte(escYAML), 0o644)
	escLM, err := ldr.LoadFile(escPath)
	if err != nil {
		t.Fatalf("load esc: %v", err)
	}
	rec2, pend2, err := pol.RegisterBay("usr_admin", escLM)
	if err != nil {
		t.Fatalf("RegisterBay esc: %v", err)
	}
	if rec2.Status != "pending_admin_approval" || pend2 == nil || len(pend2.Escalations) < 4 {
		t.Fatalf("expected pending_admin_approval with >=4 escalations, got status=%s pend=%+v", rec2.Status, pend2)
	}
	approved, err := pol.DecidePending("usr_admin", "esc-bay", true, "reviewed")
	if err != nil || approved.Status != "active" {
		t.Fatalf("DecidePending: %+v (%v)", approved, err)
	}

	// N8 tombstone: removing and re-registering still requires admin approval.
	if err := pol.RemoveBay("usr_admin", "esc-bay"); err != nil {
		t.Fatalf("RemoveBay: %v", err)
	}
	rec3, pend3, err := pol.RegisterBay("usr_admin", escLM)
	if err != nil || rec3.Status != "pending_admin_approval" || pend3 == nil {
		t.Fatalf("re-registered bay must require admin approval again: status=%s pend=%+v err=%v", rec3.Status, pend3, err)
	}

	// S11 disallowed model provider ceiling check.
	badProvPath := filepath.Join(tmp, "badprov.yml")
	badProvYAML := `apiVersion: faktri/v1
bay:
  id: bad-prov
  name: Bad Provider
  repo:
    url: https://github.com/acme/bad-prov
    trusted_branch: main
harnesses:
  ai:
    type: claude-code
    provider: rogue-cloud-llm
flow:
  - id: build
    role: build
    harness: ai
`
	_ = os.WriteFile(badProvPath, []byte(badProvYAML), 0o644)
	badLM, _ := ldr.LoadFile(badProvPath)
	eval := pol.EvaluateRegistration(badLM)
	if len(eval.CeilingViolations) == 0 {
		t.Fatal("expected S11 ceiling violation for disallowed provider rogue-cloud-llm")
	}

	// S17: Audit tampering detection. Drop append-only trigger in raw SQLite to simulate attacker.
	db, err := st.DB()
	if err != nil {
		t.Fatalf("DB: %v", err)
	}
	if _, err := db.Exec(`DROP TRIGGER IF EXISTS audit_events_no_update`); err != nil {
		t.Fatalf("drop trigger: %v", err)
	}
	if _, err := db.Exec(`UPDATE audit_events SET target = 'tampered' WHERE seq = 1`); err != nil {
		t.Fatalf("tamper row: %v", err)
	}
	vr, err := aud.Verify()
	if err != nil {
		t.Fatalf("Verify error: %v", err)
	}
	if vr.Valid || vr.BrokenSeq != 1 {
		t.Fatalf("expected invalid audit at seq 1, got %+v", vr)
	}
}

func TestPhase2_TrustPin_HTTPAuth_And_CordisIsolateSealed(t *testing.T) {
	ctx, _ := mountLocalDaemon(t)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	trustSvc, _ := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	srv, _ := cordis.MustUse[ipcseam.Server](ctx, ipcseam.ServiceKey)

	_, err := authSvc.InitAdmin("usr_admin", "solo")
	if err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	_ = authSvc.AddUser("usr_admin", "usr_viewer", "Viewer", authseam.RoleViewer)

	// S13: Create real temp git repo on branch main, register, pin, edit, check drifted + diff.
	repo := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com", "GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v failed: %v\n%s", args, err, out)
		}
	}
	runGit("init", "-b", "main")
	m1 := `apiVersion: faktri/v1
bay:
  id: git-bay
  name: Git Bay
  repo:
    url: https://github.com/acme/git-bay
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
  sh:
    type: shell
    command: /bin/sh
flow:
  - id: build
    role: build
    harness: sh
    command: echo v1
`
	mPath := filepath.Join(repo, "faktri.yml")
	_ = os.WriteFile(mPath, []byte(m1), 0o644)
	runGit("add", "faktri.yml")
	runGit("commit", "-m", "v1")

	lm, err := ldr.LoadFile(mPath)
	if err != nil {
		t.Fatalf("load git bay: %v", err)
	}
	if _, _, err := pol.RegisterBay("usr_admin", lm); err != nil {
		t.Fatalf("register git bay: %v", err)
	}
	st1, err := trustSvc.Pin("usr_admin", "git-bay")
	if err != nil || st1.State != "trusted" {
		t.Fatalf("Pin failed: %+v (%v)", st1, err)
	}

	// Commit edit on trusted_branch -> status becomes drifted.
	m2 := strings.ReplaceAll(m1, "echo v1", "echo v2")
	_ = os.WriteFile(mPath, []byte(m2), 0o644)
	runGit("add", "faktri.yml")
	runGit("commit", "-m", "v2")

	dr, err := trustSvc.Diff("git-bay")
	if err != nil {
		t.Fatalf("Diff: %v", err)
	}
	if dr.Status.State != "drifted" || !dr.Changed || !strings.Contains(dr.Diff, "echo v2") {
		t.Fatalf("expected drifted diff with echo v2, got %+v", dr)
	}

	// AC-2.8 & AC-2.17: Start IPC HTTP server in background goroutine.
	serveErr := make(chan error, 1)
	go func() {
		serveErr <- srv.Serve()
	}()
	t.Cleanup(func() {
		_ = srv.Shutdown()
		<-serveErr
	})
	client := srv.NewHTTPClient()
	var resp *http.Response
	for i := 0; i < 40; i++ {
		resp, err = client.Get(srv.BaseURL() + "/api/v1/auth/me")
		if err == nil {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("GET unauth: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 unauthenticated, got %d", resp.StatusCode)
	}

	// Login as viewer via HTTP.
	body, _ := json.Marshal(map[string]string{"user_id": "usr_viewer"})
	lresp, err := client.Post(srv.BaseURL()+"/api/v1/auth/login", "application/json", bytes.NewReader(body))
	if err != nil || lresp.StatusCode != http.StatusOK {
		t.Fatalf("login viewer: status=%v err=%v", lresp, err)
	}
	var loginOut struct {
		Token string `json:"token"`
	}
	_ = json.NewDecoder(lresp.Body).Decode(&loginOut)
	_ = lresp.Body.Close()

	req, _ := http.NewRequest(http.MethodPost, srv.BaseURL()+"/api/v1/bays", strings.NewReader(`{"manifest_path":"x"}`))
	req.Header.Set("Authorization", "Bearer "+loginOut.Token)
	fresp, err := client.Do(req)
	if err != nil {
		t.Fatalf("POST bays as viewer: %v", err)
	}
	_ = fresp.Body.Close()
	if fresp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for viewer on POST /api/v1/bays, got %d", fresp.StatusCode)
	}

	// Dynamic route registration + disposal.
	disposeRoute := srv.RegisterRoute("GET /api/v1/test-ephemeral", ipcseam.RoutePolicy{Public: true}, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	r1, _ := client.Get(srv.BaseURL() + "/api/v1/test-ephemeral")
	if r1.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on ephemeral route, got %d", r1.StatusCode)
	}
	_ = r1.Body.Close()
	disposeRoute()
	r2, _ := client.Get(srv.BaseURL() + "/api/v1/test-ephemeral")
	if r2.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 after route disposal, got %d", r2.StatusCode)
	}
	_ = r2.Body.Close()

	// AC-2.17: Sealed plugin disable via override is rejected.
	for _, sealedName := range []string{"auth/rbac", "redact/default", "policy/ceilings"} {
		if _, err := profiles.NewContext("local-daemon", cordis.ProfileOverride{Name: sealedName, Disabled: true}); err == nil {
			t.Fatalf("expected Sealed plugin %q disable override to be rejected", sealedName)
		}
	}

	// AC-2.17: Isolate realm swap of keystore.store works with zero changes to audit/chain or auth/rbac.
	iso := ctx.Isolate(ksseam.ServiceKey)
	memKS := &memKeystore{m: map[string][]byte{}}
	iso.Provide(ksseam.ServiceKey, memKS)
	gotKS, err := cordis.MustUse[ksseam.Store](iso, ksseam.ServiceKey)
	if err != nil {
		t.Fatalf("isolated keystore: %v", err)
	}
	_ = gotKS.Set("k1", []byte("v1"))
	if v, _ := gotKS.Get("k1"); string(v) != "v1" {
		t.Fatalf("isolated keystore mismatch: %q", v)
	}
	// Parent keystore remains unaffected.
	parentKS, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	if _, err := parentKS.Get("k1"); err == nil {
		t.Fatal("isolated keystore write leaked into parent context")
	}
}

type memKeystore struct{ m map[string][]byte }

func (k *memKeystore) Get(key string) ([]byte, error) {
	v, ok := k.m[key]
	if !ok {
		return nil, os.ErrNotExist
	}
	return v, nil
}
func (k *memKeystore) Set(key string, val []byte) error { k.m[key] = append([]byte(nil), val...); return nil }
func (k *memKeystore) Delete(key string) error          { delete(k.m, key); return nil }
func (k *memKeystore) Has(key string) bool              { _, ok := k.m[key]; return ok }
