// Package cmdstatus registers `faktri status` to inspect runs and bays.
package cmdstatus

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-status" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	cmd := &cobra.Command{
		Use:   "status [bay-or-run-id]",
		Short: "Show recent runs or detailed status for a specific run/bay",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if len(args) == 1 && len(args[0]) > 4 && args[0][:4] == "run_" {
				r, err := eng.RunDetail(args[0])
				if err != nil || r == nil {
					return fmt.Errorf("run %q not found", args[0])
				}
				if reg.Flags().JSONOut {
					b, _ := json.MarshalIndent(r, "", "  ")
					fmt.Fprintln(c.OutOrStdout(), string(b))
					return nil
				}
				fmt.Fprintf(c.OutOrStdout(), "Run %s (bay=%s, status=%s, line=%s, cost=$%.2f)\n", r.ID, r.BayID, r.Status, r.LineID, r.CostUSD)
				for _, st := range r.Stages {
					fmt.Fprintf(c.OutOrStdout(), "  - %s (%s) attempt=%d status=%s exit=%d\n", st.StageID, st.Role, st.Attempt, st.Status, st.ExitCode)
				}
				return nil
			}
			bayID := ""
			if len(args) == 1 {
				bayID = args[0]
			}
			runs, err := eng.ListRuns(bayID, 20)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(runs, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			for _, r := range runs {
				fmt.Fprintf(c.OutOrStdout(), "%s bay=%s line=%s status=%s cost=$%.2f\n", r.ID, r.BayID, r.LineID, r.Status, r.CostUSD)
			}
			return nil
		},
	}
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
