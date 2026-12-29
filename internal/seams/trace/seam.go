// Package trace defines the trace.recorder capability seam for root_run_id cascade trees (G10).
package trace

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the cascade trace builder inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "trace.recorder"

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
