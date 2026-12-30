// Package handoff defines the handoff.bus capability seam, canonical JCS serialization,
// and faktri.handoff/v1 envelope DTOs (F3-F5, G5, N3, N11, S7, S11).
package handoff

import (
	"bytes"
	"encoding/json"
	"sort"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the local/federated handoff bus inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "handoff.bus"

// EventEmit fires as a waterfall right before a handoff envelope is signed and persisted.
var EventEmit = cordis.EventSpec{
	Name: "handoff/emit",
	Mode: cordis.ModeWaterfall,
}

// EventIngest fires as a waterfall when an envelope arrives for dependent bay fan-out.
var EventIngest = cordis.EventSpec{
	Name: "handoff/ingest",
	Mode: cordis.ModeWaterfall,
}

// EventEmitted fires after a local envelope is signed and persisted.
var EventEmitted = cordis.EventSpec{
	Name: "handoff/emitted",
	Mode: cordis.ModeEmit,
}

// Envelope matches schemas/handoff-envelope.v1.schema.json strictly.
type Envelope struct {
	EnvelopeVersion     string          `json:"envelope_version"`
	HandoffID           string          `json:"handoff_id"`
	IdempotencyKey      string          `json:"idempotency_key"`
	Event               string          `json:"event"` // "release", "deploy", "withdraw"
	SupersedesHandoffID string          `json:"supersedes_handoff_id,omitempty"`
	Target              *Target         `json:"target,omitempty"`
	ExpiresAt           string          `json:"expires_at,omitempty"`
	Source              Source          `json:"source"`
	Contract            Contract        `json:"contract"`
	Payload             map[string]any  `json:"payload"`
	MigrationBrief      *MigrationBrief `json:"migration_brief,omitempty"`
	Provenance          *Provenance     `json:"provenance,omitempty"`
	Signature           *Signature      `json:"signature,omitempty"`
}

type Target struct {
	FactoryID string `json:"factory_id"`
	BayID     string `json:"bay_id,omitempty"`
}

type Source struct {
	FactoryID    string `json:"factory_id"`
	BayID        string `json:"bay_id"`
	RunID        string `json:"run_id"`
	EmittedAt    string `json:"emitted_at"`
	Epoch        int    `json:"epoch,omitempty"`
	Sequence     int64  `json:"sequence,omitempty"`
	CascadeDepth int    `json:"cascade_depth,omitempty"`
	RootRunID    string `json:"root_run_id,omitempty"`
	GitCommit    string `json:"git_commit,omitempty"`
	GitRef       string `json:"git_ref,omitempty"`
	ReleaseTag   string `json:"release_tag,omitempty"`
	External     bool   `json:"external,omitempty"`
}

type Contract struct {
	SchemaID      string `json:"schema_id"`
	SchemaVersion string `json:"schema_version"`
	PayloadSHA256 string `json:"payload_sha256"`
	AdapterKind   string `json:"adapter_kind,omitempty"`
	SpecSHA256    string `json:"spec_sha256,omitempty"`
}

type MigrationBrief struct {
	Breaking    bool              `json:"breaking"`
	Summary     string            `json:"summary"`
	AdapterKind string            `json:"adapter_kind,omitempty"`
	SchemaDiff  string            `json:"schema_diff,omitempty"`
	Changes     []MigrationChange `json:"changes,omitempty"`
}

type MigrationChange struct {
	Kind     string `json:"kind"`
	Symbol   string `json:"symbol"`
	Impact   string `json:"impact"` // "breaking", "non-breaking", "deprecation"
	Before   string `json:"before,omitempty"`
	After    string `json:"after,omitempty"`
	Guidance string `json:"guidance,omitempty"`
}

type Provenance struct {
	TriggerType string `json:"trigger_type,omitempty"`
	Trace       *Trace `json:"trace,omitempty"`
}

type Trace struct {
	TraceID string `json:"trace_id"`
	SpanID  string `json:"span_id,omitempty"`
}

type Signature struct {
	Algorithm string `json:"algorithm"` // "ed25519"
	KeyID     string `json:"key_id"`
	Value     string `json:"value"` // base64url
}

// EmitRequest asks the handoff bus to seal, sign, persist, and dispatch an envelope.
type EmitRequest struct {
	FactoryID           string
	BayID               string
	RunID               string
	RootRunID           string
	Event               string // "release", "deploy", "withdraw"
	SupersedesHandoffID string
	SchemaID            string
	SchemaVersion       string
	AdapterKind         string
	ReleaseTag          string
	External            bool
	Tainted             bool
	CascadeDepth        int
	Payload             map[string]any
	MigrationBrief      *MigrationBrief
	TriggerType         string
	DeferDelivery       bool
}

// Delivery records one dependent bay's processing of an envelope.
type Delivery struct {
	ID            string `json:"id"`
	HandoffID     string `json:"handoff_id"`
	TargetBayID   string `json:"target_bay_id"`
	Mode          string `json:"mode"`
	Status        string `json:"status"` // delivered, pending_approval, paused_queued, waiting_sync, filtered_out, schema_mismatch, withdrawn, stale_ignored, notified, rejected
	RunID         string `json:"run_id,omitempty"`
	ApprovalID    string `json:"approval_id,omitempty"`
	Tainted       bool   `json:"tainted"`
	CreatedAt     string `json:"created_at"`
}

// Bus emits, ingests, replays, and queries immutable handoff envelopes.
type Bus interface {
	Emit(req EmitRequest) (Envelope, []Delivery, error)
	Ingest(env Envelope, tainted bool) ([]Delivery, error)
	DeliverToBays(handoffID string, targetBays []string) ([]Delivery, error)
	Replay(handoffID string) ([]Delivery, error)
	Get(handoffID string) (*Envelope, error)
	Ledger(bayID string, limit int) ([]Envelope, error)
	Deliveries(handoffID string) ([]Delivery, error)
	Latest(providerBayID string) (*Envelope, error)
	LatestForConsumer(consumerBayID, providerBayID string) (*Envelope, error)
	ApproveDelivery(deliveryID, actorID string) (Delivery, error)
	RejectDelivery(deliveryID, actorID, reason string) (Delivery, error)
	MarkWithdrawn(handoffID string) error
	IsWithdrawn(handoffID string) bool
	DrainPausedLink(providerBayID, consumerBayID string) (int, error)
}

// CanonicalJSON implements deterministic RFC 8785 (JCS) canonical JSON encoding
// with lexicographically sorted object keys and no extraneous whitespace.
func CanonicalJSON(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var generic any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&generic); err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := writeCanonical(&buf, generic); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, _ := json.Marshal(k)
			buf.Write(kb)
			buf.WriteByte(':')
			if err := writeCanonical(buf, x[k]); err != nil {
				return err
			}
		}
		buf.WriteByte('}')
	case []any:
		buf.WriteByte('[')
		for i, item := range x {
			if i > 0 {
				buf.WriteByte(',')
			}
			if err := writeCanonical(buf, item); err != nil {
				return err
			}
		}
		buf.WriteByte(']')
	default:
		b, err := json.Marshal(x)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}
