// Package harnesshumangate implements the type: human-gate harness Cordis plugin (B7, S16).
package harnesshumangate

import (
	"context"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin registers the "human-gate" stage harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/human-gate" }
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

func (adapter) Type() string { return "human-gate" }

func (adapter) Run(_ context.Context, req hseam.Request) (hseam.Result, error) {
	return hseam.Result{
		Paused:    true,
		PauseNote: "paused at explicit human-gate stage " + req.Stage.ID,
		Stdout:    "Waiting for human approval on stage " + req.Stage.ID + "\n",
	}, nil
}
