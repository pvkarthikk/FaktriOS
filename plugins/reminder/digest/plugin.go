// Package reminderdigest implements F14 approval reminders and daily digest summaries.
package reminderdigest

import (
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	chseam "github.com/pvkarthikk/FaktriOS/internal/seams/channel"
)

// ServiceKey names the reminder & daily digest dispatcher inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "reminder.digest"

// Service sends pending approval reminders and compiles daily digests (F14).
type Service interface {
	SendPendingReminders(targets []string) (int, error)
	BuildDailyDigest() (string, error)
}

// Plugin provides reminder.digest.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "reminder/digest" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(appseam.ServiceKey),
		cordis.Require(chseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	ch, _ := cordis.MustUse[chseam.Registry](ctx, chseam.ServiceKey)
	_, err := ctx.Provide(ServiceKey, &svc{approv: ap, channels: ch})
	return err
}

type svc struct {
	approv   appseam.Service
	channels chseam.Registry
}

func (s *svc) SendPendingReminders(targets []string) (int, error) {
	pending, err := s.approv.List("", "pending")
	if err != nil {
		return 0, err
	}
	for _, a := range pending {
		s.channels.Notify(targets, chseam.Notification{
			Event:   "on_approval_needed",
			BayID:   a.BayID,
			RunID:   a.RunID,
			Summary: fmt.Sprintf("Reminder: pending approval %s for bay %s (expires %s)", a.ID, a.BayID, a.ExpiresAt),
		})
	}
	return len(pending), nil
}

func (s *svc) BuildDailyDigest() (string, error) {
	pending, err := s.approv.List("", "pending")
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("FaktriOS Daily Digest: %d pending approval(s)", len(pending)), nil
}
