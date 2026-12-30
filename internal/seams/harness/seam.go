// Package harness defines the harness.registry capability seam for pluggable stage harnesses (B7, B8, G13).
package harness

import (
	"context"
	"errors"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
	wtseam "github.com/pvkarthikk/FaktriOS/internal/seams/worktree"
)

// ServiceKey names the stage harness registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "harness.registry"

// SupportedManifestHarnessTypes is the single canonical list of valid `harnesses.<name>.type` values
// across schema, validation, CLI help, and runtime registry (SPEC-17).
var SupportedManifestHarnessTypes = []string{
	"shell",
	"docker",
	"claude-code",
	"codex",
	"copilot",
	"openhands",
	"acp",
	"custom",
}

// BuiltinStageHarnesses are built-in shorthand identifiers usable directly in `flow[].harness`
// without declaring an entry under `harnesses:`.
var BuiltinStageHarnesses = []string{
	"shell",
	"docker",
	"git-land",
	"human-gate",
}

// DefaultAllowedHarnessTypes is the default factory `[security.ceilings].allowed_harness_types` allowlist.
// Opt-in adapters (`openhands`, `acp`, `custom`) require explicit factory enablement.
var DefaultAllowedHarnessTypes = []string{
	"shell",
	"docker",
	"git-land",
	"human-gate",
	"claude-code",
	"codex",
	"copilot",
}

// IsSupportedManifestHarnessType reports whether t is in SupportedManifestHarnessTypes.
func IsSupportedManifestHarnessType(t string) bool {
	for _, s := range SupportedManifestHarnessTypes {
		if s == t {
			return true
		}
	}
	return false
}

// IsBuiltinStageHarness reports whether name is a built-in stage shorthand harness.
func IsBuiltinStageHarness(name string) bool {
	for _, s := range BuiltinStageHarnesses {
		if s == name {
			return true
		}
	}
	return false
}

// TransientError marks a harness error as explicitly transient and eligible for bounded retry.
type TransientError struct {
	Err error
}

func (e *TransientError) Error() string {
	if e == nil || e.Err == nil {
		return "transient harness error"
	}
	return e.Err.Error()
}

func (e *TransientError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

func (e *TransientError) Transient() bool { return true }

// IsTransientError reports whether err (or any wrapped error) declares Transient() bool == true.
func IsTransientError(err error) bool {
	if err == nil {
		return false
	}
	var te interface{ Transient() bool }
	return errors.As(err, &te) && te.Transient()
}

// IdempotentRetryer may be implemented by harness adapters that explicitly support safe
// idempotent replay of side-effect stages (land, release, deploy, rollback).
type IdempotentRetryer interface {
	SupportsIdempotentRetry() bool
}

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
	Transient  bool // true when harness explicitly marks this failure as transient/retryable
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
