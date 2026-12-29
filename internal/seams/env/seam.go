// Package env defines the env.promoter capability seam for multi-environment promotion (F12).
package env

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the environment promotion engine inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "env.promoter"

// EnvState records the latest verified deployment for one (bay, environment).
type EnvState struct {
	BayID       string `json:"bay_id"`
	Environment string `json:"environment"`
	CommitOrRun string `json:"commit_or_run"`
	Status      string `json:"status"` // "passed", "failed"
	PromotedBy  string `json:"promoted_by"`
	UpdatedAt   string `json:"updated_at"`
}

// Promoter enforces promotes_from prerequisites and env-scoped approver checks (F12, N7).
type Promoter interface {
	RecordDeployment(bayID, environment, commitOrRun, status, actorID string) error
	Promote(bayID, commitOrRun, toEnv, actorID string) (EnvState, error)
	List(bayID string) ([]EnvState, error)
}
