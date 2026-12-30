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

// ErrRoleNotAuthorized is returned when an approval does not cover the requested stage role (SPEC-31).
var ErrRoleNotAuthorized = errors.New("approval does not authorize stage role (403)")

// Canonical approval subject kinds.
const (
	SubjectRunReview           = "run_review"
	SubjectStageGate           = "stage_gate"
	SubjectHandoffDelivery     = "handoff_delivery"
	SubjectEnvPromotion        = "env_promotion"
	SubjectProtectedPathChange = "protected_path_change"
	SubjectChangeSetReview     = "change_set_review"
)

// IsValidSubjectKind reports whether kind is a canonical subject kind or supported legacy alias.
func IsValidSubjectKind(kind string) bool {
	switch kind {
	case SubjectRunReview, SubjectStageGate, SubjectHandoffDelivery,
		SubjectEnvPromotion, SubjectProtectedPathChange, SubjectChangeSetReview,
		"handoff", "env_promote", "changeset":
		return true
	default:
		return false
	}
}

// IsChangeSetKind reports whether kind denotes a linked change-set bundle review.
func IsChangeSetKind(kind string) bool {
	return kind == SubjectChangeSetReview || kind == "changeset"
}

// Approval represents a single governance gate record persisted in SQLite.
type Approval struct {
	ID              string   `json:"id"`
	RunID           string   `json:"run_id"`
	BayID           string   `json:"bay_id"`
	Environment     string   `json:"environment,omitempty"`
	Kind            string   `json:"kind"`   // "run_review", "stage_gate", "handoff_delivery", "env_promotion", "protected_path_change", "change_set_review"
	Status          string   `json:"status"` // "pending", "approved", "rejected", "expired"
	BoundDigest     string   `json:"bound_digest"`
	ProtectedPaths  []string `json:"protected_paths,omitempty"`
	InitiatorIDs    []string `json:"initiator_ids,omitempty"`
	AuthorizedRoles []string `json:"authorized_roles,omitempty"`
	MemberBays      []string `json:"member_bays,omitempty"`
	DecidedBy       string   `json:"decided_by,omitempty"`
	ApproverRole    string   `json:"approver_role,omitempty"`
	AuthMethod      string   `json:"auth_method,omitempty"`
	SelfApproved    bool     `json:"self_approved,omitempty"`
	Note            string   `json:"note,omitempty"`
	ExpiresAt       string   `json:"expires_at"`
	CreatedAt       string   `json:"created_at"`
	DecidedAt       string   `json:"decided_at,omitempty"`
}

// CreateRequest opens a new combined approval gate bound to a content digest.
type CreateRequest struct {
	RunID           string
	BayID           string
	Environment     string
	Kind            string
	BoundDigest     string
	ProtectedPaths  []string
	InitiatorIDs    []string
	AuthorizedRoles []string
	MemberBays      []string
	TTL             time.Duration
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

// RoleBoundVerifier is implemented by approval services enforcing authorized_roles on combined reviews (SPEC-31).
type RoleBoundVerifier interface {
	VerifyBoundForRole(approvalID, expectedDigest, role string) error
}
