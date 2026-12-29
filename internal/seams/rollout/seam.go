// Package rollout defines the rollout.engine capability seam for staged wave rollouts (G7).
package rollout

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the staged rollout engine inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "rollout.engine"

// Wave defines one rollout cohort of dependent bays.
type Wave struct {
	Index  int      `json:"index"`
	Name   string   `json:"name"`
	Bays   []string `json:"bays"`
	Status string   `json:"status"` // pending, active, passed, failed, withdrawn
}

// Rollout tracks multi-wave delivery progress and auto-withdraw threshold.
type Rollout struct {
	ID          string `json:"id"`
	ProviderBay string `json:"provider_bay"`
	HandoffID   string `json:"handoff_id"`
	Status      string `json:"status"` // active, paused, completed, withdrawn
	MaxFailed   int    `json:"max_failed"`
	AutoWithdraw bool  `json:"auto_withdraw"`
	CurrentWave int    `json:"current_wave"`
	Waves       []Wave `json:"waves"`
	CreatedAt   string `json:"created_at"`
}

// Engine manages staged wave advancement and auto-withdraw on receipt failures.
type Engine interface {
	Start(providerBay, handoffID string, waves []Wave, maxFailed int, autoWithdraw bool) (Rollout, error)
	Advance(rolloutID string) (Rollout, error)
	Pause(rolloutID string) (Rollout, error)
	Withdraw(rolloutID, actorID, reason string) (Rollout, error)
	Status(rolloutID string) (*Rollout, error)
}
