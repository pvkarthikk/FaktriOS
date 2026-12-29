// Package audit defines the audit.log capability seam and audit/append waterfall (S17).
package audit

import (
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the tamper-evident hash-chained audit service.
const ServiceKey cordis.ServiceKey = "audit.log"

// EventAppend fires as a waterfall before each event is hashed and persisted.
// Sealed redaction plugins attach with Prepend: true.
var EventAppend = cordis.EventSpec{
	Name: "audit/append",
	Mode: cordis.ModeWaterfall,
}

// Event is one immutable row in audit_events.
type Event struct {
	Seq         int64  `json:"seq"`
	Timestamp   string `json:"ts"`
	ActorID     string `json:"actor_id"`
	ActorRole   string `json:"actor_role"`
	Action      string `json:"action"`
	Target      string `json:"target"`
	PayloadJSON string `json:"payload_json"`
	PrevHash    string `json:"prev_hash"`
	Hash        string `json:"hash"`
}

// Filter scopes audit queries.
type Filter struct {
	ActorID string
	Action  string
	Since   time.Time
	Limit   int
}

// Checkpoint is an Ed25519-signed anchor over the latest audit chain head.
type Checkpoint struct {
	ID        int64  `json:"id"`
	Seq       int64  `json:"seq"`
	EventHash string `json:"event_hash"`
	KeyID     string `json:"key_id"`
	Signature string `json:"signature"`
	CreatedAt string `json:"created_at"`
}

// VerifyResult reports chain and checkpoint verification status.
type VerifyResult struct {
	Valid            bool   `json:"valid"`
	EventsChecked    int    `json:"events_checked"`
	CheckpointsOK    int    `json:"checkpoints_ok"`
	BrokenSeq        int64  `json:"broken_seq,omitempty"`
	FailureReason    string `json:"failure_reason,omitempty"`
	HeadHash         string `json:"head_hash,omitempty"`
}

// Service manages the append-only hash-chained audit log.
type Service interface {
	Append(actorID, actorRole, action, target string, detail map[string]any) (Event, error)
	List(f Filter) ([]Event, error)
	Verify() (VerifyResult, error)
	CreateCheckpoint() (Checkpoint, error)
	LatestCheckpoint() (*Checkpoint, error)
}
