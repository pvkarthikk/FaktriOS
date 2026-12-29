package cmdplugins

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/spf13/cobra"
)

// Plugin registers `faktri plugins list` inspecting the live Cordis registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-plugins" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(cliseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}

	var showGraph bool
	var format string
	var profileFilter string

	parent := &cobra.Command{
		Use:   "plugins",
		Short: "Inspect mounted Cordis plugins, services, events, and dependency graph",
	}
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List all active Cordis plugins in the current profile",
		RunE: func(c *cobra.Command, _ []string) error {
			snap := ctx.Registry().Snapshot()
			if profileFilter != "" && snap.Profile != profileFilter {
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("active profile is %q, not %q", snap.Profile, profileFilter))
			}
			outFmt := strings.ToLower(strings.TrimSpace(format))
			if reg.Flags().JSONOut {
				outFmt = "json"
			}
			switch outFmt {
			case "", "text":
				fmt.Fprint(c.OutOrStdout(), snap.RenderASCII(showGraph))
			case "mermaid":
				fmt.Fprint(c.OutOrStdout(), snap.RenderMermaid())
			case "json":
				data, err := json.MarshalIndent(snap, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(c.OutOrStdout(), string(data))
			default:
				return exitcode.Wrap(exitcode.Manifest, fmt.Errorf("unsupported --format %q (expected text, mermaid, or json)", format))
			}
			return nil
		},
	}
	listCmd.Flags().BoolVar(&showGraph, "graph", false, "Include plugin service dependency graph")
	listCmd.Flags().StringVar(&format, "format", "text", "Output format: text, mermaid, or json")
	listCmd.Flags().StringVar(&profileFilter, "profile", "", "Filter/assert active profile name")
	parent.AddCommand(listCmd)

	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
