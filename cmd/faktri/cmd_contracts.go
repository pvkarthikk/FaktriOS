package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/contract/openapi"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/graph"
	"github.com/pvkarthikk/FaktriOS/internal/impact"
	"github.com/pvkarthikk/FaktriOS/internal/manifest"
	"github.com/spf13/cobra"
)

func buildImpactReport(providerID, event, against, candidateSpec string, manifestsGlob string, countsOnlyFlag bool) (impact.Report, error) {
	loaded, err := loadManifestsFromGlob(manifestsGlob)
	if err != nil {
		return impact.Report{}, err
	}
	g, err := graph.Build(loaded)
	if err != nil {
		return impact.Report{}, exitcode.Wrap(exitcode.Manifest, err)
	}
	if _, err := graph.TopoSort(g); err != nil {
		return impact.Report{}, exitcode.Wrap(exitcode.Manifest, err)
	}

	if providerID == "" {
		// Default to the first provider bay with outputs (deterministically sorted).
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
		return impact.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("bay %q not found in manifests matching %q", providerID, manifestsGlob))
	}
	provider := node.Manifest
	countsOnly := isCountsOnly(countsOnlyFlag, provider)

	rep := impact.Report{
		Provider:     providerID,
		Event:        event,
		CountsOnly:   countsOnly,
		ContractDiff: openapi.DiffReport{Compatible: true},
	}

	// OpenAPI contract diff (P2, kin-openapi offline).
	if outDef, hasOut := provider.Manifest.Outputs[event]; hasOut && outDef.Adapter != nil && outDef.Adapter.Kind == "openapi" {
		if err := manifest.CheckContainedPath(provider.Dir, outDef.Adapter.Spec); err != nil {
			return impact.Report{}, exitcode.Wrap(exitcode.Manifest, fmt.Errorf("adapter.spec invalid: %w", err))
		}
		candPath := filepath.Join(provider.Dir, filepath.FromSlash(outDef.Adapter.Spec))
		if candidateSpec != "" {
			candPath = candidateSpec
		}
		candDoc, err := openapi.LoadFile(candPath)
		if err != nil {
			return impact.Report{}, exitcode.Wrap(exitcode.Manifest, err)
		}

		if against != "" {
			var baseDocPath = against
			if info, statErr := os.Stat(against); statErr == nil && !info.IsDir() {
				baseDoc, err := openapi.LoadFile(baseDocPath)
				if err != nil {
					return impact.Report{}, exitcode.Wrap(exitcode.Manifest, err)
				}
				rep.ContractDiff = openapi.Diff(baseDoc, candDoc)
			} else {
				baseDoc, err := openapi.LoadFromGitRef(provider.Dir, against, outDef.Adapter.Spec)
				if err != nil {
					return impact.Report{}, exitcode.Wrap(exitcode.Manifest, err)
				}
				rep.ContractDiff = openapi.Diff(baseDoc, candDoc)
			}
		}
	} else if candidateSpec != "" && against != "" {
		baseDoc, err := openapi.LoadFile(against)
		if err != nil {
			return impact.Report{}, exitcode.Wrap(exitcode.Manifest, err)
		}
		candDoc, err := openapi.LoadFile(candidateSpec)
		if err != nil {
			return impact.Report{}, exitcode.Wrap(exitcode.Manifest, err)
		}
		rep.ContractDiff = openapi.Diff(baseDoc, candDoc)
	}

	// Consumer schema & map checks across dependents in checked-out manifests.
	edges := g.DependentsOf(providerID, event)
	if len(edges) == 0 {
		rep.Notice = zeroDependentsNotice
	}
	for _, e := range edges {
		depNode := g.Nodes[e.To]
		status := impact.DependentStatus{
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
			changes := openapi.CheckConsumerCompatibility(&provider.Manifest, dep, e.To, event)
			for _, c := range changes {
				status.Issues = append(status.Issues, c.Message)
			}
		}
		if len(status.Issues) > 0 || !rep.ContractDiff.Compatible {
			status.Status = "breaking"
		}
		rep.Dependents = append(rep.Dependents, status)
	}
	return rep, nil
}

func newCheckContractsCmd(gf *globalFlags) *cobra.Command {
	var strict bool
	var against string
	var spec string
	var event string
	var ci bool
	var manifestsGlob string
	var countsOnly bool
	var format string

	cmd := &cobra.Command{
		Use:   "check-contracts [bay-id]",
		Short: "Check OpenAPI and provider-to-consumer contract compatibility offline",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = strict
			_ = ci
			providerID := ""
			if len(args) == 1 {
				providerID = args[0]
			}
			rep, err := buildImpactReport(providerID, event, against, spec, manifestsGlob, countsOnly)
			if err != nil {
				return err
			}

			outFmt := strings.ToLower(strings.TrimSpace(format))
			if gf.jsonOut {
				outFmt = "json"
			}
			out, err := impact.Format(rep, outFmt)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			fmt.Fprint(cmd.OutOrStdout(), out)

			rep.Finalize()
			if !rep.ContractDiff.Compatible || rep.BreakingCount > 0 {
				return exitcode.Wrap(exitcode.Contract, fmt.Errorf("breaking contract changes detected"))
			}
			return nil
		},
	}

	cmd.Flags().BoolVar(&strict, "strict", false, "Enable strict compatibility mode")
	cmd.Flags().StringVar(&against, "against", "", "Base OpenAPI spec file or Git ref to compare against")
	cmd.Flags().StringVar(&spec, "spec", "", "Override candidate OpenAPI spec file path")
	cmd.Flags().StringVar(&event, "event", "release", "Output event to check (release or deploy)")
	cmd.Flags().BoolVar(&ci, "ci", false, "Run statelessly in CI mode")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&countsOnly, "counts-only", false, "Emit only aggregate counts without naming dependent bays (T5)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format: text, github-pr-comment, gitlab-mr, json, or sarif")
	return cmd
}
