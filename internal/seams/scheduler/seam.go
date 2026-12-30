// Package scheduler defines the scheduler.cron capability seam for background cron triggers,
// approval reminders, daily digests, and external watcher polling (K14, F14).
package scheduler

import (
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the background scheduler inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "scheduler.cron"

// TickSummary reports actions taken during a single scheduler tick.
type TickSummary struct {
	CronRunsEnqueued int `json:"cron_runs_enqueued"`
	RemindersSent    int `json:"reminders_sent"`
	DigestSent       bool `json:"digest_sent"`
	WatchersPolled   int `json:"watchers_polled"`
}

// Service runs periodic background cron triggers, reminders, daily digests, and external watcher polls.
type Service interface {
	Start(interval time.Duration)
	Stop()
	Running() bool
	TickNow(now time.Time) TickSummary
	MatchesCron(expr string, t time.Time) (bool, error)
}
