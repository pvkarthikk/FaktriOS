package cmdadmin

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	daemonseam "github.com/pvkarthikk/FaktriOS/internal/seams/daemon"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-admin" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(daemonseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	authSvc, err := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	if err != nil {
		return err
	}
	daemonSvc, err := cordis.MustUse[daemonseam.Service](ctx, daemonseam.ServiceKey)
	if err != nil {
		return err
	}

	parent := &cobra.Command{
		Use:   "admin",
		Short: "Factory bootstrap and break-glass recovery (S1, R1, R14)",
	}

	var initUser, initProfile string
	initCmd := &cobra.Command{
		Use:   "init",
		Short: "Initialize Factory admin, governance profile (solo|team), and one-time offline recovery key",
		RunE: func(c *cobra.Command, _ []string) error {
			res, err := authSvc.InitAdmin(initUser, initProfile)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Initialized FaktriOS factory\n")
			fmt.Fprintf(c.OutOrStdout(), "  Admin principal: %s\n", res.PrincipalID)
			fmt.Fprintf(c.OutOrStdout(), "  Profile:         %s\n", res.Profile)
			fmt.Fprintf(c.OutOrStdout(), "  Signing key ID:  %s\n", res.KeyID)
			fmt.Fprintf(c.OutOrStdout(), "  Recovery key (save offline, shown ONCE): %s\n", res.RecoveryKey)
			return nil
		},
	}
	initCmd.Flags().StringVar(&initUser, "user", "usr_admin", "Initial admin principal ID")
	initCmd.Flags().StringVar(&initProfile, "profile", "solo", "Governance profile: solo or team")

	var recUser, recKey string
	recoverCmd := &cobra.Command{
		Use:   "recover",
		Short: "Break-glass admin recovery using the offline recovery key (daemon must be stopped, R14)",
		RunE: func(c *cobra.Command, _ []string) error {
			running := daemonSvc.Status().Running
			res, err := authSvc.RecoverAdmin(recUser, recKey, running)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Admin access restored for %s\n", res.PrincipalID)
			fmt.Fprintf(c.OutOrStdout(), "New rotated recovery key (save offline): %s\n", res.NewRecoveryKey)
			return nil
		},
	}
	recoverCmd.Flags().StringVar(&recUser, "user", "", "Admin principal ID to restore")
	recoverCmd.Flags().StringVar(&recKey, "recovery-key", "", "Offline break-glass recovery key")
	_ = recoverCmd.MarkFlagRequired("user")
	_ = recoverCmd.MarkFlagRequired("recovery-key")

	parent.AddCommand(initCmd, recoverCmd)
	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
