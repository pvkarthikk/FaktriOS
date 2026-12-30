// Package changeset defines the changeset.coordinator capability seam for linked cross-bay PRs (G6).
package changeset

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the linked change set coordinator inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "changeset.coordinator"

// Member tracks one bay's linked PR inside a ChangeSet.
type Member struct {
	BayID      string `json:"bay_id"`
	RunID      string `json:"run_id,omitempty"`
	BranchName string `json:"branch_name"`
	PRURL      string `json:"pr_url"`
	OrderIndex int    `json:"order_index"`
	Status     string `json:"status"` // "pr_opened", "merged", "failed", "aborted"
}

// ChangeSet coordinates linked PRs across 2+ bays with bundle approval and strict dependency-order merge (G6).
type ChangeSet struct {
	ID              string   `json:"id"`
	Title           string   `json:"title"`
	CreatedBy       string   `json:"created_by"`
	Status          string   `json:"status"` // "open", "approved", "merged", "aborted", "failed"
	ApprovalID      string   `json:"approval_id"`
	BoundDigest     string   `json:"bound_digest"`
	Members         []Member `json:"members"`
	ReleasesEmitted int      `json:"releases_emitted"`
	AbortReason     string   `json:"abort_reason,omitempty"`
	CreatedAt       string   `json:"created_at"`
	UpdatedAt       string   `json:"updated_at"`
}

// CreateRequest opens linked PRs across two or more registered bays.
type CreateRequest struct {
	Title     string         `json:"title"`
	CreatedBy string         `json:"created_by"`
	Bays      []string       `json:"bays"`
	Inputs    map[string]any `json:"inputs,omitempty"`
}

// Coordinator manages atomic multi-bay change sets (G6).
type Coordinator interface {
	Create(req CreateRequest) (ChangeSet, error)
	ApproveBundle(changesetID, boundDigest, actorID, note string) (ChangeSet, error)
	MergeInOrder(changesetID, actorID string, simulateFailBay ...string) (ChangeSet, error)
	Status(changesetID string) (*ChangeSet, error)
	List() ([]ChangeSet, error)
	Abort(changesetID, actorID, reason string) (ChangeSet, error)
}
