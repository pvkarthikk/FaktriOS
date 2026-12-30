package cmdplan

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/whenexpr"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	gseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	iseam "github.com/pvkarthikk/FaktriOS/internal/seams/impact"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	"github.com/spf13/cobra"
)

const zeroDependentsNotice = "0 dependent bays found in the checked-out manifests. In multi-repo setups, --ci mode only sees manifests present in the workspace; check out dependent repositories (matched by --manifests) so their contracts are checked (T2)."

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-plan" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(gseam.ServiceKey),
		cordis.Require(iseam.ServiceKey),
		cordis.Optional(cseam.ServiceKey),
		cordis.Optional(schemaseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	ldr, err := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	if err != nil {
		return err
	}
	gs, err := cordis.MustUse[gseam.Service](ctx, gseam.ServiceKey)
	if err != nil {
		return err
	}
	fmtSvc, err := cordis.MustUse[iseam.Service](ctx, iseam.ServiceKey)
	if err != nil {
		return err
	}
	var event, payloadFile, manifestsGlob, format string
	var ci, countsOnly bool

	cmd := &cobra.Command{
		Use:   "plan <bay-id>",
		Short: "Preview downstream cascade impacted by a bay event (read-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			_ = ci
			creg, _ := cordis.Use[cseam.Registry](ctx, cseam.ServiceKey)
			schemas, _ := cordis.Use[schemaseam.Registry](ctx, schemaseam.ServiceKey)
			bayID := args[0]
			paths, err := gs.ExpandGlob(manifestsGlob)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			if len(paths) == 0 {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("no manifests matched pattern %q", manifestsGlob))
			}
			var loaded []*mseam.LoadedManifest
			for _, p := range paths {
				lm, err := ldr.LoadFile(p)
				if err != nil {
					return exitcode.Wrap(exitcode.Manifest, err)
				}
				loaded = append(loaded, lm)
			}
			g, err := gs.Build(loaded)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			if _, err := gs.TopoSort(g); err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			node, ok := g.Nodes[bayID]
			if !ok {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("bay %q not found in manifests matching %q", bayID, manifestsGlob))
			}

			// P0.11: Parse optional --payload JSON and validate against provider output schema.
			var payloadObj map[string]any
			hasPayload := strings.TrimSpace(payloadFile) != ""
			if hasPayload {
				raw, err := os.ReadFile(payloadFile)
				if err != nil {
					return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("read --payload file %q: %w", payloadFile, err))
				}
				if err := json.Unmarshal(raw, &payloadObj); err != nil || payloadObj == nil {
					return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("--payload file %q must contain a valid JSON object: %w", payloadFile, err))
				}
			}

			plan := gs.PlanCascade(g, bayID, event)
			co := countsOnly || (node.Manifest.Manifest.Bay.ImpactComment != nil && node.Manifest.Manifest.Bay.ImpactComment.Visibility == "counts-only")
			rep := iseam.Report{
				Provider:     bayID,
				Event:        plan.Event,
				CountsOnly:   co,
				ContractDiff: cseam.DiffReport{Compatible: true},
			}

			if hasPayload && schemas != nil {
				if outDef, ok := node.Manifest.Manifest.Outputs[plan.Event]; ok && outDef.Schema != nil {
					for _, f := range schemas.ValidateSchema(outDef.Schema, payloadObj) {
						rep.ContractDiff.Compatible = false
						rep.ContractDiff.Breaking = append(rep.ContractDiff.Breaking, cseam.Change{
							Kind:     "provider_payload_schema_mismatch",
							Severity: "breaking",
							Location: f.Path,
							Message:  fmt.Sprintf("payload violates %s outputs.%s.schema: %s", bayID, plan.Event, f.Message),
						})
					}
				}
			}

			filteredOut := map[string]bool{}
			for _, step := range plan.Steps {
				st := iseam.DependentStatus{
					BayID:            step.BayID,
					Alias:            step.Alias,
					Event:            step.Event,
					Mode:             step.Mode,
					Status:           "ok",
					RequiresApproval: step.RequiresApproval,
				}
				if step.Depth > 1 && filteredOut[step.From] {
					st.Status = "filtered_out"
					st.RequiresApproval = false
					filteredOut[step.BayID] = true
					rep.Dependents = append(rep.Dependents, st)
					continue
				}

				fromNode := g.Nodes[step.From]
				depNode := g.Nodes[step.BayID]
				if fromNode != nil && depNode != nil {
					for _, dep := range depNode.Manifest.Manifest.Deps {
						if dep.Bay != step.From || dep.Alias != step.Alias {
							continue
						}
						st.Mode = dep.EffectiveMode(step.Event)
						st.RequiresApproval = st.Mode == "approve"
						if creg != nil {
							for _, ch := range creg.CheckConsumer(&fromNode.Manifest.Manifest, dep, step.BayID, step.Event) {
								st.Issues = append(st.Issues, ch.Message)
								rep.ContractDiff.Compatible = false
								rep.ContractDiff.Breaking = append(rep.ContractDiff.Breaking, ch)
							}
						}
						if hasPayload && step.From == bayID {
							// 1. Validate consumer input_schema against actual payload.
							if schemas != nil {
								if sm, ok := dep.EffectiveInputSchema(step.Event).(map[string]any); ok && len(sm) > 0 {
									findings := schemas.ValidateSchema(sm, payloadObj)
									if len(findings) > 0 {
										st.Status = "schema_mismatch"
										st.RequiresApproval = false
										rep.ContractDiff.Compatible = false
										for _, f := range findings {
											msg := fmt.Sprintf("input_schema mismatch at %s: %s", f.Path, f.Message)
											st.Issues = append(st.Issues, msg)
											rep.ContractDiff.Breaking = append(rep.ContractDiff.Breaking, cseam.Change{
												Kind:     "consumer_payload_schema_mismatch",
												Severity: "breaking",
												Location: step.BayID + "." + f.Path,
												Message:  msg,
											})
										}
									}
								}
							}
							// 2. Evaluate consumer `when` condition against actual payload.
							if when := dep.EffectiveWhen(step.Event); when != "" && st.Status != "schema_mismatch" {
								root := map[string]any{
									"event":   step.Event,
									"source":  map[string]any{"bay_id": step.From},
									"payload": payloadObj,
								}
								for k, v := range payloadObj {
									if _, exists := root[k]; !exists {
										root[k] = v
									}
								}
								okWhen, err := whenexpr.Eval(when, map[string]any{
									"event":         step.Event,
									"run.event":     step.Event,
									"trigger.event": step.Event,
									"source.bay_id": step.From,
									"payload":       payloadObj,
									"$":             root,
								})
								if err != nil || !okWhen {
									st.Status = "filtered_out"
									st.RequiresApproval = false
									filteredOut[step.BayID] = true
								}
							}
							// 3. Verify mapped JSONPaths resolve against the full envelope (payload + metadata).
							if st.Status != "filtered_out" {
								synthEnv := hoseam.Envelope{
									EnvelopeVersion: "faktri.handoff/v1",
									Event:           step.Event,
									Source:          hoseam.Source{FactoryID: "local-factory", BayID: step.From},
									Payload:         payloadObj,
								}
								for target, expr := range dep.EffectiveMap(step.Event) {
									p := strings.TrimSpace(expr)
									if !strings.HasPrefix(p, "$.") {
										continue
									}
									if _, found := hoseam.ResolveEnvelopePath(p, synthEnv); !found {
										msg := fmt.Sprintf("map %q references missing envelope field %q", target, expr)
										st.Issues = append(st.Issues, msg)
										rep.ContractDiff.Compatible = false
										rep.ContractDiff.Breaking = append(rep.ContractDiff.Breaking, cseam.Change{
											Kind:     "consumer_map_missing_field",
											Severity: "breaking",
											Location: fmt.Sprintf("%s.deps.%s.map.%s", step.BayID, step.Alias, target),
											Message:  msg,
										})
									}
								}
							}
						}
					}
				}
				if st.Status == "ok" && len(st.Issues) > 0 {
					st.Status = "breaking"
				}
				rep.Dependents = append(rep.Dependents, st)
			}
			if len(plan.Steps) == 0 {
				rep.Notice = zeroDependentsNotice
			}
			rep.Finalize()
			outFmt := strings.ToLower(strings.TrimSpace(format))
			if reg.Flags().JSONOut {
				outFmt = "json"
			}
			out, err := fmtSvc.Format(rep, outFmt)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			fmt.Fprint(c.OutOrStdout(), out)
			if !rep.ContractDiff.Compatible || rep.BreakingCount > 0 {
				return exitcode.Wrap(exitcode.Contract, fmt.Errorf("cascade plan detected incompatible payload or contract issues"))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&event, "event", "release", "Event to simulate (release or deploy)")
	cmd.Flags().StringVar(&payloadFile, "payload", "", "Optional payload JSON file to evaluate schemas, when conditions, and mappings")
	cmd.Flags().BoolVar(&ci, "ci", false, "Run statelessly in CI mode")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&countsOnly, "counts-only", false, "Emit only aggregate counts without naming dependent bays (T5)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format: text, json, github-pr-comment, or gitlab-mr")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
