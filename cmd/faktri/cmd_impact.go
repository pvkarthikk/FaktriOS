package main

import (
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/impact"
	"github.com/spf13/cobra"
)

func newImpactCmd(gf *globalFlags) *cobra.Command {
	var against string
	var spec string
	var event string
	var manifestsGlob string
	var countsOnly bool
	var format string

	cmd := &cobra.Command{
		Use:   "impact <bay-id>",
		Short: "Generate a deterministic PR/MR dependents-impact report (G8)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			rep, err := buildImpactReport(args[0], event, against, spec, manifestsGlob, countsOnly)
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
			return nil
		},
	}

	cmd.Flags().StringVar(&against, "against", "", "Base OpenAPI spec file or Git ref to compare against")
	cmd.Flags().StringVar(&spec, "spec", "", "Override candidate OpenAPI spec file path")
	cmd.Flags().StringVar(&event, "event", "release", "Output event to evaluate (release or deploy)")
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().BoolVar(&countsOnly, "counts-only", false, "Emit only aggregate counts without naming dependent bays (T5)")
	cmd.Flags().StringVar(&format, "format", "github-pr-comment", "Output format: github-pr-comment, gitlab-mr, json, or text")
	return cmd
}
