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
			_ = ci
			providerID := ""
			if len(args) == 1 {
				providerID = args[0]
			}
			rep, err := buildReport(ldr, gs, creg, providerID, event, against, spec, manifestsGlob, countsOnly, strict)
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

func buildReport(ldr mseam.Loader, gs gseam.Service, creg cseam.Registry, providerID, event, against, candidateSpec, manifestsGlob string, countsOnlyFlag, strict bool) (iseam.Report, error) {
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

	// P0.10: When no bay-id is specified, evaluate ALL bays declaring outputs.<event> (never stop at the first).
	var targetProviders []string
	if providerID != "" {
		if _, ok := g.Nodes[providerID]; !ok {
			return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("bay %q not found in manifests matching %q", providerID, manifestsGlob))
		}
		targetProviders = []string{providerID}
	} else {
		for _, id := range g.NodeOrder {
			if _, ok := g.Nodes[id].Manifest.Manifest.Outputs[event]; ok {
				targetProviders = append(targetProviders, id)
			}
		}
		if len(targetProviders) == 0 && len(g.NodeOrder) > 0 {
			targetProviders = []string{g.NodeOrder[0]}
		}
	}

	label := strings.Join(targetProviders, ",")
	if len(targetProviders) == 1 {
		label = targetProviders[0]
	}
	countsOnly := countsOnlyFlag
	for _, pid := range targetProviders {
		if ic := g.Nodes[pid].Manifest.Manifest.Bay.ImpactComment; ic != nil && ic.Visibility == "counts-only" {
			countsOnly = true
		}
	}

	rep := iseam.Report{
		Provider:     label,
		Event:        event,
		CountsOnly:   countsOnly,
		ContractDiff: cseam.DiffReport{Compatible: true},
	}

	for _, pid := range targetProviders {
		provider := g.Nodes[pid].Manifest
		providerCompat := true
		if outDef, hasOut := provider.Manifest.Outputs[event]; hasOut && outDef.Adapter != nil {
			adp, found := creg.Get(outDef.Adapter.Kind)
			if !found {
				return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("no contract adapter plugin registered for kind %q (available: %v)", outDef.Adapter.Kind, creg.Kinds()))
			}
			if err := mseam.CheckContainedPath(provider.Dir, outDef.Adapter.Spec); err != nil {
				return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("adapter.spec invalid: %w", err))
			}
			candPath := filepath.Join(provider.Dir, filepath.FromSlash(outDef.Adapter.Spec))
			if candidateSpec != "" && len(targetProviders) == 1 {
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
				rep.ContractDiff.Breaking = append(rep.ContractDiff.Breaking, diff.Breaking...)
				rep.ContractDiff.Additive = append(rep.ContractDiff.Additive, diff.Additive...)
				if !diff.Compatible {
					providerCompat = false
					rep.ContractDiff.Compatible = false
				}
			} else {
				diff, err := adp.DiffGitRef(provider.Dir, against, outDef.Adapter.Spec, candPath)
				if err != nil {
					return iseam.Report{}, exitcode.Wrap(exitcode.Manifest, err)
				}
				rep.ContractDiff.Breaking = append(rep.ContractDiff.Breaking, diff.Breaking...)
				rep.ContractDiff.Additive = append(rep.ContractDiff.Additive, diff.Additive...)
				if !diff.Compatible {
					providerCompat = false
					rep.ContractDiff.Compatible = false
				}
			}
		}

		// In strict mode (default or --strict), also enforce consumer compatibility across every edge.
		isStrict := strict
		if outDef, hasOut := provider.Manifest.Outputs[event]; hasOut && outDef.Adapter != nil && outDef.Adapter.CompatMode == "strict" {
			isStrict = true
		}

		edges := g.DependentsOf(pid, event)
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
				if dep.Bay != pid || dep.Alias != e.Alias {
					continue
				}
				status.Mode = dep.EffectiveMode(event)
				status.RequiresApproval = status.Mode == "approve"
				for _, ch := range creg.CheckConsumer(&provider.Manifest, dep, e.To, event) {
					status.Issues = append(status.Issues, ch.Message)
					if isStrict {
						rep.ContractDiff.Breaking = append(rep.ContractDiff.Breaking, ch)
						rep.ContractDiff.Compatible = false
					}
				}
			}
			if len(status.Issues) > 0 || !providerCompat {
				status.Status = "breaking"
			}
			rep.Dependents = append(rep.Dependents, status)
		}
	}
	if len(rep.Dependents) == 0 {
		rep.Notice = zeroDependentsNotice
	}
	return rep, nil
}
