// Package cmdchat registers `faktri chat [bay-id]` (B4, B5, N10, R9).
package cmdchat

import (
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-chat" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(mgrseam.BusKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	bus, _ := cordis.MustUse[mgrseam.Bus](ctx, mgrseam.BusKey)

	var threadID, message string
	var newThread, clearTaint bool
	cmd := &cobra.Command{
		Use:   "chat [bay-id]",
		Short: "Chat with the Factory Manager or a specific Bay Manager (B4, B5, R9)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			userID := "usr_local"
			if raw, err := ks.Get(cliSessionSlot); err == nil && len(raw) > 0 {
				if sess, err := authSvc.VerifyToken(string(raw)); err == nil {
					userID = sess.PrincipalID
				}
			}
			bayID := ""
			if len(args) == 1 {
				bayID = args[0]
			}
			if message == "" {
				message = "status"
			}
			resp, err := bus.SendChat(mgrseam.ChatRequest{
				ThreadID:   threadID,
				UserID:     userID,
				BayID:      bayID,
				Message:    message,
				NewThread:  newThread,
				ClearTaint: clearTaint,
			})
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(resp, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Thread %s (%s, tainted=%v):\n%s\n", resp.ThreadID, resp.ManagerID, resp.Tainted, resp.Reply)
			return nil
		},
	}
	cmd.Flags().StringVar(&threadID, "thread", "", "Existing chat thread ID")
	cmd.Flags().StringVarP(&message, "message", "m", "", "Message to send to the manager")
	cmd.Flags().BoolVar(&newThread, "new", false, "Start a fresh untainted chat thread (R9)")
	cmd.Flags().BoolVar(&clearTaint, "clear-taint", false, "Explicitly clear thread taint lock (R9)")
	ctx.Effect(reg.RegisterCommand(cmd))
	return nil
}
