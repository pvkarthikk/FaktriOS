// Package channel defines the channel.registry capability seam for triggers and notification sinks (B9, B11).
package channel

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the trigger and notifier registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "channel.registry"

// Notification is a redacted outbound event sent to configured sinks.
type Notification struct {
	Event   string         `json:"event"` // on_release, on_failure, on_approval_needed, on_withdraw
	BayID   string         `json:"bay_id"`
	RunID   string         `json:"run_id,omitempty"`
	Summary string         `json:"summary"`
	Detail  map[string]any `json:"detail,omitempty"`
}

// Notifier delivers a notification to one channel sink (cli:stdout, webhook, slack, discord, telegram).
type Notifier interface {
	Kind() string
	Send(target string, n Notification) error
}

// Trigger evaluates or fires a bay trigger (cron, git poll, webhook).
type Trigger interface {
	Kind() string
	PollOnce(bayID string) (triggered int, err error)
}

// Registry stores active trigger and notifier plugins with reversible registration.
type Registry interface {
	RegisterNotifier(n Notifier) cordis.Disposer
	RegisterTrigger(t Trigger) cordis.Disposer
	Notify(targets []string, n Notification) []error
	PollTriggers(kind, bayID string) (int, error)
	NotifierKinds() []string
	TriggerKinds() []string
}
