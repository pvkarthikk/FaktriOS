// Package managerbay implements per-bay Manager message handling over manager/msg (B4, B5).
package managerbay

import (
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
)

// Plugin hooks manager/msg (ModeSerial) to answer delegated Factory Manager -> Bay Manager queries.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "manager/bay" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(mgrseam.BusKey),
		cordis.Require(engseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	_, err := ctx.Serial(mgrseam.EventMsg, func(_ *cordis.Context, payload any) error {
		msg, ok := payload.(*mgrseam.ManagerMsg)
		if !ok || msg.BayID == "" {
			return nil
		}
		runs, _ := eng.ListRuns(msg.BayID, 5)
		msg.Reply = fmt.Sprintf("[bay-manager:%s] Status summary (%d recent run(s)); acknowledged: %s", msg.BayID, len(runs), msg.Text)
		return nil
	})
	return err
}
