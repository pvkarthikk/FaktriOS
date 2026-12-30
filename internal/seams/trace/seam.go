// Package trace defines the trace.recorder capability seam for root_run_id cascade trees (G10).
package trace

import (
	"crypto/sha256"
	"encoding/hex"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the cascade trace builder inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "trace.recorder"

// TraceIDFor derives the 32-hex-char trace ID per spec 03 §15:
// first 16 bytes of SHA-256("faktri-trace" || root_run_id), hex encoded.
func TraceIDFor(rootRunID string) string {
	sum := sha256.Sum256([]byte("faktri-trace" + rootRunID))
	return hex.EncodeToString(sum[:16])
}

// Node represents one hop in a trigger -> run -> handoff -> dependent run -> receipt cascade.
type Node struct {
	Kind      string `json:"kind"` // "run", "handoff", "receipt"
	ID        string `json:"id"`
	BayID     string `json:"bay_id"`
	Status    string `json:"status"`
	ParentID  string `json:"parent_id,omitempty"`
	Timestamp string `json:"timestamp"`
	Children  []Node `json:"children,omitempty"`
}

// CascadeTree is the complete execution tree rooted at root_run_id.
type CascadeTree struct {
	RootRunID string `json:"root_run_id"`
	TraceID   string `json:"trace_id"`
	Nodes     []Node `json:"nodes"`
}

// Recorder reconstructs cascade trees from runs, handoffs, and receipts.
type Recorder interface {
	Tree(rootRunID string) (CascadeTree, error)
	FormatASCII(tree CascadeTree) string
}
