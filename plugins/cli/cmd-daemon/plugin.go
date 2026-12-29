package cmddaemon

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	daemonseam "github.com/pvkarthikk/FaktriOS/internal/seams/daemon"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-daemon" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(daemonseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	svc, err := cordis.MustUse[daemonseam.Service](ctx, daemonseam.ServiceKey)
	if err != nil {
		return err
	}

	parent := &cobra.Command{
		Use:   "daemon",
		Short: "Manage the local FaktriOS daemon (start, stop, status)",
	}
	parent.AddCommand(
		&cobra.Command{
			Use:   "start",
			Short: "Start the local FaktriOS daemon in the background",
			RunE: func(c *cobra.Command, _ []string) error {
				st, err := svc.Start()
				if err != nil {
					return err
				}
				if reg.Flags().JSONOut {
					b, _ := json.MarshalIndent(st, "", "  ")
					fmt.Fprintln(c.OutOrStdout(), string(b))
					return nil
				}
				fmt.Fprintf(c.OutOrStdout(), "Daemon running (pid=%d, address=%s)\n", st.PID, st.Address)
				return nil
			},
		},
		&cobra.Command{
			Use:   "stop",
			Short: "Stop the local FaktriOS daemon",
			RunE: func(c *cobra.Command, _ []string) error {
				if err := svc.Stop(); err != nil {
					return err
				}
				fmt.Fprintln(c.OutOrStdout(), "Daemon stopped")
				return nil
			},
		},
		&cobra.Command{
			Use:   "status",
			Short: "Check whether the local FaktriOS daemon is running",
			RunE: func(c *cobra.Command, _ []string) error {
				st := svc.Status()
				if reg.Flags().JSONOut {
					b, _ := json.MarshalIndent(st, "", "  ")
					fmt.Fprintln(c.OutOrStdout(), string(b))
				} else if st.Running {
					fmt.Fprintf(c.OutOrStdout(), "Daemon running (pid=%d, address=%s)\n", st.PID, st.Address)
				} else {
					fmt.Fprintf(c.OutOrStdout(), "Daemon stopped (address=%s)\n", st.Address)
				}
				if !st.Running {
					return exitcode.Wrap(exitcode.Runtime, fmt.Errorf("daemon is not running"))
				}
				return nil
			},
		},
		&cobra.Command{
			Use:    "serve",
			Short:  "Run the daemon in the foreground",
			Hidden: true,
			RunE: func(_ *cobra.Command, _ []string) error {
				return svc.ServeForeground()
			},
		},
	)
	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
