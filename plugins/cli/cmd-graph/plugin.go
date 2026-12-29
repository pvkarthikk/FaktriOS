package cmdgraph

import (
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	gseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-graph" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
		cordis.Require(gseam.ServiceKey),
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

	var manifestsGlob, format string
	cmd := &cobra.Command{
		Use:   "graph",
		Short: "Render the cross-bay dependency graph and verify it is acyclic",
		RunE: func(c *cobra.Command, _ []string) error {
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

			outFmt := strings.ToLower(strings.TrimSpace(format))
			if reg.Flags().JSONOut {
				outFmt = "json"
			}
			var out string
			switch outFmt {
			case "", "ascii":
				out = gs.RenderASCII(g)
			case "dot":
				out = gs.RenderDOT(g)
			case "mermaid":
				out = gs.RenderMermaid(g)
			case "json":
				out, err = gs.RenderJSON(g)
				if err != nil {
					return err
				}
			default:
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("unsupported --format %q (expected ascii, dot, mermaid, or json)", format))
			}
			fmt.Fprint(c.OutOrStdout(), out)
			return nil
		},
	}
	cmd.Flags().StringVar(&manifestsGlob, "manifests", "**/faktri.yml", "Glob pattern matching bay manifests")
	cmd.Flags().StringVar(&format, "format", "ascii", "Output format: ascii, dot, mermaid, or json")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
