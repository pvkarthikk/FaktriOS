// Package cmdmetrics registers `faktri metrics` (F13).
package cmdmetrics

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	metricsseam "github.com/pvkarthikk/FaktriOS/internal/seams/metrics"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-metrics" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(metricsseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	mc, _ := cordis.MustUse[metricsseam.Collector](ctx, metricsseam.ServiceKey)

	cmd := &cobra.Command{
		Use:   "metrics [bay-id]",
		Short: "Show daily run metrics and spend totals (F13)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			bay := ""
			if len(args) == 1 {
				bay = args[0]
			}
			sum, err := mc.Summary(bay)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(sum, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			label := bay
			if label == "" {
				label = "factory"
			}
			fmt.Fprintf(c.OutOrStdout(), "Metrics %s (%s): runs=%d ok=%d failed=%d spend=$%.2f\n",
				label, sum.Day, sum.RunsTotal, sum.RunsSucceeded, sum.RunsFailed, sum.SpendUSD)
			return nil
		},
	}
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
