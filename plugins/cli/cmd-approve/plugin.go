// Package cmdapprove registers `faktri approve`, `faktri reject`, and `faktri merge-pr`.
package cmdapprove

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-approve" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(appseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Optional(hoseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	approv, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	currentSession := func() (authseam.Session, error) {
		raw, err := ks.Get(cliSessionSlot)
		if err != nil || len(raw) == 0 {
			return authseam.Session{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
		}
		return authSvc.VerifyToken(string(raw))
	}

	var digest, note string
	approveCmd := &cobra.Command{
		Use:   "approve <approval-or-run-id>",
		Short: "Approve a combined run_review or handoff_delivery gate bound to its content digest (R1, S16, P1.14)",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := currentSession()
			if err != nil {
				return err
			}
			apr, err := approv.Decide(args[0], digest, sess.PrincipalID, true, note)
			if err != nil {
				return err
			}
			if apr.Kind == "handoff_delivery" {
				hb, ok := cordis.Use[hoseam.Bus](ctx, hoseam.ServiceKey)
				if !ok {
					return fmt.Errorf("handoff.bus unavailable to dispatch approved delivery %s", apr.RunID)
				}
				del, err := hb.ApproveDelivery(apr.RunID, sess.PrincipalID)
				if reg.Flags().JSONOut {
					b, _ := json.MarshalIndent(map[string]any{"approval": apr, "delivery": del}, "", "  ")
					fmt.Fprintln(c.OutOrStdout(), string(b))
				} else {
					fmt.Fprintf(c.OutOrStdout(), "Approved handoff delivery %s -> status=%s run=%s\n", del.ID, del.Status, del.RunID)
				}
				return err
			}
			var runRes *engseam.Run
			var runErr error
			if apr.RunID != "" {
				r, err := eng.ResumeAfterApproval(apr.RunID)
				runRes = &r
				runErr = err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(map[string]any{"approval": apr, "run": runRes}, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
			} else {
				fmt.Fprintf(c.OutOrStdout(), "Approved %s (digest=%s)\n", apr.ID, apr.BoundDigest)
				if runRes != nil {
					fmt.Fprintf(c.OutOrStdout(), "Resumed run %s -> status=%s\n", runRes.ID, runRes.Status)
				}
			}
			return runErr
		},
	}
	approveCmd.Flags().StringVar(&digest, "digest", "", "Expected bound_digest for S16 verification")
	approveCmd.Flags().StringVar(&note, "note", "", "Optional approval note")

	var rejNote string
	rejectCmd := &cobra.Command{
		Use:   "reject <approval-or-run-id>",
		Short: "Reject a pending approval gate and mark the associated run or handoff delivery rejected",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := currentSession()
			if err != nil {
				return err
			}
			apr, err := approv.Decide(args[0], "", sess.PrincipalID, false, rejNote)
			if err != nil {
				return err
			}
			if apr.Kind == "handoff_delivery" {
				if hb, ok := cordis.Use[hoseam.Bus](ctx, hoseam.ServiceKey); ok {
					_, _ = hb.RejectDelivery(apr.RunID, sess.PrincipalID, rejNote)
				}
				fmt.Fprintf(c.OutOrStdout(), "Rejected handoff delivery %s\n", apr.RunID)
				return nil
			}
			if apr.RunID != "" {
				if rErr := eng.Reject(apr.RunID, "approval_rejected"); rErr != nil {
					return rErr
				}
			}
			fmt.Fprintf(c.OutOrStdout(), "Rejected %s\n", apr.ID)
			return nil
		},
	}
	rejectCmd.Flags().StringVar(&rejNote, "note", "", "Rejection reason")

	mergeCmd := &cobra.Command{
		Use:   "merge-pr <run-id>",
		Short: "Record mapped human PR merge approval (R10) and resume post-land release stages",
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			sess, err := currentSession()
			if err != nil {
				return err
			}
			run, err := eng.MarkPRMerged(args[0], sess.PrincipalID)
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(run, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
			} else {
				fmt.Fprintf(c.OutOrStdout(), "Merged PR for run %s -> status=%s\n", run.ID, run.Status)
			}
			return err
		},
	}

	ctx.Effect(reg.RegisterCommand(approveCmd))
	ctx.Effect(reg.RegisterCommand(rejectCmd))
	ctx.Effect(reg.RegisterCommand(mergeCmd))
	return nil
}
