// Package cmdlogs registers `faktri logs` to print redacted stage execution logs.
package cmdlogs

import (
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-logs" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	var stageID string
	cmd := &cobra.Command{
		Use:   "logs <run-id>",
		Short: "Display redacted execution logs for a run (S11)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			logs, err := eng.Logs(args[0], stageID)
			if err != nil {
				return err
			}
			fmt.Fprint(c.OutOrStdout(), logs)
			return nil
		},
	}
	cmd.Flags().StringVar(&stageID, "stage", "", "Filter logs to a single stage ID")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
