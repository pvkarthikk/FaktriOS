package cmdinit

import (
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-init" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(mseam.ScaffoldKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	scaf, err := cordis.MustUse[mseam.Scaffold](ctx, mseam.ScaffoldKey)
	if err != nil {
		return err
	}

	var bayID string
	var templateName string
	cmd := &cobra.Command{
		Use:   "init [dir]",
		Short: "Scaffold a valid v1-core faktri.yml and .faktri/outputs/ directory",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			target, err := scaf.InitBay(dir, bayID, templateName)
			if err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Initialized FaktriOS bay manifest at %s\n", target)
			return nil
		},
	}
	cmd.Flags().StringVar(&bayID, "bay", "", "Bay ID slug (defaults to directory name)")
	cmd.Flags().StringVar(&templateName, "template", "", "Starter verify preset (go, node, python)")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
