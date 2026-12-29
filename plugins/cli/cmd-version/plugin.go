package cmdversion

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/pvkarthikk/FaktriOS/internal/version"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-version" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(cliseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print FaktriOS version metadata",
		RunE: func(c *cobra.Command, _ []string) error {
			info := version.Current()
			if reg.Flags().JSONOut {
				data, err := json.MarshalIndent(info, "", "  ")
				if err != nil {
					return err
				}
				fmt.Fprintln(c.OutOrStdout(), string(data))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "faktri %s (commit %s, built %s, %s, %s)\n",
				info.Version, info.Commit, info.BuildDate, info.GoVersion, info.Platform)
			return nil
		},
	}
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
