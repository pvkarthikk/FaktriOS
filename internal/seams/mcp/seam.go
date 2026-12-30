// Package mcp defines the Sealed mcp.server capability seam (F18, N2).
// MCP callers are hard-capped at operator role and NEVER exposed approval or policy tools.
package mcp

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the Sealed MCP server inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "mcp.server"

// ToolSpec describes one exposed MCP tool.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	MinRole     string         `json:"min_role"` // strictly "viewer" or "operator" (never "approver" or "admin")
}

// Server exposes JSON-RPC 2.0 MCP tools capped at operator privilege (F18, N2).
type Server interface {
	Tools() []ToolSpec
	HandleJSONRPC(callerRole string, rawReq []byte) ([]byte, error)
	MaxAllowedRole() string
}
