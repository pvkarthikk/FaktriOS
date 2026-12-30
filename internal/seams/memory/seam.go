// Package memory defines the memory.store capability seam for 3-tier scoped memory (F20, R6, R7).
package memory

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the 3-tier scoped memory store inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "memory.store"

// MaxPinDays is the hard retention ceiling for pinned memory entries (R7).
const MaxPinDays = 365

// Entry represents a single episodic, semantic (fact), or procedural (playbook) memory record.
type Entry struct {
	ID          string   `json:"id"`
	BayID       string   `json:"bay_id"`
	Tier        string   `json:"tier"` // "episodic", "semantic", "procedural"
	Key         string   `json:"key"`
	Content     string   `json:"content"`
	Tainted     bool     `json:"tainted"`
	Active      bool     `json:"active"`
	PinnedUntil string   `json:"pinned_until,omitempty"`
	Shared      bool     `json:"shared"`
	ApprovedBy  string   `json:"approved_by,omitempty"`
	SourceIDs   []string `json:"source_ids,omitempty"`
	CreatedAt   string   `json:"created_at"`
}

// RecordRequest writes an episodic (or explicit) memory record with redaction and taint metadata.
type RecordRequest struct {
	BayID     string   `json:"bay_id"`
	Tier      string   `json:"tier"`
	Key       string   `json:"key"`
	Content   string   `json:"content"`
	Tainted   bool     `json:"tainted"`
	Shared    bool     `json:"shared"`
	SourceIDs []string `json:"source_ids,omitempty"`
}

// QueryOptions scopes a memory lookup. Sharing across bays is off by default (R7).
type QueryOptions struct {
	BayID           string
	Tier            string
	IncludeInactive bool
	IncludeShared   bool
}

// Store manages isolated 3-tier memory with taint propagation (R6) and retention/purge controls (R7).
type Store interface {
	Record(req RecordRequest) (Entry, error)
	SynthesizeFact(bayID, key, content string, episodeIDs []string) (Entry, error)
	SynthesizePlaybook(bayID, key, content string, sourceIDs []string) (Entry, error)
	Query(opts QueryOptions) ([]Entry, error)
	Get(id string) (*Entry, error)
	Pin(id string, days int, actorID string) (Entry, error)
	ApprovePlaybook(id, actorID string) (Entry, error)
	Forget(id, actorID string) error
	Purge(actorID string) (int64, error)
	SetSharing(enabled bool, actorID string) error
	SharingEnabled() bool
}
