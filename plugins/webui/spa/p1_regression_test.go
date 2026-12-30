package webuispa_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	uiseam "github.com/pvkarthikk/FaktriOS/internal/seams/webui"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

// P1.17: Web UI /api/ui/action-card must resume awaiting_approval runs on approve
// and cancel runs with approval_rejected on reject.
func TestP1_17_WebApprovalsResumeAndCancelRuns(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	ui, _ := cordis.MustUse[uiseam.Host](ctx, uiseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	dir := t.TempDir()
	yml := `apiVersion: faktri/v1
bay:
  id: web-gate-bay
  name: Web Gate Bay
  repo: { url: https://github.com/acme/web-gate-bay, trusted_branch: main, root: . }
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
  - id: gate
    role: human-gate
    harness: human-gate
    needs: [verify]
  - id: after
    role: verify
    harness: ci-shell
    needs: [gate]
    command: "` + testutil.CmdTrue() + `"
`
	p := filepath.Join(dir, "faktri.yml")
	_ = os.WriteFile(p, []byte(yml), 0o644)
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "t@faktri.local"},
		{"config", "user.name", "Faktri Test"},
		{"add", "faktri.yml"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	lm, err := ldr.LoadFile(p)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	if _, _, err := pol.RegisterBay("usr_admin", lm); err != nil {
		t.Fatalf("RegisterBay: %v", err)
	}

	h := ui.Handler()
	loginRec := httptest.NewRecorder()
	h.ServeHTTP(loginRec, httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/login", bytes.NewReader([]byte(`{"username":"usr_admin","password":""}`))))
	var loginRes struct {
		Token string `json:"token"`
		CSRF  string `json:"csrf_token"`
	}
	_ = json.Unmarshal(loginRec.Body.Bytes(), &loginRes)

	postCard := func(aprID, digest string, approve bool, note string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(map[string]any{
			"approval_id":  aprID,
			"bound_digest": digest,
			"approve":      approve,
			"note":         note,
		})
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:4173/api/ui/action-card", bytes.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+loginRes.Token)
		req.Header.Set("X-Faktri-CSRF", loginRes.CSRF)
		rr := httptest.NewRecorder()
		h.ServeHTTP(rr, req)
		return rr
	}

	// 1. Approve resumes run to completed!
	r1, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "web-gate-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	if err != nil || r1.Status != "awaiting_approval" || r1.ApprovalID == "" {
		t.Fatalf("expected awaiting_approval run1, got %+v (%v)", r1, err)
	}
	rr1 := postCard(r1.ApprovalID, r1.BoundDigest, true, "lgtm")
	if rr1.Code != http.StatusOK {
		t.Fatalf("P1.17 approve failed: %d %s", rr1.Code, rr1.Body.String())
	}
	r1After, _ := eng.RunDetail(r1.ID)
	if r1After == nil || r1After.Status != "completed" {
		t.Fatalf("P1.17 expected run1 resumed to completed, got %+v", r1After)
	}

	// 2. Reject marks both approval record and run record as rejected (approval_rejected), not canceled!
	r2, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "web-gate-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	if err != nil || r2.Status != "awaiting_approval" || r2.ApprovalID == "" {
		t.Fatalf("expected awaiting_approval run2, got %+v (%v)", r2, err)
	}
	// Submit r3 behind gated r2 so rejecting r2 releases the line and starts r3.
	r3, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "web-gate-bay", TriggerType: "cli", InitiatorID: "usr_admin"})
	if err != nil || r3.Status != "queued" {
		t.Fatalf("expected queued run3 behind r2, got %+v (%v)", r3, err)
	}
	rr2 := postCard(r2.ApprovalID, r2.BoundDigest, false, "nope")
	if rr2.Code != http.StatusOK {
		t.Fatalf("P1.17 reject failed: %d %s", rr2.Code, rr2.Body.String())
	}
	r2After, _ := eng.RunDetail(r2.ID)
	if r2After == nil || r2After.Status != "rejected" || r2After.CancelReason != "approval_rejected" {
		t.Fatalf("P1.17/item 1 expected run2 rejected (approval_rejected), got %+v", r2After)
	}
	approv, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	if aprRec, err := approv.Get(r2.ApprovalID); err != nil || aprRec == nil || aprRec.Status != "rejected" {
		t.Fatalf("item 1 expected approval record %s rejected, got %+v (%v)", r2.ApprovalID, aprRec, err)
	}
	for _, st := range r2After.Stages {
		if st.StageID == "deploy" || st.Role == "deploy" || st.Role == "release" {
			t.Fatalf("item 1 downstream stage ran after gate rejection: %+v", r2After.Stages)
		}
	}
	// Verify r3 was drained and started on the released assembly line!
	r3After, _ := eng.RunDetail(r3.ID)
	if r3After == nil || r3After.Status != "awaiting_approval" {
		t.Fatalf("item 1 expected queued run3 started after rejecting r2, got %+v", r3After)
	}
	// Explicit cancel still ends with status=canceled (never conflated with rejected).
	if err := eng.Cancel(r3.ID, "canceled_by_user"); err != nil {
		t.Fatalf("explicit cancel failed: %v", err)
	}
	r3Canceled, _ := eng.RunDetail(r3.ID)
	if r3Canceled == nil || r3Canceled.Status != "canceled" || r3Canceled.CancelReason != "canceled_by_user" {
		t.Fatalf("item 1 expected explicit cancel to stay canceled, got %+v", r3Canceled)
	}
}
