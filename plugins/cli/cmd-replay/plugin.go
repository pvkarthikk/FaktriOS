// Package cmdreplay registers `faktri replay` and `faktri handoffs` CLI commands.
package cmdreplay

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-replay" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(hoseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)

	var replayBay string
	replayCmd := &cobra.Command{
		Use:   "replay <handoff-id>",
		Short: "Re-dispatch an immutable handoff envelope to subscribed dependent bays",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			var dels []hoseam.Delivery
			var err error
			if replayBay != "" {
				dels, err = hb.DeliverToBays(args[0], []string{replayBay})
			} else {
				dels, err = hb.Replay(args[0])
			}
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(dels, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Replayed %s -> %d delivery(ies)\n", args[0], len(dels))
			return nil
		},
	}
	replayCmd.Flags().StringVar(&replayBay, "bay", "", "Replay delivery to a single dependent bay")

	handoffsCmd := &cobra.Command{
		Use:   "handoffs [bay-id]",
		Short: "List emitted handoff envelopes from the immutable ledger",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			bay := ""
			if len(args) == 1 {
				bay = args[0]
			}
			envs, err := hb.Ledger(bay, 25)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(envs, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			for _, e := range envs {
				fmt.Fprintf(c.OutOrStdout(), "%s %s:%s seq=%d emitted=%s\n", e.HandoffID, e.Source.BayID, e.Event, e.Source.Sequence, e.Source.EmittedAt)
			}
			return nil
		},
	}

	ctx.Effect(reg.RegisterCommand(replayCmd))
	ctx.Effect(reg.RegisterCommand(handoffsCmd))
	return nil
}
