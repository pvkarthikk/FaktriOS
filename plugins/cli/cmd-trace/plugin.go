// Package cmdtrace registers `faktri trace <root-run-id>` (G10).
package cmdtrace

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-trace" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(traceseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	tr, _ := cordis.MustUse[traceseam.Recorder](ctx, traceseam.ServiceKey)

	cmd := &cobra.Command{
		Use:   "trace <root-run-id>",
		Short: "Render trigger -> run -> handoff -> dependent receipt cascade tree (G10)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			tree, err := tr.Tree(args[0])
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(tree, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprint(c.OutOrStdout(), tr.FormatASCII(tree))
			return nil
		},
	}
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
