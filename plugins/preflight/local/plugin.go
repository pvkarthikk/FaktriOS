// Package preflightlocal implements the preflight.runner Cordis plugin (G3, N12).
package preflightlocal

import (
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
)

// Plugin provides preflight.runner executing zero-secret dependent build+verify checks (G3, N12).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "preflight/local" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(engseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	_, err := ctx.Provide(pfseam.ServiceKey, &runner{policy: pol, loader: ldr, engine: eng})
	return err
}

type runner struct {
	policy policyseam.Service
	loader mseam.Loader
	engine engseam.Scheduler
}

func (r *runner) Run(providerBay, ref string, payload map[string]any, dependentFilter []string) (pfseam.Report, error) {
	bays, err := r.policy.ListBays()
	if err != nil {
		return pfseam.Report{}, err
	}
	filterSet := map[string]bool{}
	for _, f := range dependentFilter {
		filterSet[f] = true
	}

	rep := pfseam.Report{
		ProviderBay: providerBay,
		Ref:         ref,
		AllPassed:   true,
	}

	for _, bay := range bays {
		if bay.Status != "active" || bay.ID == providerBay {
			continue
		}
		if len(filterSet) > 0 && !filterSet[bay.ID] {
			continue
		}
		lm, err := r.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML))
		if err != nil {
			continue
		}
		depends := false
		for _, d := range lm.Manifest.Deps {
			if d.Bay == providerBay {
				depends = true
				break
			}
		}
		if !depends {
			continue
		}

		rep.Total++
		start := time.Now()
		run, runErr := r.engine.Enqueue(engseam.EnqueueRequest{
			BayID:       bay.ID,
			TriggerType: "preflight",
			InitiatorID: "svc_preflight",
			Inputs: map[string]any{
				"preflight_provider": providerBay,
				"preflight_ref":      ref,
				"payload":            payload,
			},
			Preflight: true, // N12: zero secrets, stops before land/release/deploy/rollback!
		})
		dur := time.Since(start).Milliseconds()
		dr := pfseam.DependentResult{
			BayID:      bay.ID,
			RunID:      run.ID,
			DurationMs: dur,
		}
		if runErr == nil && run.Status == "completed" {
			dr.Status = "passed"
			rep.Passed++
		} else {
			dr.Status = "failed"
			rep.Failed++
			rep.AllPassed = false
			if runErr != nil {
				dr.Error = runErr.Error()
			} else {
				dr.Error = run.CancelReason
			}
		}
		rep.Results = append(rep.Results, dr)
	}
	rep.Summary = fmt.Sprintf("%d of %d dependents pass", rep.Passed, rep.Total)
	return rep, nil
}
