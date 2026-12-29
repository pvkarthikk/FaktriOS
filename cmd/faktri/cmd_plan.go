package main

import (
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/contract/openapi"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/graph"
	"github.com/pvkarthikk/FaktriOS/internal/impact"
	"github.com/spf13/cobra"
)

func newPlanCmd(gf *globalFlags) *cobra.Command {
	var event string
	var payload string
	var ci bool
	var manifestsGlob string
	var countsOnly bool
	var format string

	cmd := &cobra.Command{
		Use:   "plan <bay-id>",
		Short: "Preview downstream cascade impacted by a bay event (read-only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			_ = payload
			_ = ci
			bayID := args[0]

			loaded, err := loadManifestsFromGlob(manifestsGlob)
			if err != nil {
				return err
			}
			g, err := graph.Build(loaded)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			if _, err := graph.TopoSort(g); err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			node, ok := g.Nodes[bayID]
			if !ok {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("bay %q not found in manifests matching %q", bayID, manifestsGlob))
			}

			plan := graph.PlanCascade(g, bayID, event)
			rep := impact.Report{
				Provider:     bayID,
				Event:        plan.Event,
				CountsOnly:   isCountsOnly(countsOnly, node.Manifest),
				ContractDiff: openapi.DiffReport{Compatible: true},
			}
			for _, step := range plan.Steps {
				rep.Dependents = append(rep.Dependents, impact.DependentStatus{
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
			if gf.jsonOut {
				outFmt = "json"
			}
			out, err := impact.Format(rep, outFmt)
			if err != nil {
				return exitcode.Wrap(exitcode.Manifest, err)
			}
			fmt.Fprint(cmd.OutOrStdout(), out)
			return nil
		},
	}

	cmd.Flags().StringVar(&event, "event", "release", "Event to simulate (release or deploy)")
	cmd.Flags().StringVar(&payload, "payload", "", "Optional payload JSON file (used in daemon mode in Phase 4)")
	cmd.Flags().BoolVar(&ci, "ci", false, "Run statelessly in CI mode")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&countsOnly, "counts-only", false, "Emit only aggregate counts without naming dependent bays (T5)")
	cmd.Flags().StringVar(&format, "format", "text", "Output format: text, json, github-pr-comment, or gitlab-mr")
	return cmd
}
