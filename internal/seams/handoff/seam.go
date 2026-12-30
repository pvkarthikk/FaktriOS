// Package handoff defines the handoff.bus capability seam, canonical JCS serialization,
// and faktri.handoff/v1 envelope DTOs (F3-F5, G5, N3, N11, S7, S11).
package handoff

import (
	"bytes"
	"crypto/rand"
	"encoding/json"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/whenexpr"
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
	TriggerType string    `json:"trigger_type,omitempty"`
	Approver    *Approver `json:"approver,omitempty"`
	Trace       *Trace    `json:"trace,omitempty"`
}

// Approver binds the producer's human approval decision before envelope sealing (SPEC-11).
type Approver struct {
	PrincipalID    string `json:"principal_id"`
	DisplayName    string `json:"display_name,omitempty"`
	Role           string `json:"role"`
	AuthMethod     string `json:"auth_method"`
	ApprovedAt     string `json:"approved_at"`
	ApprovalID     string `json:"approval_id"`
	ApprovedDigest string `json:"approved_digest"`
	SelfApproved   bool   `json:"self_approved,omitempty"`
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
	Approver            *Approver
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

// EnvelopeToMap converts an Envelope into its canonical JSON object representation
// so deps[].map expressions can reference any field (e.g. $.source.bay_id, $.event, $.payload.*).
func EnvelopeToMap(env Envelope) map[string]any {
	raw, err := json.Marshal(env)
	if err != nil {
		return map[string]any{"event": env.Event, "payload": env.Payload}
	}
	var m map[string]any
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&m); err != nil || m == nil {
		return map[string]any{"event": env.Event, "payload": env.Payload}
	}
	return m
}

var envelopeRoots = map[string]bool{
	"envelope_version":      true,
	"handoff_id":            true,
	"idempotency_key":       true,
	"event":                 true,
	"supersedes_handoff_id": true,
	"target":                true,
	"expires_at":            true,
	"source":                true,
	"contract":              true,
	"migration_brief":       true,
	"provenance":            true,
	"signature":             true,
}

func firstPathSegment(path string) string {
	p := strings.TrimSpace(path)
	p = strings.TrimPrefix(p, "$.")
	p = strings.TrimPrefix(p, "$")
	p = strings.TrimPrefix(p, ".")
	if p == "" {
		return ""
	}
	for i, r := range p {
		if r == '.' || r == '[' {
			return p[:i]
		}
	}
	return p
}

// IsEnvelopeMetadataPath returns true when path targets top-level HandoffEnvelope metadata
// (e.g. $.source.bay_id, $.event, $.contract.schema_version) rather than $.payload.*.
func IsEnvelopeMetadataPath(path string) bool {
	return envelopeRoots[firstPathSegment(path)]
}

// ResolveEnvelopePath resolves a deps[].map JSONPath expression against the full HandoffEnvelope,
// with backwards-compatible fallback to env.Payload for bare payload shorthand paths like $.version.
func ResolveEnvelopePath(path string, env Envelope) (any, bool) {
	return ResolveEnvelopeMapPath(path, EnvelopeToMap(env), env.Payload)
}

// ResolveEnvelopeMapPath resolves a deps[].map JSONPath expression against a precomputed envelope map,
// falling back to payload only when the path does not target an explicit envelope root.
func ResolveEnvelopeMapPath(path string, envMap, payload map[string]any) (any, bool) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, false
	}
	if !strings.HasPrefix(p, "$") {
		p = "$." + p
	}
	if envMap != nil {
		if val, ok := whenexpr.ResolveJSONPath(p, envMap); ok {
			return val, true
		}
	}
	rootSeg := firstPathSegment(p)
	if rootSeg == "payload" || envelopeRoots[rootSeg] {
		return nil, false
	}
	if payload != nil {
		return whenexpr.ResolveJSONPath(p, payload)
	}
	return nil, false
}

