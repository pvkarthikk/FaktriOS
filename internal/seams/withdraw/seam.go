// Package withdraw defines the withdraw.service capability seam (F7, N11, Q3, N13).
package withdraw

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the release withdrawal & rollback service inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "withdraw.service"

// Result summarizes a withdrawal cascade.
type Result struct {
	WithdrawHandoffID string   `json:"withdraw_handoff_id"`
	TargetHandoffID   string   `json:"target_handoff_id"`
	OriginBay         string   `json:"origin_bay"`
	CanceledRuns      []string `json:"canceled_runs,omitempty"`
	RollbackRuns      []string `json:"rollback_runs,omitempty"`
}

// Service validates origin authority (N11), cancels queued/in-flight runs (Q3), and triggers rollback stages.
type Service interface {
	Withdraw(originBay, handoffID, actorID, reason string) (Result, error)
}
