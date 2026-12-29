// Package worktree defines the worktree.pool capability seam for Git assembly lines (F21, Q1, Q2).
package worktree

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the Git worktree assembly line pool inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "worktree.pool"

// Worktree represents an acquired assembly line checkout for a single run.
type Worktree struct {
	BayID      string `json:"bay_id"`
	RunID      string `json:"run_id"`
	LineID     string `json:"line_id"` // e.g. "line-1", "line-2"
	RepoPath   string `json:"repo_path"`
	Path       string `json:"path"`
	Branch     string `json:"branch"`
	BaseRef    string `json:"base_ref"`
	BaseCommit string `json:"base_commit"`
	StackedOn  string `json:"stacked_on,omitempty"`
}

// RebaseResult captures the outcome of rebasing a worktree onto an updated base branch (Q2).
type RebaseResult struct {
	Clean         bool     `json:"clean"`
	NewHead       string   `json:"new_head,omitempty"`
	ConflictFiles []string `json:"conflict_files,omitempty"`
	Message       string   `json:"message,omitempty"`
}

// Pool manages per-bay Git worktree assembly lines with safe repo locking.
type Pool interface {
	Acquire(bayID, repoPath, runID, lineID, baseRef, branchName string) (*Worktree, error)
	Release(wt *Worktree) error
	StackBranch(repoPath, parentBranch, newBranch string) error
	Rebase(wt *Worktree, ontoRef string) (RebaseResult, error)
	ChangedFiles(wt *Worktree) ([]string, error)
	DiffDigest(wt *Worktree) (string, error)
	CommitWithTrailers(wt *Worktree, message string, trailers map[string]string) (string, error)
	HeadCommit(repoPath, ref string) (string, error)
	MergeBranch(repoPath, sourceBranch, targetBranch, method string) (string, error)
	Prune(repoPath string) (int, error)
}
