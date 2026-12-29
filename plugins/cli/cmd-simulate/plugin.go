// Package cmdsimulate registers `faktri simulate-handoff` (N12 zero-secret dry-run).
package cmdsimulate

import (
	"encoding/json"
	"fmt"
	"os"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-simulate" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	var fromBay, payloadFile string
	cmd := &cobra.Command{
		Use:   "simulate-handoff <target-bay>",
		Short: "Simulate a handoff into a dependent bay with zero secrets, stopping before land/release/deploy (N12)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			payload := map[string]any{}
			if payloadFile != "" {
				b, err := os.ReadFile(payloadFile)
				if err != nil {
					return err
				}
				if err := json.Unmarshal(b, &payload); err != nil {
					return err
				}
			}
			run, err := eng.Enqueue(engseam.EnqueueRequest{
				BayID:       args[0],
				TriggerType: "simulate",
				InitiatorID: "svc_simulate",
				Inputs: map[string]any{
					"simulated_from": fromBay,
					"payload":        payload,
				},
				Simulate: true,
			})
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(run, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
			} else {
				fmt.Fprintf(c.OutOrStdout(), "Simulated run %s on %s -> status=%s\n", run.ID, run.BayID, run.Status)
				for _, st := range run.Stages {
					fmt.Fprintf(c.OutOrStdout(), "  - %s (%s): %s\n", st.StageID, st.Role, st.Status)
				}
			}
			return err
		},
	}
	cmd.Flags().StringVar(&fromBay, "from", "", "Simulated provider bay ID")
	cmd.Flags().StringVar(&payloadFile, "payload", "", "Path to JSON payload file")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
