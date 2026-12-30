// Package cmdsimulate registers `faktri simulate-handoff` (N12 zero-secret dry-run, P1.15 input/when/map validation).
package cmdsimulate

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	"github.com/pvkarthikk/FaktriOS/internal/whenexpr"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-simulate" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Optional(policyseam.ServiceKey),
		cordis.Optional(mseam.LoaderKey),
		cordis.Optional(schemaseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	var fromBay, event, payloadFile string
	cmd := &cobra.Command{
		Use:   "simulate-handoff <target-bay>",
		Short: "Simulate a handoff into a dependent bay with zero secrets, stopping before land/release/deploy (N12)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			targetBay := args[0]
			if event == "" {
				event = "release"
			}
			payload := map[string]any{}
			if payloadFile != "" {
				b, err := os.ReadFile(payloadFile)
				if err != nil {
					return err
				}
				if err := json.Unmarshal(b, &payload); err != nil || payload == nil {
					return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("payload file %q must contain a valid JSON object: %w", payloadFile, err))
				}
			}

			inputs := map[string]any{
				"simulated_from": fromBay,
				"event":          event,
				"payload":        payload,
			}

			// P1.15: Validate simulated payload against target bay's input_schema, evaluate when, and apply map.
			pol, hasPol := cordis.Use[policyseam.Service](ctx, policyseam.ServiceKey)
			ldr, hasLdr := cordis.Use[mseam.Loader](ctx, mseam.LoaderKey)
			schemas, _ := cordis.Use[schemaseam.Registry](ctx, schemaseam.ServiceKey)
			if hasPol && hasLdr && fromBay != "" {
				if br, err := pol.GetBay(targetBay); err == nil && br != nil {
					if lm, err := ldr.LoadBytes(br.ManifestPath, []byte(br.ManifestYAML)); err == nil {
						for _, dep := range lm.Manifest.Deps {
							if dep.Bay != fromBay && dep.Alias != fromBay {
								continue
							}
							if schemas != nil {
								if sm, ok := dep.EffectiveInputSchema(event).(map[string]any); ok && len(sm) > 0 {
									if findings := schemas.ValidateSchema(sm, payload); len(findings) > 0 {
										return exitcode.Wrap(exitcode.Contract, fmt.Errorf("simulated payload violates %s input_schema at %s: %s", targetBay, findings[0].Path, findings[0].Message))
									}
								}
							}
							if when := dep.EffectiveWhen(event); when != "" {
								root := map[string]any{"event": event, "source": map[string]any{"bay_id": fromBay}, "payload": payload}
								for k, v := range payload {
									if _, exists := root[k]; !exists {
										root[k] = v
									}
								}
								okWhen, wErr := whenexpr.Eval(when, map[string]any{
									"event":         event,
									"run.event":     event,
									"trigger.event": event,
									"source.bay_id": fromBay,
									"payload":       payload,
									"$":             root,
								})
								if wErr != nil {
									return exitcode.Wrap(exitcode.Contract, fmt.Errorf("invalid when expression %q: %w", when, wErr))
								}
								if !okWhen {
									out := map[string]any{"bay_id": targetBay, "from": fromBay, "event": event, "status": "filtered_out"}
									if reg.Flags().JSONOut {
										b, _ := json.MarshalIndent(out, "", "  ")
										fmt.Fprintln(c.OutOrStdout(), string(b))
									} else {
										fmt.Fprintf(c.OutOrStdout(), "Simulated handoff %s -> %s (%s): filtered_out (when=%q)\n", fromBay, targetBay, event, when)
									}
									return nil
								}
							}
							synthEnv := hoseam.Envelope{
								EnvelopeVersion: "faktri.handoff/v1",
								Event:           event,
								Source:          hoseam.Source{FactoryID: "local-factory", BayID: fromBay},
								Payload:         payload,
							}
							for k, expr := range dep.EffectiveMap(event) {
								val, found := hoseam.ResolveEnvelopePath(expr, synthEnv)
								if !found {
									return exitcode.Wrap(exitcode.Contract, fmt.Errorf("simulated payload missing mapped field %q (%s)", k, expr))
								}
								inputs[k] = val
							}
							break
						}
					}
				}
			}

			run, err := eng.Enqueue(engseam.EnqueueRequest{
				BayID:       targetBay,
				TriggerType: "simulate",
				InitiatorID: "svc_simulate",
				Inputs:      inputs,
				Simulate:    true,
			})
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(run, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
			} else {
				fmt.Fprintf(c.OutOrStdout(), "Simulated run %s on %s -> status=%s\n", run.ID, run.BayID, run.Status)
				for _, st := range run.Stages {
					fmt.Fprintf(c.OutOrStdout(), "  - %s (%s): %s\n", st.StageID, st.Role, st.Status)
				}
			}
			return err
		},
	}
	cmd.Flags().StringVar(&fromBay, "from", "", "Simulated provider bay ID")
	cmd.Flags().StringVar(&event, "event", "release", "Simulated event name (release, deploy, withdraw)")
	cmd.Flags().StringVar(&payloadFile, "payload", "", "Path to JSON payload file")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
