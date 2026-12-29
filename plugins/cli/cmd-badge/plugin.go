// Package cmdbadge registers `faktri badge <bay-id> [release]` (G14).
package cmdbadge

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-badge" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(rcseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)

	cmd := &cobra.Command{
		Use:   "badge <bay-id> [release-ref]",
		Short: "Print shareable release status badge line (G14)",
		Args:  cobra.RangeArgs(1, 2),
		RunE: func(c *cobra.Command, args []string) error {
			ref := ""
			if len(args) == 2 {
				ref = args[1]
			}
			line, rollup, err := rc.Badge(args[0], ref)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(map[string]any{"badge": line, "rollup": rollup}, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintln(c.OutOrStdout(), line)
			return nil
		},
	}
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
