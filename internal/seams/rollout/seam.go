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
	// MaxFailedPct is the optional failure percentage limit (0-100) of the wave size; nil means unset.
	// A configured 0 is zero tolerance: any failed outcome stops the rollout.
	MaxFailedPct *float64 `json:"max_failure_pct,omitempty"`
	AutoWithdraw bool  `json:"auto_withdraw"`
	CurrentWave int    `json:"current_wave"`
	Waves       []Wave `json:"waves"`
	CreatedAt   string `json:"created_at"`
}

// ThresholdExceeded reports whether a wave's failure count OR percentage reached the configured limit.
// The wave size is the denominator; nothing is exceeded before any bad outcome (failed == 0).
func ThresholdExceeded(failed, waveSize, maxFailed int, maxPct *float64) bool {
	if failed <= 0 {
		return false
	}
	if maxFailed <= 0 {
		maxFailed = 1
	}
	if failed >= maxFailed {
		return true
	}
	if maxPct != nil && waveSize > 0 {
		return float64(failed)*100/float64(waveSize) >= *maxPct
	}
	return false
}

// PctStarter is implemented by engines supporting a failure percentage threshold.
type PctStarter interface {
	StartWithPct(providerBay, handoffID string, waves []Wave, maxFailed int, maxPct *float64, autoWithdraw bool) (Rollout, error)
}

// Engine manages staged wave advancement and auto-withdraw on receipt failures.
type Engine interface {
	Start(providerBay, handoffID string, waves []Wave, maxFailed int, autoWithdraw bool) (Rollout, error)
	Advance(rolloutID string) (Rollout, error)
	Pause(rolloutID string) (Rollout, error)
	Withdraw(rolloutID, actorID, reason string) (Rollout, error)
	Status(rolloutID string) (*Rollout, error)
}
