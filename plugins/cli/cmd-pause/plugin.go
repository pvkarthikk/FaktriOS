// Package cmdpause registers `faktri pause` and `faktri resume` (F5, N14).
package cmdpause

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	"github.com/spf13/cobra"
)

const cliSessionSlot = "cli.session.token"

var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "cli/cmd-pause" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(cliseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(pauseseam.ServiceKey),
		cordis.Require(hoseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	authSvc, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	ps, _ := cordis.MustUse[pauseseam.Controller](ctx, pauseseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)

	currentActor := func() (string, error) {
		raw, err := ks.Get(cliSessionSlot)
		if err != nil || len(raw) == 0 {
			return "", exitcode.Wrap(exitcode.Auth, fmt.Errorf("not logged in; run 'faktri login'"))
		}
		sess, err := authSvc.VerifyToken(string(raw))
		if err != nil {
			return "", err
		}
		return sess.PrincipalID, nil
	}

	resolveScope := func(link, bay string) (scopeKey, prov, cons string) {
		if link != "" {
			parts := strings.SplitN(strings.ReplaceAll(link, "->", ":"), ":", 2)
			if len(parts) == 2 {
				return fmt.Sprintf("link:%s:%s", strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])), strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			}
		}
		if bay != "" {
			return "bay:" + bay, "", bay
		}
		return "factory", "", ""
	}

	var pLink, pBay, pReason string
	pauseCmd := &cobra.Command{
		Use:   "pause [bay-id]",
		Short: "Pause factory, bay, or provider->consumer link deliveries (F5, N14)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			actor, err := currentActor()
			if err != nil {
				return err
			}
			bay := pBay
			if len(args) == 1 {
				bay = args[0]
			}
			scopeKey, _, _ := resolveScope(pLink, bay)
			sc, err := ps.Pause(scopeKey, actor, pReason)
			if err != nil {
				return err
			}
			if reg.Flags().JSONOut {
				b, _ := json.MarshalIndent(sc, "", "  ")
				fmt.Fprintln(c.OutOrStdout(), string(b))
				return nil
			}
			fmt.Fprintf(c.OutOrStdout(), "Paused %s by %s (%s)\n", sc.ScopeKey, sc.PausedBy, sc.ActorRole)
			return nil
		},
	}
	pauseCmd.Flags().StringVar(&pLink, "link", "", "Link scope <provider>:<consumer> or <provider>-><consumer>")
	pauseCmd.Flags().StringVar(&pBay, "bay", "", "Bay scope")
	pauseCmd.Flags().StringVar(&pReason, "reason", "", "Reason for pause")

	var rLink, rBay string
	resumeCmd := &cobra.Command{
		Use:   "resume [bay-id]",
		Short: "Resume a paused scope and drain queued handoffs FIFO (F5, N14)",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			actor, err := currentActor()
			if err != nil {
				return err
			}
			bay := rBay
			if len(args) == 1 {
				bay = args[0]
			}
			scopeKey, prov, cons := resolveScope(rLink, bay)
			if err := ps.Resume(scopeKey, actor); err != nil {
				return err
			}
			drained, _ := hb.DrainPausedLink(prov, cons)
			fmt.Fprintf(c.OutOrStdout(), "Resumed %s (drained %d queued handoff(s))\n", scopeKey, drained)
			return nil
		},
	}
	resumeCmd.Flags().StringVar(&rLink, "link", "", "Link scope <provider>:<consumer>")
	resumeCmd.Flags().StringVar(&rBay, "bay", "", "Bay scope")

	ctx.Effect(reg.RegisterCommand(pauseCmd))
	ctx.Effect(reg.RegisterCommand(resumeCmd))
	return nil
}
