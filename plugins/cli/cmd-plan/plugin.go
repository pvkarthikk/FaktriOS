package cmdplan

import (
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	gseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	iseam "github.com/pvkarthikk/FaktriOS/internal/seams/impact"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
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

	var event, payload, manifestsGlob, format string
	var ci, countsOnly bool

	cmd := &cobra.Command{
		Use:   "plan <bay-id>",
		Short: "Preview downstream cascade impacted by a bay event (read-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			_ = payload
			_ = ci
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
			plan := gs.PlanCascade(g, bayID, event)
			co := countsOnly || (node.Manifest.Manifest.Bay.ImpactComment != nil && node.Manifest.Manifest.Bay.ImpactComment.Visibility == "counts-only")
			rep := iseam.Report{
				Provider:     bayID,
				Event:        plan.Event,
				CountsOnly:   co,
				ContractDiff: cseam.DiffReport{Compatible: true},
			}
			for _, step := range plan.Steps {
				rep.Dependents = append(rep.Dependents, iseam.DependentStatus{
					BayID:            step.BayID,
					Alias:            step.Alias,
					Event:            step.Event,
					Mode:             step.Mode,
					Status:           "ok",
					RequiresApproval: step.RequiresApproval,
				})
			}
			if len(plan.Steps) == 0 {
				rep.Notice = zeroDependentsNotice
			}
			outFmt := strings.ToLower(strings.TrimSpace(format))
			if reg.Flags().JSONOut {
				outFmt = "json"
			}
			out, err := fmtSvc.Format(rep, outFmt)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			fmt.Fprint(c.OutOrStdout(), out)
			return nil
		},
	}
	cmd.Flags().StringVar(&event, "event", "release", "Event to simulate (release or deploy)")
	cmd.Flags().StringVar(&payload, "payload", "", "Optional payload JSON file (daemon mode in Phase 4)")
	cmd.Flags().BoolVar(&ci, "ci", false, "Run statelessly in CI mode")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&countsOnly, "counts-only", false, "Emit only aggregate counts without naming dependent bays (T5)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format: text, json, github-pr-comment, or gitlab-mr")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
