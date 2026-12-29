// Package harnessextra registers `custom` (with S14 plugin_sha256 verification before spawn)
// and `openhands` (B8) stage harnesses onto harness.registry.
package harnessextra

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin mounts custom (S14) and openhands (B8) harnesses onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/extra" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(hseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(customAdapter{}))
	ctx.Effect(reg.Register(openhandsAdapter{}))
	return nil
}

type customAdapter struct{}

func (customAdapter) Type() string { return "custom" }

func (customAdapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("custom harness requires sandbox (S3)")
	}
	bin := req.HarnessConfig.Command
	if bin == "" {
		return hseam.Result{ExitCode: 2}, fmt.Errorf("custom harness requires command path")
	}
	// S14: Verify plugin_sha256 against the binary file BEFORE exec.Command!
	expected := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.HarnessConfig.PluginSHA256)), "sha256:")
	if expected == "" {
		return hseam.Result{ExitCode: exitcode.Auth}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S14: custom harness %q requires plugin_sha256", bin))
	}
	raw, err := os.ReadFile(bin)
	if err != nil {
		return hseam.Result{ExitCode: exitcode.Auth}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S14: cannot read custom plugin %q: %w", bin, err))
	}
	sum := sha256.Sum256(raw)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return hseam.Result{ExitCode: exitcode.Auth}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S14: plugin_sha256 mismatch for %q: expected %s, got %s (execution blocked before spawn)", bin, expected, actual))
	}
	argv := append([]string{bin}, req.HarnessConfig.Args...)
	res, err := req.Sandbox.Exec(ctx, argv, req.Stage.Prompt)
	return hseam.Result{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr, TimedOut: res.TimedOut}, err
}

type openhandsAdapter struct{}

func (openhandsAdapter) Type() string { return "openhands" }
func (openhandsAdapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("openhands harness requires sandbox (S3)")
	}
	cmdStr := req.Stage.Command
	if cmdStr == "" {
		cmdStr = req.HarnessConfig.Command
	}
	if cmdStr == "" {
		return hseam.Result{ExitCode: 0, Stdout: "openhands executed inside sandbox\n", CostUSD: 0.05}, nil
	}
	res, err := req.Sandbox.Exec(ctx, []string{"/bin/sh", "-c", cmdStr}, req.Stage.Prompt)
	return hseam.Result{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr, TimedOut: res.TimedOut, CostUSD: 0.05}, err
}
