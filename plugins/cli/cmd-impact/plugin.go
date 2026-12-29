package cmdimpact

import (
	"fmt"
	"os"
	"path/filepath"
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

func (plugin) Name() string { return "cli/cmd-impact" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(gseam.ServiceKey),
		cordis.Require(cseam.ServiceKey),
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
	creg, err := cordis.MustUse[cseam.Registry](ctx, cseam.ServiceKey)
	if err != nil {
		return err
	}
	fmtSvc, err := cordis.MustUse[iseam.Service](ctx, iseam.ServiceKey)
	if err != nil {
		return err
	}

	var against, spec, event, manifestsGlob, format string
	var countsOnly bool

	cmd := &cobra.Command{
		Use:   "impact <bay-id>",
		Short: "Generate a deterministic PR/MR dependents-impact report (G8, T5)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			providerID := args[0]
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
			node, ok := g.Nodes[providerID]
			if !ok {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("bay %q not found in manifests matching %q", providerID, manifestsGlob))
			}
			provider := node.Manifest
			co := countsOnly || (provider.Manifest.Bay.ImpactComment != nil && provider.Manifest.Bay.ImpactComment.Visibility == "counts-only")

			rep := iseam.Report{
				Provider:     providerID,
				Event:        event,
				CountsOnly:   co,
				ContractDiff: cseam.DiffReport{Compatible: true},
			}
			if outDef, hasOut := provider.Manifest.Outputs[event]; hasOut && outDef.Adapter != nil && against != "" {
				adp, found := creg.Get(outDef.Adapter.Kind)
				if !found {
					return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("no contract adapter plugin registered for kind %q", outDef.Adapter.Kind))
				}
				if err := mseam.CheckContainedPath(provider.Dir, outDef.Adapter.Spec); err != nil {
					return exitcode.Wrap(exitcode.Manifest, err)
				}
				candPath := filepath.Join(provider.Dir, filepath.FromSlash(outDef.Adapter.Spec))
				if spec != "" {
					candPath = spec
				}
				if info, statErr := os.Stat(against); statErr == nil && !info.IsDir() {
					diff, err := adp.DiffFiles(against, candPath)
					if err != nil {
						return exitcode.Wrap(exitcode.Manifest, err)
					}
					rep.ContractDiff = diff
				} else {
					diff, err := adp.DiffGitRef(provider.Dir, against, outDef.Adapter.Spec, candPath)
					if err != nil {
						return exitcode.Wrap(exitcode.Manifest, err)
					}
					rep.ContractDiff = diff
				}
			}
			edges := g.DependentsOf(providerID, event)
			if len(edges) == 0 {
				rep.Notice = zeroDependentsNotice
			}
			for _, e := range edges {
				depNode := g.Nodes[e.To]
				st := iseam.DependentStatus{BayID: e.To, Alias: e.Alias, Event: event, Mode: e.Mode, Status: "ok", RequiresApproval: e.Mode == "approve"}
				for _, dep := range depNode.Manifest.Manifest.Deps {
					if dep.Bay == providerID && dep.Alias == e.Alias {
						st.Mode = dep.EffectiveMode(event)
						st.RequiresApproval = st.Mode == "approve"
						for _, ch := range creg.CheckConsumer(&provider.Manifest, dep, e.To, event) {
							st.Issues = append(st.Issues, ch.Message)
						}
					}
				}
				if len(st.Issues) > 0 || !rep.ContractDiff.Compatible {
					st.Status = "breaking"
				}
				rep.Dependents = append(rep.Dependents, st)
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

	cmd.Flags().StringVar(&against, "against", "", "Base contract spec file or Git ref to compare against")
	cmd.Flags().StringVar(&spec, "spec", "", "Override candidate contract spec file path")
	cmd.Flags().StringVar(&event, "event", "release", "Output event to evaluate (release or deploy)")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&countsOnly, "counts-only", false, "Emit only aggregate counts without naming dependent bays (T5)")
	cmd.Flags().StringVar(&format, "format", "github-pr-comment", "Output format: github-pr-comment, gitlab-mr, json, or text")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
