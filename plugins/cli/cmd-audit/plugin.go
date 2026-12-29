package cmdaudit

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/spf13/cobra"
)

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-audit" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	if err != nil {
		return err
	}
	aud, err := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	if err != nil {
		return err
	}

	parent := &cobra.Command{
		Use:   "audit",
		Short: "Query and cryptographically verify the tamper-evident audit log (S17)",
	}

	var actor, action, since string
	listCmd := &cobra.Command{
		Use:   "list",
		Short: "List append-only audit events",
		RunE: func(c *cobra.Command, _ []string) error {
			f := auditseam.Filter{ActorID: actor, Action: action}
			if since != "" {
				if d, err := time.ParseDuration(since); err == nil {
					f.Since = time.Now().UTC().Add(-d)
				} else if t, err := time.Parse(time.RFC3339, since); err == nil {
					f.Since = t
				}
			}
			events, err := aud.List(f)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(events, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			for _, e := range events {
				h := e.Hash
				if len(h) > 12 {
					h = h[:12]
				}
				fmt.Fprintf(c.OutOrStdout(), "#%d %s actor=%s(%s) action=%s target=%s hash=%s\n",
					e.Seq, e.Timestamp, e.ActorID, e.ActorRole, e.Action, e.Target, h)
			}
			return nil
		},
	}
	listCmd.Flags().StringVar(&actor, "actor", "", "Filter by actor principal ID")
	listCmd.Flags().StringVar(&action, "action", "", "Filter by action type")
	listCmd.Flags().StringVar(&since, "since", "", "Filter by duration (e.g. 24h) or RFC3339 timestamp")

	verifyCmd := &cobra.Command{
		Use:   "verify",
		Short: "Verify SHA-256 hash chain and Ed25519 checkpoints (S17)",
		RunE: func(c *cobra.Command, _ []string) error {
			res, err := aud.Verify()
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(res, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
			} else if res.Valid {
				hh := res.HeadHash
				if len(hh) > 12 {
					hh = hh[:12]
				}
				fmt.Fprintf(c.OutOrStdout(), "AUDIT OK: %d event(s), %d checkpoint(s) verified (head=%s)\n",
					res.EventsChecked, res.CheckpointsOK, hh)
			} else {
				fmt.Fprintf(c.OutOrStdout(), "AUDIT FAILED at seq %d: %s\n", res.BrokenSeq, res.FailureReason)
			}
			if !res.Valid {
				return exitcode.Wrap(exitcode.Runtime, fmt.Errorf("audit verification failed at seq %d: %s", res.BrokenSeq, res.FailureReason))
			}
			return nil
		},
	}

	parent.AddCommand(listCmd, verifyCmd)
	ctx.Effect(reg.RegisterCommand(parent))
	return nil
}
