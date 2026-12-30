// Package managerbay implements per-bay Manager message handling over manager/msg (B4, B5, K5).
package managerbay

import (
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
)

// Plugin hooks manager/msg (ModeSerial) to answer delegated Factory Manager -> Bay Manager queries via manager.llm.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "manager/bay" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(mgrseam.BusKey),
		cordis.Require(mgrseam.LLMKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Optional(policyseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	llm, _ := cordis.MustUse[mgrseam.LLM](ctx, mgrseam.LLMKey)
	pol, _ := cordis.Use[policyseam.Service](ctx, policyseam.ServiceKey)
	_, err := ctx.Serial(mgrseam.EventMsg, func(_ *cordis.Context, payload any) error {
		msg, ok := payload.(*mgrseam.ManagerMsg)
		if !ok || msg.BayID == "" {
			return nil
		}
		runs, _ := eng.ListRuns(msg.BayID, 5)
		ctxData := map[string]any{
			"scope":        "bay:" + msg.BayID,
			"bay_id":       msg.BayID,
			"recent_runs":  runs,
			"run_count":    len(runs),
		}
		if pol != nil {
			if rec, err := pol.GetBay(msg.BayID); err == nil && rec != nil {
				ctxData["bay_status"] = rec.Status
				ctxData["trusted_branch"] = rec.TrustedBranch
			}
		}
		sysPrompt := fmt.Sprintf("You are the FaktriOS Bay Manager for bay %q. Summarize status clearly from the read-only context and never execute unapproved changes.", msg.BayID)
		reply, err := llm.Complete(sysPrompt, msg.Text, ctxData)
		if err != nil {
			return err
		}
		msg.Reply = reply
		return nil
	})
	return err
}
