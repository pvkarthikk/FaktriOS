package trackergithub_test

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	trseam "github.com/pvkarthikk/FaktriOS/internal/seams/tracker"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestP1_20_GitHubWebhookRoutingAndAutoWriteBack(t *testing.T) {
	var mu sync.Mutex
	var postedPaths []string
	var postedBodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		postedPaths = append(postedPaths, r.URL.Path)
		postedBodies = append(postedBodies, string(b))
		mu.Unlock()
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"id":1}`))
	}))
	defer srv.Close()

	t.Setenv("FAKTRI_HOME", t.TempDir())
	t.Setenv("FAKTRI_GITHUB_API_URL", srv.URL)
	t.Setenv("GH_TOKEN", "test-tok")

	ctx, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("mount local-daemon: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	tr, _ := cordis.MustUse[trseam.Registry](ctx, trseam.ServiceKey)

	dir := t.TempDir()
	yml := `apiVersion: faktri/v1
bay:
  id: gh-routed
  name: GH Routed Bay
  repo: { url: https://github.com/acme/payments, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  review: { mode: none }
triggers:
  - id: gh-issues
    type: github-issue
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
	mp := filepath.Join(dir, "faktri.yml")
	_ = os.WriteFile(mp, []byte(yml), 0o644)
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
	lm, err := ldr.LoadFile(mp)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	rec, pend, err := pol.RegisterBay("usr_admin", lm)
	if err != nil {
		t.Fatalf("RegisterBay: %v", err)
	}
	if pend != nil {
		_, _ = pol.DecidePending("usr_admin", rec.ID, true, "ok")
	}

	// Standard GitHub webhook payload with NO synthetic top-level bay_id!
	body := []byte(`{
		"action": "opened",
		"repository": { "full_name": "acme/payments", "html_url": "https://github.com/acme/payments" },
		"issue": {
			"number": 42,
			"title": "Fix rounding",
			"body": "Please fix rounding",
			"html_url": "https://github.com/acme/payments/issues/42",
			"user": { "login": "alice" }
		}
	}`)
	secret := "whsec_test"
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	sig := "sha256=" + hex.EncodeToString(mac.Sum(nil))

	link, err := tr.HandleWebhook("github", secret, map[string]string{"X-Hub-Signature-256": sig}, body)
	if err != nil {
		t.Fatalf("P1.20 HandleWebhook failed: %v", err)
	}
	if link.BayID != "gh-routed" || link.RunID == "" {
		t.Fatalf("P1.20 expected routed bay gh-routed with run, got %+v", link)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(postedPaths) == 0 || postedPaths[0] != "/repos/acme/payments/issues/42/comments" {
		t.Fatalf("P1.20 expected automatic write-back comment POST to issue #42, got paths=%v bodies=%v", postedPaths, postedBodies)
	}
	if !strings.Contains(postedBodies[0], link.RunID) {
		t.Fatalf("P1.20 write-back comment missing run_id %s: %s", link.RunID, postedBodies[0])
	}
}
