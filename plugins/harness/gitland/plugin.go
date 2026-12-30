// Package harnessgitland implements the type: git-land harness Cordis plugin (F1, N4, N21, R10, R11, K3).
// When an `origin` remote exists, it performs a real `git push` and opens a real GitHub PR via the
// REST API (or `gh pr create`), never fabricating a `local-pr://` URL.
package harnessgitland

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
)

// Plugin registers the "git-land" stage harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/git-land" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(hseam.ServiceKey),
		cordis.Require(wtseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	if err != nil {
		return err
	}
	pool, err := cordis.MustUse[wtseam.Pool](ctx, wtseam.ServiceKey)
	if err != nil {
		return err
	}
	ks, err := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(&adapter{pool: pool, ks: ks}))
	return nil
}

type adapter struct {
	pool wtseam.Pool
	ks   ksseam.Store
}

func (*adapter) Type() string { return "git-land" }

func (a *adapter) resolveToken(credRef string) string {
	if raw, err := a.ks.Get("landing." + credRef); err == nil && len(raw) > 0 {
		return strings.TrimSpace(string(raw))
	}
	if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		return tok
	}
	return strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
}

func (a *adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Simulate {
		return hseam.Result{Stdout: "simulation: skipping git-land (N12)"}, nil
	}
	if req.Worktree == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("git-land requires an active worktree")
	}

	// N21: Resolve landing account credential_ref if configured (without printing secret).
	credRef := "git-landing-default"
	strategy := "pr-only"
	waitForMerge := false
	mergeMethod := "squash"
	targetBranch := "main"
	if req.Manifest != nil {
		if req.Manifest.Bay.Repo != nil && req.Manifest.Bay.Repo.TrustedBranch != "" {
			targetBranch = req.Manifest.Bay.Repo.TrustedBranch
		}
		if req.Manifest.Bay.Landing != nil {
			l := req.Manifest.Bay.Landing
			if l.CredentialRef != "" {
				credRef = l.CredentialRef
			}
			if l.Strategy != "" {
				strategy = l.Strategy
			}
			if l.WaitForMerge != nil {
				waitForMerge = *l.WaitForMerge
			}
			if l.MergeMethod != "" {
				mergeMethod = l.MergeMethod
			}
		}
	}
	token := a.resolveToken(credRef)
	hasCred := token != ""

	// F1 & N4: Commit verified changes with FaktriOS provenance trailers (supports ignore_faktri_commits).
	title := fmt.Sprintf("faktri(%s): land verified changes for %s", req.BayID, req.RunID)
	trailers := map[string]string{
		"Faktri-Run-Id":      req.RunID,
		"Faktri-Bay":         req.BayID,
		"Faktri-Stage":       req.Stage.ID,
		"Faktri-Line":        req.Worktree.LineID,
		"Faktri-Bot-Commit":  "true",
		"Faktri-Landing-Ref": credRef,
	}
	if req.ActorID != "" {
		trailers["Faktri-Initiator"] = req.ActorID
	}
	sha, err := a.pool.CommitWithTrailers(req.Worktree, title, trailers)
	if err != nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("git-land commit failed: %w", err)
	}

	// K3: Detect `origin` remote. When present, push the real branch and open a real GitHub PR.
	remoteURL := getOriginRemoteURL(req.Worktree.Path)
	prURL := ""
	pushNote := ""
	if remoteURL != "" {
		if err := gitPushBranch(ctx, req.Worktree.Path, remoteURL, req.Worktree.Branch, token); err != nil {
			return hseam.Result{ExitCode: 1, CommitSHA: sha, PRBranch: req.Worktree.Branch}, fmt.Errorf("K3: git-land push to origin failed: %w", err)
		}
		pushNote = "pushed to origin"
		ownerRepo := parseGitHubOwnerRepo(remoteURL)
		if override := strings.TrimSpace(os.Getenv("FAKTRI_GITHUB_REPO")); override != "" {
			ownerRepo = override
		}
		apiOverride := strings.TrimSpace(os.Getenv("FAKTRI_GITHUB_API_URL"))
		body := fmt.Sprintf("Automated verified landing from FaktriOS.\n\n- Run: `%s`\n- Bay: `%s`\n- Commit: `%s`\n- Line: `%s`\n",
			req.RunID, req.BayID, sha, req.Worktree.LineID)

		if ownerRepo != "" && (token != "" || apiOverride != "") {
			createdURL, err := createGitHubPR(ctx, apiOverride, ownerRepo, token, title, req.Worktree.Branch, targetBranch, body)
			if err != nil {
				return hseam.Result{ExitCode: 1, CommitSHA: sha, PRBranch: req.Worktree.Branch}, fmt.Errorf("K3: GitHub PR creation failed: %w", err)
			}
			prURL = createdURL
		} else if ownerRepo != "" && isGitHubRemote(remoteURL) {
			if ghBin, err := exec.LookPath("gh"); err == nil {
				createdURL, err := createPRViaGH(ctx, ghBin, req.Worktree.Path, req.Worktree.Branch, targetBranch, title, body)
				if err != nil {
					return hseam.Result{ExitCode: 1, CommitSHA: sha, PRBranch: req.Worktree.Branch}, fmt.Errorf("K3: gh pr create failed: %w", err)
				}
				prURL = createdURL
			} else {
				prURL = fmt.Sprintf("https://github.com/%s/compare/%s...%s", ownerRepo, targetBranch, req.Worktree.Branch)
			}
		} else {
			prURL = remoteURL + "#" + req.Worktree.Branch
		}
	} else {
		prURL = fmt.Sprintf("local-branch://%s/%s", req.BayID, req.Worktree.Branch)
		pushNote = "no git remote 'origin' configured; committed locally"
	}

	if strategy == "pr-only" && waitForMerge {
		// R10/R11: Pause waiting for mapped human PR merge (bounded by merge_timeout).
		return hseam.Result{
			ExitCode:  0,
			CommitSHA: sha,
			PRBranch:  req.Worktree.Branch,
			PRURL:     prURL,
			Paused:    true,
			PauseNote: fmt.Sprintf("Branch %s %s (%s, cred_configured=%v); awaiting mapped human merge approval (R10/R11)", req.Worktree.Branch, pushNote, prURL, hasCred),
			Stdout:    fmt.Sprintf("Committed %s on %s (%s); %s (awaiting_pr_merge)\n", sha[:min(12, len(sha))], req.Worktree.Branch, pushNote, prURL),
		}, nil
	}

	// Direct / auto-land merge onto trusted_branch.
	mergedSHA, err := a.pool.MergeBranch(req.Worktree.RepoPath, req.Worktree.Branch, targetBranch, mergeMethod)
	if err != nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("git-land merge failed: %w", err)
	}
	return hseam.Result{
		ExitCode:  0,
		CommitSHA: mergedSHA,
		PRBranch:  req.Worktree.Branch,
		PRURL:     prURL,
		Stdout:    fmt.Sprintf("Landed %s onto %s (%s, %s)\n", mergedSHA[:min(12, len(mergedSHA))], targetBranch, mergeMethod, pushNote),
	}, nil
}

