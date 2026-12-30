// Package rollout defines the rollout.engine capability seam for staged wave rollouts (G7).
package rollout

import (
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the staged rollout engine inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "rollout.engine"

// Wave defines one rollout cohort of dependent bays.
type Wave struct {
	Index     int      `json:"index"`
	Name      string   `json:"name"`
	Bays      []string `json:"bays"`
	Soak      string   `json:"soak,omitempty"`
	StartedAt string   `json:"started_at,omitempty"`
	GreenAt   string   `json:"green_at,omitempty"`
	Status    string   `json:"status"` // pending, active, passed, failed, withdrawn
}

// Rollout tracks multi-wave delivery progress and auto-withdraw threshold.
type Rollout struct {
	ID          string `json:"id"`
	ProviderBay string `json:"provider_bay"`
	HandoffID   string `json:"handoff_id"`
	Status      string `json:"status"` // active, paused, completed, withdrawn
	ContinueOn  string `json:"continue_on"` // "green-receipt" (default) or "manual"
	WaveTimeout string `json:"wave_timeout,omitempty"`
	MaxFailed   int    `json:"max_failed"`
	// MaxFailedExplicit is false when only max_failure_pct was configured, preventing implicit max_failed=1 override.
	MaxFailedExplicit bool `json:"max_failed_explicit,omitempty"`
	// MaxFailedPct is the optional failure percentage limit (0-100) of the wave size; nil means unset.
	// A configured 0 is zero tolerance: any failed outcome stops the rollout.
	MaxFailedPct *float64 `json:"max_failure_pct,omitempty"`
	AutoWithdraw bool     `json:"auto_withdraw"`
	CurrentWave  int      `json:"current_wave"`
	Waves        []Wave   `json:"waves"`
	CreatedAt    string   `json:"created_at"`
}

// StartConfig specifies full rollout configuration for StartWithConfig.
type StartConfig struct {
	ProviderBay       string
	HandoffID         string
	Waves             []Wave
	ContinueOn        string // "green-receipt" (default) or "manual"
	WaveTimeout       string // default "24h"
	MaxFailed         int
	MaxFailedExplicit bool
	MaxFailedPct      *float64
	AutoWithdraw      bool
}

// ThresholdExceeded reports whether a wave's failure count OR percentage reached the configured limit.
// The wave size is the denominator; nothing is exceeded before any bad outcome (failed == 0).
func ThresholdExceeded(failed, waveSize, maxFailed int, maxPct *float64) bool {
	if failed <= 0 {
		return false
	}
	if maxFailed <= 0 {
		if maxPct == nil {
			maxFailed = 1
		}
	}
	if maxFailed > 0 && failed >= maxFailed {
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

// Configurer is implemented by engines supporting full rollout config (soak, manual mode, wave_timeout).
type Configurer interface {
	StartWithConfig(cfg StartConfig) (Rollout, error)
	Continue(rolloutID, actorID string) (Rollout, error)
	SetClock(now func() time.Time)
}

// Engine manages staged wave advancement and auto-withdraw on receipt failures.
type Engine interface {
	Start(providerBay, handoffID string, waves []Wave, maxFailed int, autoWithdraw bool) (Rollout, error)
	Advance(rolloutID string) (Rollout, error)
	Pause(rolloutID string) (Rollout, error)
	Withdraw(rolloutID, actorID, reason string) (Rollout, error)
	Status(rolloutID string) (*Rollout, error)
}
