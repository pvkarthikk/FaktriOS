// Package harnessdocker implements the type: docker harness Cordis plugin (B7, S14).
package harnessdocker

import (
	"context"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin registers the "docker" stage harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/docker" }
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

func (adapter) Type() string { return "docker" }

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("docker harness requires sandbox instance")
	}
	img := req.Stage.SandboxImage
	if img == "" {
		img = req.HarnessConfig.Image
	}
	if img != "" && !strings.Contains(img, "@sha256:") {
		return hseam.Result{ExitCode: 2}, fmt.Errorf("S14: docker harness image %q must be pinned by @sha256 digest", img)
	}
	cmdStr := req.Stage.Command
	if cmdStr == "" {
		cmdStr = "true"
	}
	res, err := req.Sandbox.Exec(ctx, []string{"/bin/sh", "-c", cmdStr}, "")
	return hseam.Result{
		ExitCode: res.ExitCode,
		Stdout:   res.Stdout,
		Stderr:   res.Stderr,
		TimedOut: res.TimedOut,
	}, err
}
