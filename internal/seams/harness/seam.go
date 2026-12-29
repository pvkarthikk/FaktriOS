// Package harness defines the harness.registry capability seam for pluggable stage harnesses (B7, B8, G13).
package harness

import (
	"context"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
)

// ServiceKey names the stage harness registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "harness.registry"

// Request passes stage execution parameters to a harness Adapter.
type Request struct {
	RunID         string
	BayID         string
	Stage         mseam.Stage
	HarnessConfig mseam.Harness
	Manifest      *mseam.Manifest
	Worktree      *wtseam.Worktree
	Sandbox       sbseam.Instance
	InputsPath    string
	FeedbackPath  string
	Attempt       int
	ActorID       string
	Simulate      bool
}

// Result reports stage execution outcome and resource usage.
type Result struct {
	ExitCode   int
	Stdout     string
	Stderr     string
	CostUSD    float64
	TokensUsed int
	TimedOut   bool
	Paused     bool // true when a human-gate or wait-for-merge pauses the run
	PauseNote  string
	CommitSHA  string
	PRBranch   string
	PRURL      string
	Outputs    map[string]any
}

// Adapter executes a stage for one harness type (shell, docker, git-land, claude-code, codex, acp, etc.).
type Adapter interface {
	Type() string
	Run(ctx context.Context, req Request) (Result, error)
}

// Registry stores active harness adapters with reversible Cordis registration.
type Registry interface {
	Register(adapter Adapter) cordis.Disposer
	Get(harnessType string) (Adapter, bool)
	Types() []string
}