// CanonicalJSON implements deterministic RFC 8785 (JCS) canonical JSON encoding
// with UTF-16 code-unit sorted object keys, no HTML escaping, and no extraneous whitespace.
func CanonicalJSON(v any) ([]byte, error) {
	raw, err := encodeJSONNoEscape(v)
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

func encodeJSONNoEscape(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	b := buf.Bytes()
	if len(b) > 0 && b[len(b)-1] == '\n' {
		b = b[:len(b)-1]
	}
	return b, nil
}

func compareUTF16(a, b string) int {
	ua := utf16.Encode([]rune(a))
	ub := utf16.Encode([]rune(b))
	n := len(ua)
	if len(ub) < n {
		n = len(ub)
	}
	for i := 0; i < n; i++ {
		if ua[i] < ub[i] {
			return -1
		}
		if ua[i] > ub[i] {
			return 1
		}
	}
	if len(ua) < len(ub) {
		return -1
	}
	if len(ua) > len(ub) {
		return 1
	}
	return 0
}

func formatCanonicalNumber(n json.Number) string {
	s := n.String()
	if i, err := strconv.ParseInt(s, 10, 64); err == nil {
		return strconv.FormatInt(i, 10)
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return s
	}
	if f == 0 {
		return "0"
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func writeCanonical(buf *bytes.Buffer, v any) error {
	switch x := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool {
			return compareUTF16(keys[i], keys[j]) < 0
		})
		buf.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				buf.WriteByte(',')
			}
			kb, err := encodeJSONNoEscape(k)
			if err != nil {
				return err
			}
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
	case json.Number:
		buf.WriteString(formatCanonicalNumber(x))
	default:
		b, err := encodeJSONNoEscape(x)
		if err != nil {
			return err
		}
		buf.Write(b)
	}
	return nil
}

const crockfordBase32 = "0123456789ABCDEFGHJKMNPQRSTVWXYZ"

var (
	ulidRegex         = regexp.MustCompile(`^[0-7][0-9A-HJKMNP-TV-Z]{25}$`)
	legacyHandoffRe   = regexp.MustCompile(`^ho_[A-Za-z0-9_-]+$`)
)

// NewULID generates a canonical 26-character uppercase Crockford Base32 ULID
// (48-bit Unix millisecond timestamp + 80 bits of cryptographic randomness).
func NewULID() string {
	var raw [16]byte
	ms := uint64(time.Now().UnixMilli())
	raw[0] = byte(ms >> 40)
	raw[1] = byte(ms >> 32)
	raw[2] = byte(ms >> 24)
	raw[3] = byte(ms >> 16)
	raw[4] = byte(ms >> 8)
	raw[5] = byte(ms)
	_, _ = rand.Read(raw[6:])

	var out [26]byte
	out[0] = crockfordBase32[(raw[0]&224)>>5]
	out[1] = crockfordBase32[raw[0]&31]
	out[2] = crockfordBase32[(raw[1]&248)>>3]
	out[3] = crockfordBase32[((raw[1]&7)<<2)|((raw[2]&192)>>6)]
	out[4] = crockfordBase32[(raw[2]&62)>>1]
	out[5] = crockfordBase32[((raw[2]&1)<<4)|((raw[3]&240)>>4)]
	out[6] = crockfordBase32[((raw[3]&15)<<1)|((raw[4]&128)>>7)]
	out[7] = crockfordBase32[(raw[4]&124)>>2]
	out[8] = crockfordBase32[((raw[4]&3)<<3)|((raw[5]&224)>>5)]
	out[9] = crockfordBase32[raw[5]&31]
	out[10] = crockfordBase32[(raw[6]&248)>>3]
	out[11] = crockfordBase32[((raw[6]&7)<<2)|((raw[7]&192)>>6)]
	out[12] = crockfordBase32[(raw[7]&62)>>1]
	out[13] = crockfordBase32[((raw[7]&1)<<4)|((raw[8]&240)>>4)]
	out[14] = crockfordBase32[((raw[8]&15)<<1)|((raw[9]&128)>>7)]
	out[15] = crockfordBase32[(raw[9]&124)>>2]
	out[16] = crockfordBase32[((raw[9]&3)<<3)|((raw[10]&224)>>5)]
	out[17] = crockfordBase32[raw[10]&31]
	out[18] = crockfordBase32[(raw[11]&248)>>3]
	out[19] = crockfordBase32[((raw[11]&7)<<2)|((raw[12]&192)>>6)]
	out[20] = crockfordBase32[(raw[12]&62)>>1]
	out[21] = crockfordBase32[((raw[12]&1)<<4)|((raw[13]&240)>>4)]
	out[22] = crockfordBase32[((raw[13]&15)<<1)|((raw[14]&128)>>7)]
	out[23] = crockfordBase32[(raw[14]&124)>>2]
	out[24] = crockfordBase32[((raw[14]&3)<<3)|((raw[15]&224)>>5)]
	out[25] = crockfordBase32[raw[15]&31]
	return string(out[:])
}

// IsValidULID reports whether id is a canonical 26-character uppercase Crockford Base32 ULID.
func IsValidULID(id string) bool {
	return ulidRegex.MatchString(id)
}

// IsLegacyHandoffID reports whether id matches the pre-ULID persisted format (ho_*)
// retained solely for reading and replaying historical ledger records (SPEC-10).
func IsLegacyHandoffID(id string) bool {
	return legacyHandoffRe.MatchString(id)
}
