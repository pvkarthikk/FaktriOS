// Package cmdbaycreate registers `faktri bay create --guided` (B13, N17).
package cmdbaycreate

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	intseam "github.com/pvkarthikk/FaktriOS/internal/seams/interview"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-bay-create" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(intseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	eng, _ := cordis.MustUse[intseam.Engine](ctx, intseam.ServiceKey)

	parent := &cobra.Command{
		Use:   "bay",
		Short: "Create and configure bays with daemon-only repo detection (B13, N17)",
	}
	var guided bool
	var dir, starter, name string
	createCmd := &cobra.Command{
		Use:   "create <bay-id>",
		Short: "Run guided setup interview using daemon repo detection and v1-core starter templates",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := eng.Start(args[0], dir, starter)
			if err != nil {
				return err
			}
			if name != "" {
				sess, _ = eng.Answer(sess.ID, "bay_name", name)
			}
			yml, diff, err := eng.RenderManifest(sess.ID)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(map[string]any{"session": sess, "manifest_yml": yml, "diff": diff}, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Guided bay setup (%s, template=%s, detected=%v):\n%s",
				sess.BayID, sess.Template, sess.Detection.Languages, diff)
			return nil
		},
	}
	createCmd.Flags().BoolVar(&guided, "guided", true, "Use daemon-only repo detection and guided starter template")
	createCmd.Flags().StringVar(&dir, "dir", ".", "Repository directory to inspect via daemon")
	createCmd.Flags().StringVar(&starter, "starter", "", "Starter template (node-api, go-service, rust-cli)")
	createCmd.Flags().StringVar(&name, "name", "", "Display name for the bay")

	parent.AddCommand(createCmd)
	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
