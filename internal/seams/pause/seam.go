// Package pause defines the Sealed pause.controller capability seam (F5, N14).
package pause

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the Sealed pause/resume controller inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "pause.controller"

// EventResumed fires after a pause scope is lifted; payload is the resumed scopeKey string.
var EventResumed = cordis.EventSpec{
	Name: "pause/resumed",
	Mode: cordis.ModeEmit,
}

// Scope represents one active pause record on factory, bay, or provider->consumer link.
type Scope struct {
	ScopeKey  string `json:"scope_key"` // "factory", "bay:<id>", "link:<provider>:<consumer>"
	PausedBy  string `json:"paused_by"`
	ActorRole string `json:"actor_role"` // "operator" or "admin" (N14: admin pause requires admin resume)
	Reason    string `json:"reason"`
	PausedAt  string `json:"paused_at"`
}

// Controller enforces pause/resume semantics and admin pause locks (N14).
type Controller interface {
	Pause(scopeKey, actorID, reason string) (Scope, error)
	Resume(scopeKey, actorID string) error
	IsPaused(scopeKey string) (*Scope, error)
	IsBayPaused(bayID string) (*Scope, error)
	IsLinkPaused(providerBay, consumerBay string) (*Scope, error)
	List() ([]Scope, error)
}
