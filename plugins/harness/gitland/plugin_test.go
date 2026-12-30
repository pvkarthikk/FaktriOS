package harnessgitland_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
	harnessgitland "github.com/pvkarthikk/FaktriOS/plugins/harness/gitland"
	harnessreg "github.com/pvkarthikk/FaktriOS/plugins/harness/registry"
	keystoreos "github.com/pvkarthikk/FaktriOS/plugins/keystore/os"
	storesqlite "github.com/pvkarthikk/FaktriOS/plugins/store/sqlite"
	worktreegit "github.com/pvkarthikk/FaktriOS/plugins/worktree/git"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=safe.bareRepository", "GIT_CONFIG_VALUE_0=explicit",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestK3_GitLandPushesRealBranchAndCreatesGitHubPR(t *testing.T) {
	home := t.TempDir()
	bare := filepath.Join(t.TempDir(), "origin.git")
	repo := filepath.Join(t.TempDir(), "work")
	if err := os.MkdirAll(bare, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	runGit(t, filepath.Dir(bare), "init", "--bare", "-b", "main", bare)
	runGit(t, repo, "init", "-b", "main")
	_ = os.WriteFile(filepath.Join(repo, "README.md"), []byte("init\n"), 0o644)
	runGit(t, repo, "add", "-A")
	runGit(t, repo, "commit", "-m", "initial")
	runGit(t, repo, "remote", "add", "origin", bare)
	runGit(t, repo, "push", "-u", "origin", "main")

	var gotPath, gotAuth string
	var gotBody map[string]string
	ghSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"number":   42,
			"html_url": "https://github.com/acme/demo/pull/42",
		})
	}))
	defer ghSrv.Close()

	t.Setenv("FAKTRI_HOME", home)
	t.Setenv("FAKTRI_GITHUB_API_URL", ghSrv.URL)
	t.Setenv("FAKTRI_GITHUB_REPO", "acme/demo")

	ctx := cordis.New()
	t.Cleanup(ctx.Dispose)
	for _, p := range []cordis.Plugin{
		storesqlite.Plugin,
		keystoreos.Plugin,
		worktreegit.Plugin,
		harnessreg.Plugin,
		harnessgitland.Plugin,
	} {
		if _, err := ctx.Plugin(p, nil); err != nil {
			t.Fatalf("mount %s: %v", p.Name(), err)
		}
	}

	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	_ = ks.Set("landing.git-landing-default", []byte("ghp_test_token_123"))

	pool, _ := cordis.MustUse[wtseam.Pool](ctx, wtseam.ServiceKey)
	wt, err := pool.Acquire("demo-bay", repo, "run_k3", "line-1", "main", "faktri/run_k3")
	if err != nil {
		t.Fatalf("Acquire worktree: %v", err)
	}
	t.Cleanup(func() { _ = pool.Release(wt) })
	_ = os.WriteFile(filepath.Join(wt.Path, "feature.txt"), []byte("hello\n"), 0o644)

	hr, _ := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	gl, _ := hr.Get("git-land")
	wait := true
	res, err := gl.Run(context.Background(), hseam.Request{
		RunID:    "run_k3",
		BayID:    "demo-bay",
		Stage:    mseam.Stage{ID: "land"},
		Worktree: wt,
		Manifest: &mseam.Manifest{
			Bay: mseam.Bay{
				ID:      "demo-bay",
				Repo:    &mseam.Repo{TrustedBranch: "main"},
				Landing: &mseam.Landing{Strategy: "pr-only", WaitForMerge: &wait},
			},
		},
	})
	if err != nil {
		t.Fatalf("git-land failed: %v", err)
	}

	// 1. Branch really exists on bare origin remote!
	branches := runGit(t, filepath.Dir(bare), "--git-dir", bare, "branch", "--list", wt.Branch)
	if !strings.Contains(branches, wt.Branch) {
		t.Fatalf("K3 expected branch %q pushed to bare origin, got branches: %q", wt.Branch, branches)
	}
	// 2. Real GitHub PR POST was issued with Bearer token!
	if gotPath != "/repos/acme/demo/pulls" {
		t.Fatalf("K3 expected POST /repos/acme/demo/pulls, got %q", gotPath)
	}
	if gotAuth != "Bearer ghp_test_token_123" {
		t.Fatalf("K3 expected Bearer auth header, got %q", gotAuth)
	}
	if gotBody["head"] != wt.Branch || gotBody["base"] != "main" {
		t.Fatalf("K3 unexpected PR body: %#v", gotBody)
	}
	// 3. Returned PR URL is the real API html_url!
	if res.PRURL != "https://github.com/acme/demo/pull/42" {
		t.Fatalf("K3 expected real PR URL, got %q", res.PRURL)
	}
}
