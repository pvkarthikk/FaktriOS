// Package manager defines the manager.bus & manager.llm capability seams and
// manager/tool-call & manager/msg events (B4, B5, N6, N10, R9).
package manager

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

const (
	BusKey cordis.ServiceKey = "manager.bus"
	LLMKey cordis.ServiceKey = "manager.llm"
)

// EventToolCall fires as a waterfall around every manager tool invocation.
// Sealed plugins/manager/taint attaches with Prepend: true (N10, R9).
var EventToolCall = cordis.EventSpec{
	Name: "manager/tool-call",
	Mode: cordis.ModeWaterfall,
}

// EventMsg fires serially for FM <-> BM faktri.msg/v1 hierarchical delegation.
var EventMsg = cordis.EventSpec{
	Name: "manager/msg",
	Mode: cordis.ModeSerial,
}

// ToolCallPayload flows through manager/tool-call.
type ToolCallPayload struct {
	ThreadID     string
	ActorID      string // e.g. "svc_manager:factory" or "svc_manager:api-service"
	Autonomy     string // "supervised" or "autonomous"
	ToolName     string // "read_handoff", "read_logs", "read_pr", "read_remote_msg", "trigger_run", "approve", "policy_edit", "shell_exec", "fs_read", etc.
	Mutating     bool
	UntrustedSrc bool
	Args         map[string]any
	Result       any
	ResultRole   string // wrapped as "tool_data" by manager/taint (N10)
	Blocked      bool
	BlockReason  string
}

// ManagerMsg represents one faktri.msg/v1 message between Factory Manager and Bay Manager.
type ManagerMsg struct {
	MsgVersion string         `json:"msg_version"` // "faktri.msg/v1"
	ID         string         `json:"id"`
	ThreadID   string         `json:"thread_id"`
	From       string         `json:"from"` // "user", "svc_manager:factory", "svc_manager:<bay>"
	To         string         `json:"to"`
	BayID      string         `json:"bay_id,omitempty"`
	Text       string         `json:"text"`
	Reply      string         `json:"reply,omitempty"`
	Tainted    bool           `json:"tainted"`
	Meta       map[string]any `json:"meta,omitempty"`
	CreatedAt  string         `json:"created_at"`
}

// ChatRequest submits a user turn to Factory Manager (bayID=="") or a Bay Manager.
type ChatRequest struct {
	ThreadID   string
	UserID     string
	BayID      string
	Message    string
	Autonomy   string // default "supervised"
	NewThread  bool
	ClearTaint bool
}

// ChatResponse returns the manager reply and thread governance status.
type ChatResponse struct {
	ThreadID    string       `json:"thread_id"`
	ManagerID   string       `json:"manager_id"`
	Reply       string       `json:"reply"`
	Tainted     bool         `json:"tainted"`
	TaintReason string       `json:"taint_reason,omitempty"`
	Transcript  []ManagerMsg `json:"transcript,omitempty"`
}

// LLM is a swappable language model backend for managers.
type LLM interface {
	Complete(systemPrompt, userPrompt string, contextData map[string]any) (string, error)
}

// Bus orchestrates Factory Manager and Bay Manager chat threads, tools, and transcripts.
type Bus interface {
	SendChat(req ChatRequest) (ChatResponse, error)
	ExecuteTool(tc *ToolCallPayload) error
	ClearTaint(threadID, actorID string) error
	IsTainted(threadID string) (bool, string, error)
	MarkTainted(threadID, reason string) error
	Transcripts(threadID string) ([]ManagerMsg, error)
}
