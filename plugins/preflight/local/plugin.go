// Package preflightlocal implements the preflight.runner Cordis plugin (G3, N12).
package preflightlocal

import (
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	"github.com/pvkarthikk/FaktriOS/internal/whenexpr"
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
		cordis.Optional(schemaseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	_, err := ctx.Provide(pfseam.ServiceKey, &runner{ctx: ctx, policy: pol, loader: ldr, engine: eng})
	return err
}

type runner struct {
	ctx    *cordis.Context
	policy policyseam.Service
	loader mseam.Loader
	engine engseam.Scheduler
}

func (r *runner) Run(providerBay, ref string, payload map[string]any, dependentFilter []string) (pfseam.Report, error) {
	bays, err := r.policy.ListBays()
	if err != nil {
		return pfseam.Report{}, err
	}
	schemas, _ := cordis.Use[schemaseam.Registry](r.ctx, schemaseam.ServiceKey)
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
		var matchedDep *mseam.Dependency
		for i := range lm.Manifest.Deps {
			if lm.Manifest.Deps[i].Bay == providerBay {
				matchedDep = &lm.Manifest.Deps[i]
				break
			}
		}
		if matchedDep == nil {
			continue
		}

		// P1.15: Validate consumer input_schema, evaluate when, and apply mappings when payload is provided.
		inputs := map[string]any{
			"preflight_provider": providerBay,
			"preflight_ref":      ref,
			"event":              "release",
			"payload":            payload,
		}
		if payload != nil {
			if schemas != nil {
				if sm, ok := matchedDep.EffectiveInputSchema("release").(map[string]any); ok && len(sm) > 0 {
					if findings := schemas.ValidateSchema(sm, payload); len(findings) > 0 {
						rep.Total++
						rep.Failed++
						rep.AllPassed = false
						rep.Results = append(rep.Results, pfseam.DependentResult{
							BayID:  bay.ID,
							Status: "failed",
							Error:  fmt.Sprintf("schema_mismatch at %s: %s", findings[0].Path, findings[0].Message),
						})
						continue
					}
				}
			}
			if when := matchedDep.EffectiveWhen("release"); when != "" {
				root := map[string]any{"event": "release", "source": map[string]any{"bay_id": providerBay}, "payload": payload}
				for k, v := range payload {
					if _, exists := root[k]; !exists {
						root[k] = v
					}
				}
				okWhen, wErr := whenexpr.Eval(when, map[string]any{"event": "release", "source.bay_id": providerBay, "payload": payload, "$": root})
				if wErr != nil || !okWhen {
					continue
				}
			}
			mapErr := ""
			synthEnv := hoseam.Envelope{
				EnvelopeVersion: "faktri.handoff/v1",
				Event:           "release",
				Source:          hoseam.Source{FactoryID: "local-factory", BayID: providerBay},
				Payload:         payload,
			}
			for k, expr := range matchedDep.EffectiveMap("release") {
				val, found := hoseam.ResolveEnvelopePath(expr, synthEnv)
				if !found {
					mapErr = fmt.Sprintf("missing mapped field %q (%s)", k, expr)
					break
				}
				inputs[k] = val
			}
			if mapErr != "" {
				rep.Total++
				rep.Failed++
				rep.AllPassed = false
				rep.Results = append(rep.Results, pfseam.DependentResult{BayID: bay.ID, Status: "failed", Error: mapErr})
				continue
			}
		}

		rep.Total++
		start := time.Now()
		run, runErr := r.engine.Enqueue(engseam.EnqueueRequest{
			BayID:       bay.ID,
			TriggerType: "preflight",
			InitiatorID: "svc_preflight",
			Inputs:      inputs,
			Preflight:   true, // N12: zero secrets, stops before land/release/deploy/rollback!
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
