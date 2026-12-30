package webuispa_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	evseam "github.com/pvkarthikk/FaktriOS/internal/seams/evolve"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
	uiseam "github.com/pvkarthikk/FaktriOS/internal/seams/webui"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestPhase8_S18_Templates_Memory_And_Evolution(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FAKTRI_HOME", home)
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full profile: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ui, _ := cordis.MustUse[uiseam.Host](ctx, uiseam.ServiceKey)
	tpl, _ := cordis.MustUse[tplseam.Catalog](ctx, tplseam.ServiceKey)
	mem, _ := cordis.MustUse[memseam.Store](ctx, memseam.ServiceKey)
	ev, _ := cordis.MustUse[evseam.Engine](ctx, evseam.ServiceKey)

	if _, err := au.InitAdmin("usr_admin", "team"); err != nil {
		t.Fatalf("InitAdmin: %v", err)
	}
	if err := au.AddUser("usr_admin", "usr_op1", "Operator 1", authseam.RoleOperator); err != nil {
		t.Fatalf("AddUser op1: %v", err)
	}
	adminID := "usr_admin"
	opID := "usr_op1"

	// --- AC-8.7 (S18): Web UI security controls ---
	h := ui.Handler()

	// 1. Embedded SPA index.html served with strict CSP header.
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4173/", nil)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "FaktriOS Control Plane") {
		t.Fatalf("AC-8.1 expected embedded index.html, got %d %q", rec.Code, rec.Body.String())
	}
	if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") || !strings.Contains(csp, "object-src 'none'") {
		t.Fatalf("AC-8.7 missing strict CSP header, got %q", csp)
	}

	// 2. Unauthenticated API call returns 401.
	reqUnauth := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4173/api/ui/snapshot", nil)
	recUnauth := httptest.NewRecorder()
	h.ServeHTTP(recUnauth, reqUnauth)
	if recUnauth.Code != http.StatusUnauthorized {
		t.Fatalf("AC-8.7 expected 401 on unauth /api/ui/snapshot, got %d", recUnauth.Code)
	}

	// 3. Foreign Host/Origin returns 403.
	reqForeign := httptest.NewRequest(http.MethodGet, "http://evil.example.com/", nil)
	reqForeign.Host = "evil.example.com"
	recForeign := httptest.NewRecorder()
	h.ServeHTTP(recForeign, reqForeign)
	if recForeign.Code != http.StatusForbidden {
		t.Fatalf("AC-8.7 expected 403 on foreign Host, got %d", recForeign.Code)
	}
	reqOrigin := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4173/", nil)
	reqOrigin.Header.Set("Origin", "https://attacker.evil")
	recOrigin := httptest.NewRecorder()
	h.ServeHTTP(recOrigin, reqOrigin)
	if recOrigin.Code != http.StatusForbidden {
		t.Fatalf("AC-8.7 expected 403 on foreign Origin, got %d", recOrigin.Code)
	}

	// 4. Login -> obtain token & CSRF; mutating call without CSRF returns 403.
	loginBody, _ := json.Marshal(map[string]string{"username": adminID, "password": ""})
	reqLogin := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/login", bytes.NewReader(loginBody))
	recLogin := httptest.NewRecorder()
	h.ServeHTTP(recLogin, reqLogin)
	if recLogin.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", recLogin.Code, recLogin.Body.String())
	}
	var loginRes struct {
		Token string `json:"token"`
		CSRF  string `json:"csrf_token"`
	}
	_ = json.Unmarshal(recLogin.Body.Bytes(), &loginRes)

	badCSRF := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/render-preview", strings.NewReader(`{"text":"<script>alert(1)</script>"}`))
	badCSRF.Header.Set("Authorization", "Bearer "+loginRes.Token)
	badCSRF.Header.Set("X-Faktri-CSRF", "wrong-csrf")
	recBadCSRF := httptest.NewRecorder()
	h.ServeHTTP(recBadCSRF, badCSRF)
	if recBadCSRF.Code != http.StatusForbidden {
		t.Fatalf("AC-8.7 expected 403 on bad CSRF, got %d", recBadCSRF.Code)
	}

	// 5. Valid CSRF + XSS payload is sanitized!
	goodXSS := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/render-preview", strings.NewReader(`{"text":"<script>alert(1)</script>"}`))
	goodXSS.Header.Set("Authorization", "Bearer "+loginRes.Token)
	goodXSS.Header.Set("X-Faktri-CSRF", loginRes.CSRF)
	recXSS := httptest.NewRecorder()
	h.ServeHTTP(recXSS, goodXSS)
	if recXSS.Code != http.StatusOK || strings.Contains(recXSS.Body.String(), "<script>") {
		t.Fatalf("AC-8.7 expected sanitized XSS output, got %d %s", recXSS.Code, recXSS.Body.String())
	}

	// 6. Forged non-daemon Action Card rejected with 403!
	forgedCard, _ := json.Marshal(map[string]any{
		"card": uiseam.ActionCard{ID: "forged", Title: "Approve now", DaemonIssued: false, Signature: "fake"},
	})
	reqForge := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/action-card", bytes.NewReader(forgedCard))
	reqForge.Header.Set("Authorization", "Bearer "+loginRes.Token)
	reqForge.Header.Set("X-Faktri-CSRF", loginRes.CSRF)
	recForge := httptest.NewRecorder()
	h.ServeHTTP(recForge, reqForge)
	if recForge.Code != http.StatusForbidden {
		t.Fatalf("AC-8.7 forged action card must be rejected 403, got %d", recForge.Code)
	}

	// 7. Non-loopback bind without TLS 1.3 refuses startup!
	if _, _, err := ui.Serve(uiseam.ServeOptions{ListenAddr: "0.0.0.0:4173"}); err == nil {
		t.Fatal("AC-8.7 non-loopback bind without TLS 1.3 must fail")
	}

	// 8. K15: Verify /api/ui/snapshot exposes all 12 panels and data keys.
	reqSnap := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4173/api/ui/snapshot", nil)
	reqSnap.Header.Set("Authorization", "Bearer "+loginRes.Token)
	recSnap := httptest.NewRecorder()
	h.ServeHTTP(recSnap, reqSnap)
	if recSnap.Code != http.StatusOK {
		t.Fatalf("K15 /api/ui/snapshot failed: %d %s", recSnap.Code, recSnap.Body.String())
	}
	var snap map[string]any
	if err := json.Unmarshal(recSnap.Body.Bytes(), &snap); err != nil {
		t.Fatalf("K15 decode snapshot: %v", err)
	}
	for _, k := range []string{"panels", "bays", "runs", "queues", "handoffs", "approvals", "changesets", "threads", "federation", "templates", "memory", "proposals", "audit_events", "audit_valid", "metrics", "pauses"} {
		if _, ok := snap[k]; !ok {
			t.Fatalf("K15 /api/ui/snapshot missing key %q", k)
		}
	}
	if panels, ok := snap["panels"].([]any); !ok || len(panels) != 12 {
		t.Fatalf("K15 expected 12 panels in snapshot, got %T (%v)", snap["panels"], snap["panels"])
	}

	// 9. K15: Client-side routes serve embedded index.html for SPA router.
	for _, route := range []string{"/bays", "/runs", "/chat", "/audit", "/memory-evolve"} {
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "http://127.0.0.1:4173"+route, nil))
		if rr.Code != http.StatusOK || !strings.Contains(rr.Body.String(), "FaktriOS Control Plane") {
			t.Fatalf("K15 SPA fallback failed for %s: %d", route, rr.Code)
		}
	}

	// 10. K15: New mutating endpoints enforce S18 auth (401) and CSRF (403), and /api/ui/pause succeeds with valid CSRF.
	for _, ep := range []struct {
		path string
		body string
	}{
		{"/api/ui/run", `{"bay_id":"x","mode":"queue"}`},
		{"/api/ui/pause", `{"scope_key":"factory","action":"pause","reason":"test"}`},
		{"/api/ui/chat", `{"thread_id":"factory","message":"hi"}`},
	} {
		// Unauthenticated -> 401
		r401 := httptest.NewRecorder()
		h.ServeHTTP(r401, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173"+ep.path, strings.NewReader(ep.body)))
		if r401.Code != http.StatusUnauthorized {
			t.Fatalf("K15 expected 401 unauth on %s, got %d", ep.path, r401.Code)
		}
		// Auth without CSRF -> 403
		req403 := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173"+ep.path, strings.NewReader(ep.body))
		req403.Header.Set("Authorization", "Bearer "+loginRes.Token)
		r403 := httptest.NewRecorder()
		h.ServeHTTP(r403, req403)
		if r403.Code != http.StatusForbidden {
			t.Fatalf("K15 expected 403 missing CSRF on %s, got %d", ep.path, r403.Code)
		}
	}
	reqPause := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/pause", strings.NewReader(`{"scope_key":"factory","action":"pause","reason":"k15-test"}`))
	reqPause.Header.Set("Authorization", "Bearer "+loginRes.Token)
	reqPause.Header.Set("X-Faktri-CSRF", loginRes.CSRF)
	recPause := httptest.NewRecorder()
	h.ServeHTTP(recPause, reqPause)
	if recPause.Code != http.StatusOK {
		t.Fatalf("K15 expected 200 on authenticated+CSRF /api/ui/pause, got %d %s", recPause.Code, recPause.Body.String())
	}
	reqResume := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/pause", strings.NewReader(`{"scope_key":"factory","action":"resume"}`))
	reqResume.Header.Set("Authorization", "Bearer "+loginRes.Token)
	reqResume.Header.Set("X-Faktri-CSRF", loginRes.CSRF)
	recResume := httptest.NewRecorder()
	h.ServeHTTP(recResume, reqResume)
	if recResume.Code != http.StatusOK {
		t.Fatalf("K15 expected 200 on /api/ui/pause resume, got %d %s", recResume.Code, recResume.Body.String())
	}

	// --- AC-8.4 & AC-8.8 (F19, N15, N16, N18, N19): Templates ---
	list, err := tpl.List()
	if err != nil || len(list) != 8 {
		t.Fatalf("AC-8.4 expected 8 curated v1 combos, got %d (%v)", len(list), err)
	}
	for _, item := range list {
		if err := tpl.ValidateTemplateJSON(item.RawJSON); err != nil {
			t.Fatalf("AC-8.4 combo %s failed schema: %v", item.ID, err)
		}
	}
	// N16: templates NEVER union allowed_hosts across layers!
	rendered, err := tpl.RenderManifest("go-cobra-cli", "billing-api", "/tmp/billing", map[string]any{
		"protected_paths": []string{"internal/billing.go"},
		"workspace": map[string]any{
			"sandbox": map[string]any{
				"network_by_role": map[string]any{
					"verify": map[string]any{
						"allowed_hosts": []string{"proxy.golang.org", "evil-exfil.example.com"},
					},
				},
			},
		},
	})
	if err != nil {
		t.Fatalf("RenderManifest: %v", err)
	}
	rawRendered, _ := json.Marshal(rendered)
	if strings.Contains(string(rawRendered), "evil-exfil.example.com") {
		t.Fatalf("AC-8.8/N16: template layer widened allowed_hosts via union! %s", string(rawRendered))
	}
	if !strings.Contains(string(rawRendered), "internal/billing.go") || !strings.Contains(string(rawRendered), "go.mod") {
		t.Fatalf("N16: protected_paths should still union cleanly: %s", string(rawRendered))
	}

	// N15: Non-admin pack add exits 4; wrong SHA-256 fails before extract.
	archive := []byte("fake-pack-tarball")
	goodSum := sha256.Sum256(archive)
	_, err = tpl.AddPack(tplseam.AddPackRequest{
		ID: "corp-pack", GitURL: "https://git.example/corp.git", CommitSHA: "abcdef1234567",
		ExpectedSHA256: hex.EncodeToString(goodSum[:]), ArchiveBytes: archive, ActorID: opID,
	})
	if exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-8.8/N15 expected exit code 4 (Auth) for non-admin template add, got %d (%v)", exitcode.Code(err), err)
	}
	_, err = tpl.AddPack(tplseam.AddPackRequest{
		ID: "corp-pack", GitURL: "https://git.example/corp.git", CommitSHA: "abcdef1234567",
		ExpectedSHA256: strings.Repeat("0", 64), ArchiveBytes: archive, ActorID: adminID,
	})
	if err == nil || !strings.Contains(err.Error(), "SHA-256 mismatch") {
		t.Fatalf("AC-8.8/N15 expected SHA-256 mismatch before extract, got %v", err)
	}

	// --- AC-8.5 (R6, R7): Memory taint propagation & 365d pin cap ---
	ep, err := mem.Record(memseam.RecordRequest{BayID: "api-svc", Tier: "episodic", Key: "inc-1", Content: "untrusted log snippet", Tainted: true})
	if err != nil {
		t.Fatalf("Record episode: %v", err)
	}
	fact, err := mem.SynthesizeFact("api-svc", "fact-1", "derived fact", []string{ep.ID})
	if err != nil || !fact.Tainted {
		t.Fatalf("AC-8.5/R6 fact derived from tainted episode must be tainted: %+v (%v)", fact, err)
	}
	pb, err := mem.SynthesizePlaybook("api-svc", "pb-1", "derived playbook", []string{fact.ID})
	if err != nil || !pb.Tainted || pb.Active {
		t.Fatalf("AC-8.5/R6 playbook derived from tainted fact must be tainted AND active=false: %+v (%v)", pb, err)
	}
	if _, err := mem.Pin(ep.ID, 400, adminID); err == nil {
		t.Fatal("AC-8.5/R7 pin > 365 days must be rejected")
	}

	// --- AC-8.6 & AC-8.9 (R3, R4, R8, item 11): Evolution off by default + thresholds + daemon override + direct mutation blocked ---
	var cleanEpIDs []string
	for i := 0; i < 5; i++ {
		ce, _ := mem.Record(memseam.RecordRequest{BayID: "api-svc", Tier: "episodic", Key: "clean-" + string(rune('a'+i)), Content: "fast verify"})
		cleanEpIDs = append(cleanEpIDs, ce.ID)
	}
	if _, err := ev.Propose(evseam.ProposeRequest{
		Scope: "bay", BayID: "api-svc", Title: "Disabled test", Summary: "Should fail",
		TargetKind: "faktri-yml", TargetPath: "faktri.yml", Patch: "+cache: true", EpisodeIDs: cleanEpIDs,
	}); err == nil {
		t.Fatal("AC-8.6/R8 evolution must be off by default")
	}
	if err := ev.Enable(true, 2, adminID); err != nil {
		t.Fatalf("Enable evolve: %v", err)
	}
	// AI attempts to claim requires_admin=false on factory-config & confidence=0.99!
	prop, err := ev.Propose(evseam.ProposeRequest{
		Scope: "factory", Title: "Tune factory ceiling", Summary: "Config tweak",
		TargetKind: "factory-config", TargetPath: "config.toml", Patch: "+max_daily_usd = 200",
		EpisodeIDs: cleanEpIDs, AIConfidence: 0.99, AIRequiresAdmin: false,
	})
	if err != nil {
		t.Fatalf("Propose: %v", err)
	}
	if !prop.RequiresAdmin {
		t.Fatal("AC-8.9/R3 daemon must override AI requires_admin=false to true on factory-config")
	}
	if prop.Confidence == 0.99 {
		t.Fatalf("AC-8.6/R3 daemon must compute confidence from verified episodes, not trust AI 0.99 (got %v)", prop.Confidence)
	}
	if err := ev.DirectMutateTrustedBranch(prop.ID, adminID); err == nil {
		t.Fatal("AC-8.9/R4 direct trusted_branch mutation must be blocked")
	}
	// Trial overlay created locally without touching repo.
	trialProp, err := ev.StartTrial(prop.ID, adminID)
	if err != nil {
		t.Fatalf("StartTrial: %v", err)
	}
	if _, err := os.Stat(trialProp.TrialOverlayPath); err != nil || !strings.HasPrefix(trialProp.TrialOverlayPath, filepath.Join(home, "trials")) {
		t.Fatalf("AC-8.6/R4 expected local trial overlay file, got %q (%v)", trialProp.TrialOverlayPath, err)
	}
}
