package cmdtrust

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-trust" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(trustseam.ServiceKey),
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
	trustSvc, err := cordis.MustUse[trustseam.Service](ctx, trustseam.ServiceKey)
	if err != nil {
		return err
	}

	var showDiff bool
	cmd := &cobra.Command{
		Use:   "trust <bay-id>",
		Short: "Pin or diff a Bay's faktri.yml SHA-256 on trusted_branch (S13)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			raw, err := ks.Get(cliSessionSlot)
			if err != nil || len(raw) == 0 {
				return exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
			}
			sess, err := authSvc.VerifyToken(string(raw))
			if err != nil {
				return err
			}
			ok, err := authSvc.CheckRole(sess.PrincipalID, authseam.RoleOperator, "bay", args[0])
			if err != nil || !ok {
				return exitcode.Wrap(exitcode.Auth, fmt.Errorf("operator role required for bay %q", args[0]))
			}
			if showDiff {
				dr, err := trustSvc.Diff(args[0])
				if err != nil {
					return err
				}
				if reg.Flags().JSONOut {
					b, _ := json.MarshalIndent(dr, "", "  ")
					fmt.Fprintln(c.OutOrStdout(), string(b))
					return nil
				}
				fmt.Fprintf(c.OutOrStdout(), "Bay: %s (state=%s, branch=%s)\n%s", dr.Status.BayID, dr.Status.State, dr.Status.TrustedBranch, dr.Diff)
				return nil
			}
			st, err := trustSvc.Pin(sess.PrincipalID, args[0])
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(st, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Trusted %s on %s (sha256=%s)\n", st.BayID, st.TrustedBranch, st.PinnedSHA256)
			return nil
		},
	}
	cmd.Flags().BoolVar(&showDiff, "diff", false, "Show diff between pinned and current trusted_branch faktri.yml without re-pinning")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
