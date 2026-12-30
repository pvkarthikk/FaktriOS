// Package cmdrun registers `faktri run`, `faktri release`, and `faktri deploy` CLI subcommands.
package cmdrun

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-run" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	makeRunCmd := func(use, short, triggerType, lifecycleEvent string) *cobra.Command {
		var parallel, stackGate, waitMerge, autoApprove bool
		var envName, gitAuthor string
		var inputs []string
		cmd := &cobra.Command{
			Use:   use + " <bay-id>",
			Short: short,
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

				mode := ""
				if parallel {
					mode = "parallel"
				}
				qGate := ""
				if stackGate {
					qGate = "stack"
				} else if waitMerge {
					qGate = "wait-merge"
				}
				inpMap := map[string]any{}
				for _, kv := range inputs {
					parts := strings.SplitN(kv, "=", 2)
					if len(parts) == 2 {
						inpMap[parts[0]] = parts[1]
					}
				}
				run, runErr := eng.Enqueue(engseam.EnqueueRequest{
					BayID:          args[0],
					TriggerType:    triggerType,
					Event:          lifecycleEvent,
					InitiatorID:    sess.PrincipalID,
					GitAuthorEmail: gitAuthor,
					Mode:           mode,
					QueueGate:      qGate,
					Environment:    envName,
					Inputs:         inpMap,
					AutoApprove:    autoApprove,
				})
				if runErr != nil && run.ID == "" {
					return runErr
				}
				if reg.Flags().JSONOut {
					b, _ := json.MarshalIndent(run, "", "  ")
					fmt.Fprintln(c.OutOrStdout(), string(b))
				} else {
					fmt.Fprintf(c.OutOrStdout(), "Run %s (bay=%s, line=%s, status=%s)\n", run.ID, run.BayID, run.LineID, run.Status)
					if run.ApprovalID != "" {
						fmt.Fprintf(c.OutOrStdout(), "  Approval required: %s (bound_digest=%s)\n", run.ApprovalID, run.BoundDigest)
					}
					if run.PRURL != "" {
						fmt.Fprintf(c.OutOrStdout(), "  PR: %s (branch=%s)\n", run.PRURL, run.BranchName)
					}
				}
				return runErr
			},
		}
		cmd.Flags().BoolVar(&parallel, "parallel", false, "Run on a parallel assembly line up to min(max_lines, ceiling)")
		cmd.Flags().BoolVar(&stackGate, "stack", false, "Override queue_gate to stack onto the open PR branch (Q1)")
		cmd.Flags().BoolVar(&waitMerge, "wait-merge", false, "Override queue_gate to wait for open PR merge (Q1)")
		cmd.Flags().BoolVar(&autoApprove, "auto-approve", false, "Skip interactive approval pause when permitted")
		cmd.Flags().StringVar(&envName, "env", "", "Target environment name")
		cmd.Flags().StringVar(&gitAuthor, "git-author", "", "Mapped Git commit author email (R13)")
		cmd.Flags().StringArrayVar(&inputs, "input", nil, "Structured key=value inputs stored in inputs.json (S2)")
		return cmd
	}

	ctx.Effect(reg.RegisterCommand(makeRunCmd("run", "Queue or execute a bay run on an assembly line (F21, Q1-Q4)", "cli", "")))
	ctx.Effect(reg.RegisterCommand(makeRunCmd("release", "Trigger a bay release run", "cli", "release")))
	ctx.Effect(reg.RegisterCommand(makeRunCmd("deploy", "Trigger a bay deploy run", "cli", "deploy")))
	return nil
}
