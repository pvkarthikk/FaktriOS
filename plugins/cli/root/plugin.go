// Package root implements the cli.commands Cordis plugin wrapping Cobra.
package root

import (
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/spf13/cobra"
)

// Plugin provides cli.commands.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "cli/root" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Apply(ctx *cordis.Context, _ any) error {
	flags := &cliseam.GlobalFlags{}
	cmd := &cobra.Command{
		Use:           "faktri",
		Short:         "FaktriOS — decentralized software factory CLI (Cordis plugin runtime)",
		Long:          "FaktriOS validates bay manifests, checks typed cross-repo contracts, previews delivery cascades, and composes every capability as a Cordis plugin.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	pf := cmd.PersistentFlags()
	pf.StringVar(&flags.Home, "home", "", "Override FaktriOS home directory (default ~/.faktri)")
	pf.StringVar(&flags.Profile, "profile", "", "Cordis plugin profile to mount (ci, local-daemon, federated, full)")
	pf.BoolVar(&flags.JSONOut, "json", false, "Emit machine-readable JSON output")
	pf.BoolVar(&flags.Verbose, "verbose", false, "Enable verbose diagnostics")
	pf.BoolVar(&flags.NoColor, "no-color", false, "Disable colored output")

	_, err := ctx.Provide(cliseam.ServiceKey, &registry{root: cmd, flags: flags})
	return err
}

type registry struct {
	mu    sync.Mutex
	root  *cobra.Command
	flags *cliseam.GlobalFlags
}

func (r *registry) Root() *cobra.Command      { return r.root }
func (r *registry) Flags() *cliseam.GlobalFlags { return r.flags }

func (r *registry) RegisterCommand(cmd *cobra.Command) cordis.Disposer {
	r.mu.Lock()
	r.root.AddCommand(cmd)
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			r.root.RemoveCommand(cmd)
			r.mu.Unlock()
		})
	}
}

func (r *registry) Execute() error {
	return r.root.Execute()
}
