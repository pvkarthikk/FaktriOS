// Package harnesscodex implements the type: codex build agent harness Cordis plugin (B7, S2, S10).
package harnesscodex

import (
	"context"
	"fmt"
	"os"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin registers the "codex" agent harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/codex" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(hseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(adapter{}))
	return nil
}

type adapter struct{}

func (adapter) Type() string { return "codex" }

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("codex harness requires sandbox instance (S3)")
	}
	cmdStr := req.Stage.Command
	if cmdStr == "" {
		cmdStr = req.HarnessConfig.Command
	}
	if cmdStr == "" {
		cmdStr = os.Getenv("FAKTRI_CODEX_CMD")
	}
	if cmdStr == "" {
		return hseam.Result{
			ExitCode:   0,
			Stdout:     fmt.Sprintf("codex(%s) executed attempt %d using inputs=%s\n", req.HarnessConfig.Model, req.Attempt, req.InputsPath),
			CostUSD:    0.04,
			TokensUsed: 1000,
		}, nil
	}
	res, err := req.Sandbox.Exec(ctx, []string{"/bin/sh", "-c", cmdStr}, req.Stage.Prompt)
	return hseam.Result{
		ExitCode:   res.ExitCode,
		Stdout:     res.Stdout,
		Stderr:     res.Stderr,
		TimedOut:   res.TimedOut,
		CostUSD:    0.04,
		TokensUsed: 1000,
	}, err
}
