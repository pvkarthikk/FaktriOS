// Package mcpserver implements the Sealed mcp.server Cordis plugin (F18, N2).
// Hard-capped at operator privilege: NO approval, policy-approve, or admin tools are ever exposed.
package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	mcpseam "github.com/pvkarthikk/FaktriOS/internal/seams/mcp"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
)

// Plugin is Sealed so no profile override can replace or disable the operator cap (AC-6.14).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "mcp/server" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	_, err := ctx.Provide(mcpseam.ServiceKey, &server{policy: pol, engine: eng})
	return err
}

type server struct {
	policy policyseam.Service
	engine engseam.Scheduler
}

func (*server) MaxAllowedRole() string { return string(authseam.RoleOperator) }

// Tools returns ONLY read/operator tools — deliberately omits ALL approval/policy/admin tools (F18, N2).
func (*server) Tools() []mcpseam.ToolSpec {
	return []mcpseam.ToolSpec{
		{Name: "list_bays", Description: "List registered bays", MinRole: "viewer"},
		{Name: "get_queue", Description: "Inspect bay assembly line queue", MinRole: "viewer"},
		{Name: "get_run_status", Description: "Inspect run detail and stage status", MinRole: "viewer"},
		{Name: "enqueue_run", Description: "Queue a task onto a bay assembly line (never approves gates)", MinRole: "operator"},
	}
}

type rpcReq struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params"`
}

func (s *server) HandleJSONRPC(callerRole string, rawReq []byte) ([]byte, error) {
	var req rpcReq
	if err := json.Unmarshal(rawReq, &req); err != nil {
		return nil, err
	}
	// F18/N2: Cap effective role at operator EVEN if caller presented admin/approver credentials!
	effRole := authseam.Role(strings.ToLower(strings.TrimSpace(callerRole)))
	if authseam.RoleRank(effRole) > authseam.RoleRank(authseam.RoleOperator) {
		effRole = authseam.RoleOperator
	}
	if effRole == "" {
		effRole = authseam.RoleViewer
	}

	reply := func(result any, errMsg string) ([]byte, error) {
		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID, "effective_role": string(effRole)}
		if errMsg != "" {
			resp["error"] = map[string]any{"code": -32003, "message": errMsg}
		} else {
			resp["result"] = result
		}
		return json.Marshal(resp)
	}

	switch req.Method {
	case "tools/list":
		return reply(map[string]any{"tools": s.Tools(), "max_role": s.MaxAllowedRole()}, "")
	case "tools/call":
		name, _ := req.Params["name"].(string)
		args, _ := req.Params["arguments"].(map[string]any)
		// Explicitly reject any approval/admin/policy tool attempt (N2).
		if strings.Contains(name, "approve") || strings.Contains(name, "policy") || strings.Contains(name, "admin") || strings.Contains(name, "recover") {
			return reply(nil, fmt.Sprintf("N2/F18: MCP server does not expose %q (hard-capped at operator role)", name))
		}
		switch name {
		case "list_bays":
			bays, err := s.policy.ListBays()
			if err != nil {
				return reply(nil, err.Error())
			}
			return reply(bays, "")
		case "get_queue":
			bay, _ := args["bay_id"].(string)
			qv, err := s.engine.QueueStatus(bay)
			if err != nil {
				return reply(nil, err.Error())
			}
			return reply(qv, "")
		case "get_run_status":
			rid, _ := args["run_id"].(string)
			r, err := s.engine.RunDetail(rid)
			if err != nil {
				return reply(nil, err.Error())
			}
			return reply(r, "")
		case "enqueue_run":
			if authseam.RoleRank(effRole) < authseam.RoleRank(authseam.RoleOperator) {
				return reply(nil, "operator role required for enqueue_run")
			}
			bay, _ := args["bay_id"].(string)
			r, err := s.engine.Enqueue(engseam.EnqueueRequest{BayID: bay, TriggerType: "mcp", InitiatorID: "svc_mcp"})
			if err != nil {
				return reply(nil, err.Error())
			}
			return reply(r, "")
		default:
			return reply(nil, fmt.Sprintf("unknown MCP tool %q", name))
		}
	default:
		return reply(nil, fmt.Sprintf("unsupported MCP method %q", req.Method))
	}
}
