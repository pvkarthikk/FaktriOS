// Package cmdpreflight registers `faktri preflight <bay>` (G3, N12).
package cmdpreflight

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-preflight" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(pfseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	pf, _ := cordis.MustUse[pfseam.Runner](ctx, pfseam.ServiceKey)

	var ref string
	var deps []string
	cmd := &cobra.Command{
		Use:   "preflight <bay-id>",
		Short: "Run zero-secret downstream pre-flight verification across dependent bays (G3, N12)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			rep, err := pf.Run(args[0], ref, nil, deps)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(rep, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
			} else {
				fmt.Fprintf(c.OutOrStdout(), "Preflight %s (%s): %s\n", rep.ProviderBay, rep.Ref, rep.Summary)
				for _, r := range rep.Results {
					fmt.Fprintf(c.OutOrStdout(), "  - %s: %s (%dms)\n", r.BayID, r.Status, r.DurationMs)
				}
			}
			if !rep.AllPassed {
				return exitcode.Wrap(exitcode.Contract, fmt.Errorf("preflight failed: %s", rep.Summary))
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&ref, "ref", "HEAD", "Candidate release ref or version")
	cmd.Flags().StringSliceVar(&deps, "dependents", nil, "Optional subset of dependent bay IDs")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
