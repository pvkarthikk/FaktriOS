// Package harnessshell implements the type: shell harness Cordis plugin (B7).
package harnessshell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin registers the "shell" stage harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/shell" }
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

func (adapter) Type() string { return "shell" }

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("shell harness requires sandbox instance")
	}
	shellBin := req.HarnessConfig.Command
	if shellBin == "" {
		shellBin = "/bin/sh"
	}
	cmdStr := req.Stage.Command
	if cmdStr == "" {
		cmdStr = "true"
	}
	res, err := req.Sandbox.Exec(ctx, []string{shellBin, "-c", cmdStr}, "")
	out := hseam.Result{
		ExitCode: res.ExitCode,
		Stdout:   res.Stdout,
		Stderr:   res.Stderr,
		TimedOut: res.TimedOut,
	}
	if err != nil {
		return out, err
	}
	// Load stage outputs_file if declared and present.
	if req.Stage.OutputsFile != "" && req.Worktree != nil {
		p := filepath.Join(req.Worktree.Path, filepath.FromSlash(req.Stage.OutputsFile))
		if b, err := os.ReadFile(p); err == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				out.Outputs = m
			}
		}
	}
	return out, nil
}