func getOriginRemoteURL(workdir string) string {
	cmd := exec.Command("git", "-C", workdir, "remote", "get-url", "origin")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func gitPushBranch(ctx context.Context, workdir, remoteURL, branch, token string) error {
	args := []string{"-C", workdir}
	if token != "" && strings.HasPrefix(strings.ToLower(remoteURL), "https://") {
		basic := base64.StdEncoding.EncodeToString([]byte("x-access-token:" + token))
		args = append(args, "-c", "http.extraHeader=Authorization: Basic "+basic)
	}
	args = append(args, "push", "-u", "origin", "HEAD:refs/heads/"+branch)
	cmd := exec.CommandContext(ctx, "git", args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		// Never leak token in error output.
		safeOut := string(out)
		if token != "" {
			safeOut = strings.ReplaceAll(safeOut, token, "[REDACTED]")
		}
		return fmt.Errorf("git push failed: %w (%s)", err, strings.TrimSpace(safeOut))
	}
	return nil
}

func isGitHubRemote(remoteURL string) bool {
	low := strings.ToLower(remoteURL)
	return strings.Contains(low, "github.com/") || strings.Contains(low, "github.com:")
}

func parseGitHubOwnerRepo(remoteURL string) string {
	u := strings.TrimSpace(remoteURL)
	u = strings.TrimSuffix(u, ".git")
	switch {
	case strings.Contains(u, "github.com/"):
		parts := strings.SplitN(u, "github.com/", 2)
		return strings.Trim(parts[1], "/")
	case strings.Contains(u, "github.com:"):
		parts := strings.SplitN(u, "github.com:", 2)
		return strings.Trim(parts[1], "/")
	default:
		return ""
	}
}

func createGitHubPR(ctx context.Context, apiBase, ownerRepo, token, title, head, base, body string) (string, error) {
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	apiBase = strings.TrimRight(apiBase, "/")
	endpoint := fmt.Sprintf("%s/repos/%s/pulls", apiBase, ownerRepo)

	payload, _ := json.Marshal(map[string]string{
		"title": title,
		"head":  head,
		"base":  base,
		"body":  body,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "FaktriOS/1.3")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	client := &http.Client{Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	respBody, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return "", fmt.Errorf("GitHub API HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(respBody)))
	}
	var out struct {
		HTMLURL string `json:"html_url"`
	}
	if err := json.Unmarshal(respBody, &out); err != nil || out.HTMLURL == "" {
		return "", fmt.Errorf("GitHub API response missing html_url: %s", strings.TrimSpace(string(respBody)))
	}
	return out.HTMLURL, nil
}

func createPRViaGH(ctx context.Context, ghBin, workdir, head, base, title, body string) (string, error) {
	cmd := exec.CommandContext(ctx, ghBin, "pr", "create", "--head", head, "--base", base, "--title", title, "--body", body)
	cmd.Dir = workdir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("%w (%s)", err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
