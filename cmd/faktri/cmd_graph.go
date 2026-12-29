package main

import (
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	"github.com/pvkarthikk/FaktriOS/internal/graph"
	"github.com/spf13/cobra"
)

func newGraphCmd(gf *globalFlags) *cobra.Command {
	var manifestsGlob string
	var format string

	cmd := &cobra.Command{
		Use:   "graph",
		Short: "Render the cross-bay dependency graph and verify it is acyclic",
		RunE: func(cmd *cobra.Command, _ []string) error {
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

			outFmt := strings.ToLower(strings.TrimSpace(format))
			if gf.jsonOut {
				outFmt = "json"
			}
			var out string
			switch outFmt {
			case "", "ascii":
				out = graph.RenderASCII(g)
			case "dot":
				out = graph.RenderDOT(g)
			case "mermaid":
				out = graph.RenderMermaid(g)
			case "json":
				out, err = graph.RenderJSON(g)
				if err != nil {
					return err
				}
			default:
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("unsupported --format %q (expected ascii, dot, mermaid, or json)", format))
			}
			fmt.Fprint(cmd.OutOrStdout(), out)
			return nil
		},
	}

	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().StringVar(&format, "format", "ascii", "Output format: ascii, dot, mermaid, or json")
	return cmd
}
