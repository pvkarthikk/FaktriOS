package cmdcontracts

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

func (plugin) Name() string { return "cli/cmd-contracts" }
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

	var strict, ci, countsOnly bool
	var against, spec, event, manifestsGlob, format string

	cmd := &cobra.Command{
		Use:   "check-contracts [bay-id]",
		Short: "Check contract adapter and provider-to-consumer compatibility offline",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			_ = strict
			_ = ci
			providerID := ""
			if len(args) == 1 {
				providerID = args[0]
			}
			rep, err := buildReport(ldr, gs, creg, providerID, event, against, spec, manifestsGlob, countsOnly)
			if err != nil {
				return err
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
			rep.Finalize()
			if !rep.ContractDiff.Compatible || rep.BreakingCount > 0 {
				return exitcode.Wrap(exitcode.Contract, fmt.Errorf("breaking contract changes detected"))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "Enable strict compatibility mode")
	cmd.Flags().StringVar(&against, "against", "", "Base contract spec file or Git ref to compare against")
	cmd.Flags().StringVar(&spec, "spec", "", "Override candidate contract spec file path")
	cmd.Flags().StringVar(&event, "event", "release", "Output event to check (release or deploy)")
	cmd.Flags().BoolVar(&ci, "ci", false, "Run statelessly in CI mode")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&countsOnly, "counts-only", false, "Emit only aggregate counts without naming dependent bays (T5)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format: text, github-pr-comment, gitlab-mr, json, or sarif")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}

func buildReport(ldr mseam.Loader, gs gseam.Service, creg cseam.Registry, providerID, event, against, candidateSpec, manifestsGlob string, countsOnlyFlag bool) (iseam.Report, error) {
	paths, err := gs.ExpandGlob(manifestsGlob)
	if err != nil {
		return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
	}
	if len(paths) == 0 {
		return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("no manifests matched pattern %q", manifestsGlob))
	}
	var loaded []*mseam.LoadedManifest
	for _, p := range paths {
		lm, err := ldr.LoadFile(p)
		if err != nil {
			return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
		}
		loaded = append(loaded, lm)
	}
	g, err := gs.Build(loaded)
	if err != nil {
		return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
	}
	if _, err := gs.TopoSort(g); err != nil {
		return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
	}
	if providerID == "" {
		for _, id := range g.NodeOrder {
			if _, ok := g.Nodes[id].Manifest.Manifest.Outputs[event]; ok {
				providerID = id
				break
			}
		}
		if providerID == "" && len(g.NodeOrder) > 0 {
			providerID = g.NodeOrder[0]
		}
	}
	node, ok := g.Nodes[providerID]
	if !ok {
		return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("bay %q not found in manifests matching %q", providerID, manifestsGlob))
	}
	provider := node.Manifest
	countsOnly := countsOnlyFlag || (provider.Manifest.Bay.ImpactComment != nil && provider.Manifest.Bay.ImpactComment.Visibility == "counts-only")

	rep := iseam.Report{
		Provider:     providerID,
		Event:        event,
		CountsOnly:   countsOnly,
		ContractDiff: cseam.DiffReport{Compatible: true},
	}

	if outDef, hasOut := provider.Manifest.Outputs[event]; hasOut && outDef.Adapter != nil {
		adp, found := creg.Get(outDef.Adapter.Kind)
		if !found {
			return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("no contract adapter plugin registered for kind %q (available: %v)", outDef.Adapter.Kind, creg.Kinds()))
		}
		if err := mseam.CheckContainedPath(provider.Dir, outDef.Adapter.Spec); err != nil {
			return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("adapter.spec invalid: %w", err))
		}
		candPath := filepath.Join(provider.Dir, filepath.FromSlash(outDef.Adapter.Spec))
		if candidateSpec != "" {
			candPath = candidateSpec
		}
		if against == "" {
			if err := adp.ValidateFile(candPath); err != nil {
				return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
			}
		} else if info, statErr := os.Stat(against); statErr == nil && !info.IsDir() {
			diff, err := adp.DiffFiles(against, candPath)
			if err != nil {
				return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
			}
			rep.ContractDiff = diff
		} else {
			diff, err := adp.DiffGitRef(provider.Dir, against, outDef.Adapter.Spec, candPath)
			if err != nil {
				return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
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
		status := iseam.DependentStatus{
			BayID:            e.To,
			Alias:            e.Alias,
			Event:            event,
			Mode:             e.Mode,
			Status:           "ok",
			RequiresApproval: e.Mode == "approve",
		}
		for _, dep := range depNode.Manifest.Manifest.Deps {
			if dep.Bay != providerID || dep.Alias != e.Alias {
				continue
			}
			status.Mode = dep.EffectiveMode(event)
			status.RequiresApproval = status.Mode == "approve"
			for _, ch := range creg.CheckConsumer(&provider.Manifest, dep, e.To, event) {
				status.Issues = append(status.Issues, ch.Message)
			}
		}
		if len(status.Issues) > 0 || !rep.ContractDiff.Compatible {
			status.Status = "breaking"
		}
		rep.Dependents = append(rep.Dependents, status)
	}
	return rep, nil
}
