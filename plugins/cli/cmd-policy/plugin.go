package cmdpolicy

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-policy" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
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
	pol, err := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	if err != nil {
		return err
	}

	requireAdmin := func() (authseam.Session, error) {
		raw, err := ks.Get(cliSessionSlot)
		if err != nil || len(raw) == 0 {
			return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
		}
		sess, err := authSvc.VerifyToken(string(raw))
		if err != nil {
			return authseam.Session{}, err
		}
		ok, err := authSvc.CheckRole(sess.PrincipalID, authseam.RoleAdmin, "factory", "*")
		if err != nil || !ok {
			return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("admin role required for policy approvals (S5)"))
		}
		return sess, nil
	}

	parent := &cobra.Command{
		Use:   "policy",
		Short: "Admin-only privilege escalation approvals and ceilings (S5, N8, N9)",
	}

	var diffOnly bool
	var note string
	approveCmd := &cobra.Command{
		Use:   "approve <bay-id>",
		Short: "Approve a bay's privilege escalation baseline (admin only)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := requireAdmin()
			if err != nil {
				return err
			}
			if diffOnly {
				list, err := pol.ListPending()
				if err != nil {
					return err
				}
				for _, p := range list {
					if p.BayID == args[0] || p.ID == args[0] {
						b, _ := json.MarshalIndent(p, "", "  ")
						fmt.Fprintln(c.OutOrStdout(), string(b))
						return nil
					}
				}
				return fmt.Errorf("no pending approval for %q", args[0])
			}
			rec, err := pol.DecidePending(sess.PrincipalID, args[0], true, note)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(rec, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Approved privilege baseline for %s (status=%s)\n", rec.ID, rec.Status)
			return nil
		},
	}
	approveCmd.Flags().BoolVar(&diffOnly, "diff", false, "Preview pending escalations without approving")
	approveCmd.Flags().StringVar(&note, "note", "", "Optional approval note")

	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List bays awaiting admin privilege approval",
		RunE: func(c *cobra.Command, _ []string) error {
			if _, err := requireAdmin(); err != nil {
				return err
			}
			list, err := pol.ListPending()
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(list, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			for _, p := range list {
				fmt.Fprintf(c.OutOrStdout(), "%s bay=%s escalations=%d\n", p.ID, p.BayID, len(p.Escalations))
			}
			return nil
		},
	}

	parent.AddCommand(approveCmd, listCmd)
	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
