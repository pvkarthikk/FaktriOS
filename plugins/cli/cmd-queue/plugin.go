// Package cmdqueue registers `faktri queue` to inspect and manage bay assembly lines.
package cmdqueue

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

func (plugin) Name() string { return "cli/cmd-queue" }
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
		Use:   "queue <bay-id>",
		Short: "Inspect active assembly lines and queued tasks for a bay (F21, Q1)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			qv, err := eng.QueueStatus(args[0])
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(qv, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Bay %s (max_lines=%d): active=%d queued=%d awaiting_merge=%d\n",
				qv.BayID, qv.MaxLines, len(qv.ActiveLines), len(qv.QueuedRuns), len(qv.AwaitingMerge))
			for _, r := range qv.ActiveLines {
				fmt.Fprintf(c.OutOrStdout(), "  [ACTIVE %s] %s status=%s branch=%s\n", r.LineID, r.ID, r.Status, r.BranchName)
			}
			for _, r := range qv.AwaitingMerge {
				fmt.Fprintf(c.OutOrStdout(), "  [HOLD] %s status=%s\n", r.ID, r.Status)
			}
			for _, r := range qv.QueuedRuns {
				fmt.Fprintf(c.OutOrStdout(), "  [QUEUED] %s mode=%s\n", r.ID, r.Mode)
			}
			return nil
		},
	}

	cancelCmd := &cobra.Command{
		Use:   "cancel <run-id>",
		Short: "Cancel a queued or paused run",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if err := eng.Cancel(args[0], "canceled_by_user"); err != nil {
				return err
			}
			fmt.Fprintf(c.OutOrStdout(), "Canceled run %s\n", args[0])
			return nil
		},
	}
	cmd.AddCommand(cancelCmd)
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
