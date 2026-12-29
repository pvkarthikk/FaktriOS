// Package cmddiscover registers `faktri discover` (G12).
package cmddiscover

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	discseam "github.com/pvkarthikk/FaktriOS/internal/seams/discover"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-discover" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(discseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	sc, _ := cordis.MustUse[discseam.Scanner](ctx, discseam.ServiceKey)

	var all bool
	cmd := &cobra.Command{
		Use:   "discover [dir]",
		Short: "Propose deps[] from package.json, go.mod, and Cargo.toml without modifying faktri.yml (G12)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			var props []discseam.Proposal
			var err error
			if all || len(args) == 0 {
				props, err = sc.ScanAllRegistered()
			} else {
				props, err = sc.ScanDir("local", args[0], nil)
			}
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(props, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			if len(props) == 0 {
				fmt.Fprintln(c.OutOrStdout(), "No dependency proposals found.")
				return nil
			}
			for _, p := range props {
				target := p.ProviderBay
				if target == "" {
					target = "external:" + p.PackageName
				}
				fmt.Fprintf(c.OutOrStdout(), "%s -> %s (%s %s from %s)\n", p.ConsumerBay, target, p.Ecosystem, p.VersionSpec, p.SourceFile)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&all, "all", false, "Scan all registered bays")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
