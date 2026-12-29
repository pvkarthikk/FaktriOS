// Package sandbox defines the sandbox.runner capability seam (S3, S10, N1, R2).
// Swapping sandbox.runner inside a Cordis Isolate realm moves all harnesses together.
package sandbox

import (
	"context"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the universal stage sandbox runner inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "sandbox.runner"

// Spec configures isolation, pinned image, per-role network rules, and secret policy.
type Spec struct {
	RunID            string
	BayID            string
	StageID          string
	StageRole        string // "build", "verify", "land", "release", "deploy", "rollback", "gate"
	Workdir          string
	Isolation        string // "container" or "os-sandbox"
	Image            string // digest-pinned image for container mode (R2, S14)
	Network          string // "none" or "allowlist"
	AllowedHosts     []string
	Env              map[string]string
	Secrets          map[string]string // stripped automatically when StageRole == "build" (S10)
	BlockedPorts     []int             // defaults to [7421, 7422] (N1)
	Timeout          time.Duration
}

// ExecResult captures command execution output inside a prepared sandbox.
type ExecResult struct {
	ExitCode   int
	Stdout     string
	Stderr     string
	Duration   time.Duration
	TimedOut   bool
	EffectiveEnv map[string]string
}

// Instance is a prepared, disposable sandbox bound to one stage execution.
type Instance interface {
	Spec() Spec
	Exec(ctx context.Context, argv []string, stdin string) (ExecResult, error)
	CheckHostAllowed(host string, port int) error
	Cleanup() error
}

// Runner creates isolated stage sandboxes.
type Runner interface {
	Name() string
	Prepare(spec Spec) (Instance, error)
}
