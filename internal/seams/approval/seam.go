// Package approval defines the approval.service capability seam for combined reviews (R1, R13, S16, N7).
package approval

import (
	"errors"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the Sealed approval service inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "approval.service"

// ErrDigestConflict is returned (HTTP 409 Conflict, CLI exit 4) when an approval's bound_digest is stale or mismatched (S16).
var ErrDigestConflict = errors.New("approval bound_digest conflict (409)")

// ErrExpired is returned when an approval request has passed expires_at (S16, Q3).
var ErrExpired = errors.New("approval has expired")

// Approval represents a single governance gate record persisted in SQLite.
type Approval struct {
	ID             string   `json:"id"`
	RunID          string   `json:"run_id"`
	BayID          string   `json:"bay_id"`
	Environment    string   `json:"environment,omitempty"`
	Kind           string   `json:"kind"`   // "run_review", "handoff", "env_promote", "changeset"
	Status         string   `json:"status"` // "pending", "approved", "rejected", "expired"
	BoundDigest    string   `json:"bound_digest"`
	ProtectedPaths []string `json:"protected_paths,omitempty"`
	InitiatorIDs   []string `json:"initiator_ids,omitempty"`
	DecidedBy      string   `json:"decided_by,omitempty"`
	Note           string   `json:"note,omitempty"`
	ExpiresAt      string   `json:"expires_at"`
	CreatedAt      string   `json:"created_at"`
	DecidedAt      string   `json:"decided_at,omitempty"`
}

// CreateRequest opens a new combined approval gate bound to a content digest.
type CreateRequest struct {
	RunID          string
	BayID          string
	Environment    string
	Kind           string
	BoundDigest    string
	ProtectedPaths []string
	InitiatorIDs   []string
	TTL            time.Duration
}

// Service manages cryptographic digest-bound approvals and RBAC/self-approval enforcement.
type Service interface {
	CreateCombined(req CreateRequest) (Approval, error)
	Decide(approvalID, boundDigest, actorID string, approve bool, note string) (Approval, error)
	Get(approvalID string) (*Approval, error)
	GetForRun(runID string) (*Approval, error)
	List(bayID, status string) ([]Approval, error)
	VerifyBound(approvalID, expectedDigest string) error
	UpdateDigest(approvalID, newDigest string) error
	ExpireStale() (int, error)
}
