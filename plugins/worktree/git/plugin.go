// Package worktreegit implements the worktree.pool Cordis plugin for Git assembly lines (F21, Q1, Q2).
package worktreegit

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
)

// Plugin provides worktree.pool backed by real git worktree checkouts.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "worktree/git" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(storeseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	p := &pool{
		store:     st,
		repoLocks: map[string]*sync.Mutex{},
	}
	_, err = ctx.Provide(wtseam.ServiceKey, p)
	return err
}

type pool struct {
	store     storeseam.Store
	mu        sync.Mutex
	repoLocks map[string]*sync.Mutex
}

func (p *pool) lockRepo(repoPath string) func() {
	abs, err := filepath.Abs(repoPath)
	if err != nil {
		abs = repoPath
	}
	p.mu.Lock()
	m, ok := p.repoLocks[abs]
	if !ok {
		m = &sync.Mutex{}
		p.repoLocks[abs] = m
	}
	p.mu.Unlock()
	m.Lock()
	return m.Unlock
}

func runGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=FaktriOS",
		"GIT_AUTHOR_EMAIL=faktri@localhost",
		"GIT_COMMITTER_NAME=FaktriOS",
		"GIT_COMMITTER_EMAIL=faktri@localhost",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return strings.TrimSpace(string(out)), fmt.Errorf("git %s: %w (%s)", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

func (p *pool) HeadCommit(repoPath, ref string) (string, error) {
	if ref == "" {
		ref = "HEAD"
	}
	return runGit(repoPath, "rev-parse", ref)
}

func (p *pool) Acquire(bayID, repoPath, runID, lineID, baseRef, branchName string) (*wtseam.Worktree, error) {
	unlock := p.lockRepo(repoPath)
	defer unlock()

	if baseRef == "" {
		baseRef = "HEAD"
	}
	if lineID == "" {
		lineID = "line-1"
	}
	if branchName == "" {
		branchName = fmt.Sprintf("faktri/%s/%s", bayID, runID)
	}
	baseCommit, err := runGit(repoPath, "rev-parse", baseRef)
	if err != nil {
		return nil, fmt.Errorf("resolve base ref %q: %w", baseRef, err)
	}

	wtBase := filepath.Join(p.store.HomeDir(), "worktrees", bayID)
	if err := os.MkdirAll(wtBase, 0o700); err != nil {
		return nil, err
	}
	wtPath := filepath.Join(wtBase, fmt.Sprintf("%s-%s", lineID, runID))
	_ = os.RemoveAll(wtPath)

	if _, err := runGit(repoPath, "worktree", "add", "-B", branchName, wtPath, baseCommit); err != nil {
		return nil, err
	}
	wt := &wtseam.Worktree{
		BayID:      bayID,
		RunID:      runID,
		LineID:     lineID,
		RepoPath:   repoPath,
		Path:       wtPath,
		Branch:     branchName,
		BaseRef:    baseRef,
		BaseCommit: baseCommit,
	}
	if baseRef != "main" && baseRef != "HEAD" && baseRef != "master" {
		wt.StackedOn = baseRef
	}
	return wt, nil
}

func (p *pool) Release(wt *wtseam.Worktree) error {
	if wt == nil || wt.Path == "" {
		return nil
	}
	unlock := p.lockRepo(wt.RepoPath)
	defer unlock()
	_, _ = runGit(wt.RepoPath, "worktree", "remove", "--force", wt.Path)
	_ = os.RemoveAll(wt.Path)
	_, _ = runGit(wt.RepoPath, "worktree", "prune")
	return nil
}

func (p *pool) StackBranch(repoPath, parentBranch, newBranch string) error {
	unlock := p.lockRepo(repoPath)
	defer unlock()
	_, err := runGit(repoPath, "branch", "-f", newBranch, parentBranch)
	return err
}

func (p *pool) Rebase(wt *wtseam.Worktree, ontoRef string) (wtseam.RebaseResult, error) {
	if wt == nil {
		return wtseam.RebaseResult{}, fmt.Errorf("nil worktree")
	}
	unlock := p.lockRepo(wt.RepoPath)
	defer unlock()

	out, err := runGit(wt.Path, "rebase", ontoRef)
	if err != nil {
		// Collect conflicting files before aborting so worktree remains clean.
		cfOut, _ := runGit(wt.Path, "diff", "--name-only", "--diff-filter=U")
		var conflicts []string
		for _, line := range strings.Split(cfOut, "\n") {
			if t := strings.TrimSpace(line); t != "" {
				conflicts = append(conflicts, t)
			}
		}
		_, _ = runGit(wt.Path, "rebase", "--abort")
		return wtseam.RebaseResult{
			Clean:         false,
			ConflictFiles: conflicts,
			Message:       out,
		}, nil
	}
	head, _ := runGit(wt.Path, "rev-parse", "HEAD")
	return wtseam.RebaseResult{
		Clean:   true,
		NewHead: head,
	}, nil
}

func (p *pool) ChangedFiles(wt *wtseam.Worktree) ([]string, error) {
	if wt == nil {
		return nil, nil
	}
	seen := map[string]struct{}{}
	// Committed diff against baseCommit.
	if wt.BaseCommit != "" {
		if out, err := runGit(wt.Path, "diff", "--name-only", wt.BaseCommit); err == nil {
			for _, f := range strings.Split(out, "\n") {
				if t := strings.TrimSpace(f); t != "" && !strings.HasPrefix(t, ".faktri/") {
					seen[filepath.ToSlash(t)] = struct{}{}
				}
			}
		}
	}
	// Working tree tracked + untracked changes.
	if out, err := runGit(wt.Path, "status", "--porcelain"); err == nil {
		for _, line := range strings.Split(out, "\n") {
			if len(line) < 4 {
				continue
			}
			f := strings.TrimSpace(line[3:])
			if idx := strings.Index(f, " -> "); idx >= 0 {
				f = f[idx+4:]
			}
			f = filepath.ToSlash(strings.Trim(f, `"`))
			if f != "" && !strings.HasPrefix(f, ".faktri/") {
				seen[f] = struct{}{}
			}
		}
	}
	res := make([]string, 0, len(seen))
	for f := range seen {
		res = append(res, f)
	}
	sort.Strings(res)
	return res, nil
}

func (p *pool) DiffDigest(wt *wtseam.Worktree) (string, error) {
	if wt == nil {
		return "", nil
	}
	h := sha256.New()
	if wt.BaseCommit != "" {
		d, _ := runGit(wt.Path, "diff", wt.BaseCommit)
		h.Write([]byte(d))
	}
	files, _ := p.ChangedFiles(wt)
	for _, f := range files {
		h.Write([]byte("\nFILE:" + f + "\n"))
		if b, err := os.ReadFile(filepath.Join(wt.Path, filepath.FromSlash(f))); err == nil {
			h.Write(b)
		}
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

func (p *pool) CommitWithTrailers(wt *wtseam.Worktree, message string, trailers map[string]string) (string, error) {
	if wt == nil {
		return "", fmt.Errorf("nil worktree")
	}
	unlock := p.lockRepo(wt.RepoPath)
	defer unlock()

	// Stage everything except ephemeral .faktri/run-context files.
	_, _ = runGit(wt.Path, "add", "-A")
	_, _ = runGit(wt.Path, "reset", "--", ".faktri")

	staged, _ := runGit(wt.Path, "diff", "--cached", "--name-only")
	if strings.TrimSpace(staged) == "" {
		return runGit(wt.Path, "rev-parse", "HEAD")
	}

	keys := make([]string, 0, len(trailers))
	for k := range trailers {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var sb strings.Builder
	sb.WriteString(strings.TrimSpace(message))
	sb.WriteString("\n\n")
	for _, k := range keys {
		sb.WriteString(fmt.Sprintf("%s: %s\n", k, trailers[k]))
	}
	if _, err := runGit(wt.Path, "commit", "-m", sb.String()); err != nil {
		return "", err
	}
	return runGit(wt.Path, "rev-parse", "HEAD")
}

func (p *pool) MergeBranch(repoPath, sourceBranch, targetBranch, method string) (string, error) {
	unlock := p.lockRepo(repoPath)
	defer unlock()
	if targetBranch == "" {
		targetBranch = "main"
	}
	if _, err := runGit(repoPath, "checkout", targetBranch); err != nil {
		return "", err
	}
	args := []string{"merge", "--no-ff", sourceBranch, "-m", fmt.Sprintf("Merge %s into %s (FaktriOS)", sourceBranch, targetBranch)}
	if method == "squash" {
		if _, err := runGit(repoPath, "merge", "--squash", sourceBranch); err != nil {
			_, _ = runGit(repoPath, "merge", "--abort")
			return "", err
		}
		if _, err := runGit(repoPath, "commit", "-m", fmt.Sprintf("Squash merge %s (FaktriOS)\n\nFaktri-Bot-Commit: true", sourceBranch)); err != nil {
			return "", err
		}
		return runGit(repoPath, "rev-parse", "HEAD")
	}
	if _, err := runGit(repoPath, args...); err != nil {
		_, _ = runGit(repoPath, "merge", "--abort")
		return "", err
	}
	return runGit(repoPath, "rev-parse", "HEAD")
}

func (p *pool) Prune(repoPath string) (int, error) {
	unlock := p.lockRepo(repoPath)
	defer unlock()
	out, err := runGit(repoPath, "worktree", "prune", "-v")
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(out) == "" {
		return 0, nil
	}
	return len(strings.Split(out, "\n")), nil
}
