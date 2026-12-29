package cmdauth

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-auth" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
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
	ks, err := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	if err != nil {
		return err
	}

	var loginUser string
	loginCmd := &cobra.Command{
		Use:   "login",
		Short: "Authenticate CLI session and store token in keystore (S1)",
		RunE: func(c *cobra.Command, _ []string) error {
			tok, sess, err := authSvc.Login(loginUser)
			if err != nil {
				return err
			}
			if err := ks.Set(cliSessionSlot, []byte(tok)); err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(sess, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Logged in as %s (role=%s, profile=%s)\n", sess.PrincipalID, sess.Role, sess.Profile)
			return nil
		},
	}
	loginCmd.Flags().StringVar(&loginUser, "user", "usr_admin", "Principal ID to log in as")

	logoutCmd := &cobra.Command{
		Use:   "logout",
		Short: "Revoke the active CLI session token",
		RunE: func(c *cobra.Command, _ []string) error {
			if raw, err := ks.Get(cliSessionSlot); err == nil {
				_ = authSvc.Logout(string(raw))
				_ = ks.Delete(cliSessionSlot)
			}
			fmt.Fprintln(c.OutOrStdout(), "Logged out")
			return nil
		},
	}

	whoamiCmd := &cobra.Command{
		Use:   "whoami",
		Short: "Show the active authenticated principal, profile, and scoped role bindings",
		RunE: func(c *cobra.Command, _ []string) error {
			raw, err := ks.Get(cliSessionSlot)
			if err != nil || len(raw) == 0 {
				return exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
			}
			sess, err := authSvc.VerifyToken(string(raw))
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(sess, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Principal: %s\nProfile:   %s\nRole:      %s\nBindings:\n", sess.PrincipalID, sess.Profile, sess.Role)
			for _, b := range sess.Bindings {
				fmt.Fprintf(c.OutOrStdout(), "  - %s on %s:%s\n", b.Role, b.ScopeType, b.ScopeID)
			}
			return nil
		},
	}

	ctx.Effect(reg.RegisterCommand(loginCmd))
	ctx.Effect(reg.RegisterCommand(logoutCmd))
	ctx.Effect(reg.RegisterCommand(whoamiCmd))
	return nil
}
