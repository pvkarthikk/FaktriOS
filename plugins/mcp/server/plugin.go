// Package mcpserver implements the Sealed mcp.server Cordis plugin (F18, N2, K6).
// Implements the full MCP 2024-11-05 JSON-RPC 2.0 handshake and exposes 22 real viewer/operator tools.
// Hard-capped at operator privilege: NO approval, policy-approve, trust, restore, purge, or admin tools exist.
package mcpserver

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	docseam "github.com/pvkarthikk/FaktriOS/internal/seams/doctor"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	graphseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	mcpseam "github.com/pvkarthikk/FaktriOS/internal/seams/mcp"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	metricsseam "github.com/pvkarthikk/FaktriOS/internal/seams/metrics"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
)

const protocolVersion = "2024-11-05"

// Plugin is Sealed so no profile override can replace or disable the operator cap (AC-6.14).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "mcp/server" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Optional(graphseam.ServiceKey),
		cordis.Optional(mseam.LoaderKey),
		cordis.Optional(mseam.ValidatorKey),
		cordis.Optional(cseam.ServiceKey),
		cordis.Optional(metricsseam.ServiceKey),
		cordis.Optional(traceseam.ServiceKey),
		cordis.Optional(rcseam.ServiceKey),
		cordis.Optional(hoseam.ServiceKey),
		cordis.Optional(pfseam.ServiceKey),
		cordis.Optional(docseam.ServiceKey),
		cordis.Optional(auditseam.ServiceKey),
		cordis.Optional(mgrseam.BusKey),
		cordis.Optional(tplseam.ServiceKey),
		cordis.Optional(memseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	gr, _ := cordis.Use[graphseam.Service](ctx, graphseam.ServiceKey)
	ldr, _ := cordis.Use[mseam.Loader](ctx, mseam.LoaderKey)
	val, _ := cordis.Use[mseam.Validator](ctx, mseam.ValidatorKey)
	creg, _ := cordis.Use[cseam.Registry](ctx, cseam.ServiceKey)
	mc, _ := cordis.Use[metricsseam.Collector](ctx, metricsseam.ServiceKey)
	tr, _ := cordis.Use[traceseam.Recorder](ctx, traceseam.ServiceKey)
	rc, _ := cordis.Use[rcseam.Ledger](ctx, rcseam.ServiceKey)
	hb, _ := cordis.Use[hoseam.Bus](ctx, hoseam.ServiceKey)
	pf, _ := cordis.Use[pfseam.Runner](ctx, pfseam.ServiceKey)
	doc, _ := cordis.Use[docseam.Service](ctx, docseam.ServiceKey)
	aud, _ := cordis.Use[auditseam.Service](ctx, auditseam.ServiceKey)
	mgr, _ := cordis.Use[mgrseam.Bus](ctx, mgrseam.BusKey)
	tpl, _ := cordis.Use[tplseam.Catalog](ctx, tplseam.ServiceKey)
	mem, _ := cordis.Use[memseam.Store](ctx, memseam.ServiceKey)

	_, err := ctx.Provide(mcpseam.ServiceKey, &server{
		ctx:       ctx,
		policy:    pol,
		engine:    eng,
		graph:     gr,
		loader:    ldr,
		validator: val,
		contracts: creg,
		metrics:   mc,
		trace:     tr,
		receipts:  rc,
		handoffs:  hb,
		preflight: pf,
		doctor:    doc,
		audit:     aud,
		managers:  mgr,
		templates: tpl,
		memory:    mem,
	})
	return err
}

type server struct {
	ctx       *cordis.Context
	policy    policyseam.Service
	engine    engseam.Scheduler
	graph     graphseam.Service
	loader    mseam.Loader
	validator mseam.Validator
	contracts cseam.Registry
	metrics   metricsseam.Collector
	trace     traceseam.Recorder
	receipts  rcseam.Ledger
	handoffs  hoseam.Bus
	preflight pfseam.Runner
	doctor    docseam.Service
	audit     auditseam.Service
	managers  mgrseam.Bus
	templates tplseam.Catalog
	memory    memseam.Store
}

func (s *server) graphService() graphseam.Service {
	if s.graph != nil {
		return s.graph
	}
	if v, ok := cordis.Use[graphseam.Service](s.ctx, graphseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) manifestLoader() mseam.Loader {
	if s.loader != nil {
		return s.loader
	}
	if v, ok := cordis.Use[mseam.Loader](s.ctx, mseam.LoaderKey); ok {
		return v
	}
	return nil
}

func (s *server) manifestValidator() mseam.Validator {
	if s.validator != nil {
		return s.validator
	}
	if v, ok := cordis.Use[mseam.Validator](s.ctx, mseam.ValidatorKey); ok {
		return v
	}
	return nil
}

func (s *server) contractRegistry() cseam.Registry {
	if s.contracts != nil {
		return s.contracts
	}
	if v, ok := cordis.Use[cseam.Registry](s.ctx, cseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) metricsCollector() metricsseam.Collector {
	if s.metrics != nil {
		return s.metrics
	}
	if v, ok := cordis.Use[metricsseam.Collector](s.ctx, metricsseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) traceRecorder() traceseam.Recorder {
	if s.trace != nil {
		return s.trace
	}
	if v, ok := cordis.Use[traceseam.Recorder](s.ctx, traceseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) receiptLedger() rcseam.Ledger {
	if s.receipts != nil {
		return s.receipts
	}
	if v, ok := cordis.Use[rcseam.Ledger](s.ctx, rcseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) handoffBus() hoseam.Bus {
	if s.handoffs != nil {
		return s.handoffs
	}
	if v, ok := cordis.Use[hoseam.Bus](s.ctx, hoseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) preflightRunner() pfseam.Runner {
	if s.preflight != nil {
		return s.preflight
	}
	if v, ok := cordis.Use[pfseam.Runner](s.ctx, pfseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) doctorService() docseam.Service {
	if s.doctor != nil {
		return s.doctor
	}
	if v, ok := cordis.Use[docseam.Service](s.ctx, docseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) auditService() auditseam.Service {
	if s.audit != nil {
		return s.audit
	}
	if v, ok := cordis.Use[auditseam.Service](s.ctx, auditseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) managerBus() mgrseam.Bus {
	if s.managers != nil {
		return s.managers
	}
	if v, ok := cordis.Use[mgrseam.Bus](s.ctx, mgrseam.BusKey); ok {
		return v
	}
	return nil
}

func (s *server) templateCatalog() tplseam.Catalog {
	if s.templates != nil {
		return s.templates
	}
	if v, ok := cordis.Use[tplseam.Catalog](s.ctx, tplseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (s *server) memoryStore() memseam.Store {
	if s.memory != nil {
		return s.memory
	}
	if v, ok := cordis.Use[memseam.Store](s.ctx, memseam.ServiceKey); ok {
		return v
	}
	return nil
}

func (*server) MaxAllowedRole() string { return string(authseam.RoleOperator) }

func objSchema(props map[string]any, required ...string) map[string]any {
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{
		"type":       "object",
		"properties": props,
	}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func strProp(desc string) map[string]any {
	return map[string]any{"type": "string", "description": desc}
}

func intProp(desc string) map[string]any {
	return map[string]any{"type": "integer", "description": desc}
}

// Tools returns 22 viewer/operator tools — deliberately omits ALL approval/policy/admin/trust/restore/purge tools (F18, N2, K6).
func (*server) Tools() []mcpseam.ToolSpec {
	return []mcpseam.ToolSpec{
		{Name: "list_bays", Description: "List registered bays", MinRole: "viewer", InputSchema: objSchema(nil)},
		{Name: "get_bay", Description: "Get details for a single registered bay", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Bay ID")}, "bay_id")},
		{Name: "validate_manifest", Description: "Validate a faktri.yml file offline", MinRole: "viewer", InputSchema: objSchema(map[string]any{"path": strProp("Path to faktri.yml"), "tier": strProp("Tier: all or v1-core")}, "path")},
		{Name: "get_graph", Description: "Render the cross-bay dependency DAG as ASCII/JSON", MinRole: "viewer", InputSchema: objSchema(map[string]any{"format": strProp("ascii, mermaid, dot, or json")})},
		{Name: "plan_cascade", Description: "Preview downstream cascade triggered by a provider bay event", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Provider bay ID"), "event": strProp("Event name (default release)")}, "bay_id")},
		{Name: "check_contracts", Description: "Compare base and candidate contract specs (OpenAPI, protobuf, GraphQL, TS)", MinRole: "viewer", InputSchema: objSchema(map[string]any{"adapter": strProp("Adapter kind"), "base_path": strProp("Base spec path"), "next_path": strProp("Candidate spec path")}, "base_path", "next_path")},
		{Name: "get_queue", Description: "Inspect bay assembly line queue", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Bay ID")}, "bay_id")},
		{Name: "list_runs", Description: "List recent runs for a bay (or all bays)", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Optional bay ID"), "limit": intProp("Max rows (default 20)")})},
		{Name: "get_run_status", Description: "Inspect run detail and stage status", MinRole: "viewer", InputSchema: objSchema(map[string]any{"run_id": strProp("Run ID")}, "run_id")},
		{Name: "get_run_logs", Description: "Fetch redacted logs for a run or stage", MinRole: "viewer", InputSchema: objSchema(map[string]any{"run_id": strProp("Run ID"), "stage_id": strProp("Optional stage ID")}, "run_id")},
		{Name: "get_metrics", Description: "Fetch daily run counts and spend summary for a bay", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Bay ID")}, "bay_id")},
		{Name: "get_trace", Description: "Fetch cascade execution tree rooted at root_run_id", MinRole: "viewer", InputSchema: objSchema(map[string]any{"root_run_id": strProp("Root run ID")}, "root_run_id")},
		{Name: "get_release_badge", Description: "Generate shareable release status badge line", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Provider bay ID"), "release_ref": strProp("Release tag or ref")}, "bay_id")},
		{Name: "list_handoffs", Description: "List signed handoff envelopes from the ledger", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Optional bay ID"), "limit": intProp("Max rows (default 20)")})},
		{Name: "list_templates", Description: "List curated composable bay templates", MinRole: "viewer", InputSchema: objSchema(nil)},
		{Name: "query_memory", Description: "Query bay-scoped 3-tier memory entries", MinRole: "viewer", InputSchema: objSchema(map[string]any{"bay_id": strProp("Bay ID"), "tier": strProp("episodic, semantic, or procedural")}, "bay_id")},
		{Name: "run_doctor", Description: "Run parallel diagnostic health checks (read-only)", MinRole: "viewer", InputSchema: objSchema(nil)},
		{Name: "verify_audit", Description: "Verify tamper-evident hash chain and checkpoints", MinRole: "viewer", InputSchema: objSchema(nil)},
		{Name: "enqueue_run", Description: "Queue a task onto a bay assembly line (never approves gates)", MinRole: "operator", InputSchema: objSchema(map[string]any{"bay_id": strProp("Bay ID"), "mode": strProp("queue (default) or parallel")}, "bay_id")},
		{Name: "simulate_run", Description: "Run a zero-secret dry-run simulation stopping before side effects (N12)", MinRole: "operator", InputSchema: objSchema(map[string]any{"bay_id": strProp("Bay ID")}, "bay_id")},
		{Name: "preflight_bay", Description: "Run zero-secret downstream pre-flight checks for a provider bay (G3)", MinRole: "operator", InputSchema: objSchema(map[string]any{"bay_id": strProp("Provider bay ID"), "ref": strProp("Candidate ref")}, "bay_id")},
		{Name: "send_chat", Description: "Send a message to the Factory Manager or a Bay Manager (never approves gates)", MinRole: "operator", InputSchema: objSchema(map[string]any{"bay_id": strProp("Optional bay ID"), "thread_id": strProp("Optional thread ID"), "message": strProp("Chat message")}, "message")},
	}
}

type rpcReq struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      any            `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params"`
}

func (s *server) loadRegisteredManifests() ([]*mseam.LoadedManifest, error) {
	ldr := s.manifestLoader()
	if ldr == nil {
		return nil, fmt.Errorf("manifest loader unavailable")
	}
	bays, err := s.policy.ListBays()
	if err != nil {
		return nil, err
	}
	var out []*mseam.LoadedManifest
	for _, b := range bays {
		if strings.TrimSpace(b.ManifestYAML) == "" {
			continue
		}
		if lm, err := ldr.LoadBytes(b.ManifestPath, []byte(b.ManifestYAML)); err == nil {
			out = append(out, lm)
		}
	}
	return out, nil
}

func (s *server) HandleJSONRPC(callerRole string, rawReq []byte) ([]byte, error) {
	var req rpcReq
	if err := json.Unmarshal(rawReq, &req); err != nil {
		return nil, err
	}

	// JSON-RPC 2.0 notifications (including notifications/initialized) produce NO response frame.
	if strings.HasPrefix(req.Method, "notifications/") && req.ID == nil {
		return nil, nil
	}

	// F18/N2: Cap effective role at operator EVEN if caller presented admin/approver credentials!
	effRole := authseam.Role(strings.ToLower(strings.TrimSpace(callerRole)))
	if authseam.RoleRank(effRole) > authseam.RoleRank(authseam.RoleOperator) {
		effRole = authseam.RoleOperator
	}
	if effRole == "" {
		effRole = authseam.RoleViewer
	}

	reply := func(result any, code int, errMsg string) ([]byte, error) {
		resp := map[string]any{"jsonrpc": "2.0", "id": req.ID, "effective_role": string(effRole)}
		if errMsg != "" {
			resp["error"] = map[string]any{"code": code, "message": errMsg}
		} else {
			resp["result"] = result
		}
		return json.Marshal(resp)
	}

	replyTool := func(val any, err error) ([]byte, error) {
		if err != nil {
			return reply(map[string]any{
				"content": []map[string]any{{"type": "text", "text": err.Error()}},
				"isError": true,
			}, 0, "")
		}
		txtBytes, _ := json.MarshalIndent(val, "", "  ")
		return reply(map[string]any{
			"content": []map[string]any{{"type": "text", "text": string(txtBytes)}},
			"isError": false,
		}, 0, "")
	}

	switch req.Method {
	case "initialize":
		clientProto, _ := req.Params["protocolVersion"].(string)
		if clientProto == "" {
			clientProto = protocolVersion
		}
		return reply(map[string]any{
			"protocolVersion": protocolVersion,
			"capabilities": map[string]any{
				"tools":     map[string]any{"listChanged": false},
				"resources": map[string]any{"subscribe": false, "listChanged": false},
				"prompts":   map[string]any{"listChanged": false},
			},
			"serverInfo": map[string]any{
				"name":    "faktrios",
				"version": "1.3.2",
			},
			"instructions": fmt.Sprintf("FaktriOS MCP server (operator-capped per N2/F18; client protocol=%s). Approvals and admin actions are intentionally disabled.", clientProto),
		}, 0, "")

	case "ping":
		return reply(map[string]any{}, 0, "")

	case "prompts/list":
		return reply(map[string]any{"prompts": []any{}}, 0, "")

	case "resources/list":
		return reply(map[string]any{
			"resources": []map[string]any{
				{"uri": "faktri://bays", "name": "Registered Bays", "mimeType": "application/json"},
				{"uri": "faktri://audit/verify", "name": "Audit Chain Status", "mimeType": "application/json"},
			},
		}, 0, "")

	case "resources/read":
		uri, _ := req.Params["uri"].(string)
		switch uri {
		case "faktri://bays":
			bays, err := s.policy.ListBays()
			if err != nil {
				return reply(nil, -32000, err.Error())
			}
			b, _ := json.MarshalIndent(bays, "", "  ")
			return reply(map[string]any{"contents": []map[string]any{{"uri": uri, "mimeType": "application/json", "text": string(b)}}}, 0, "")
		case "faktri://audit/verify":
			aud := s.auditService()
			if aud == nil {
				return reply(nil, -32000, "audit service unavailable")
			}
			vr, err := aud.Verify()
			if err != nil {
				return reply(nil, -32000, err.Error())
			}
			b, _ := json.MarshalIndent(vr, "", "  ")
			return reply(map[string]any{"contents": []map[string]any{{"uri": uri, "mimeType": "application/json", "text": string(b)}}}, 0, "")
		default:
			return reply(nil, -32002, fmt.Sprintf("unknown resource URI %q", uri))
		}

	case "tools/list":
		return reply(map[string]any{"tools": s.Tools(), "max_role": s.MaxAllowedRole()}, 0, "")

	case "tools/call":
		name, _ := req.Params["name"].(string)
		args, _ := req.Params["arguments"].(map[string]any)
		if args == nil {
			args = map[string]any{}
		}
		// Explicitly reject any approval/admin/policy/trust/restore/purge tool attempt (N2).
		low := strings.ToLower(name)
		for _, banned := range []string{"approve", "policy", "admin", "recover", "trust", "restore", "purge"} {
			if strings.Contains(low, banned) {
				return reply(nil, -32003, fmt.Sprintf("N2/F18: MCP server does not expose %q (hard-capped at operator role)", name))
			}
		}

		requireOp := func() bool {
			return authseam.RoleRank(effRole) >= authseam.RoleRank(authseam.RoleOperator)
		}
		strArg := func(k string) string {
			v, _ := args[k].(string)
			return v
		}
		intArg := func(k string, def int) int {
			if f, ok := args[k].(float64); ok && int(f) > 0 {
				return int(f)
			}
			return def
		}

		switch name {
		case "list_bays":
			v, err := s.policy.ListBays()
			return replyTool(v, err)
		case "get_bay":
			v, err := s.policy.GetBay(strArg("bay_id"))
			return replyTool(v, err)
		case "validate_manifest":
			ldr := s.manifestLoader()
			val := s.manifestValidator()
			if ldr == nil || val == nil {
				return replyTool(nil, fmt.Errorf("manifest validator unavailable"))
			}
			lm, err := ldr.LoadFile(strArg("path"))
			if err != nil {
				return replyTool(nil, err)
			}
			tier := strArg("tier")
			if tier == "" {
				tier = "all"
			}
			diags := val.Validate(lm, mseam.ValidateOptions{Tier: tier})
			return replyTool(diags, nil)
		case "get_graph":
			gr := s.graphService()
			if gr == nil {
				return replyTool(nil, fmt.Errorf("graph service unavailable"))
			}
			lms, err := s.loadRegisteredManifests()
			if err != nil {
				return replyTool(nil, err)
			}
			g, err := gr.Build(lms)
			if err != nil {
				return replyTool(nil, err)
			}
			switch strings.ToLower(strArg("format")) {
			case "json":
				js, err := gr.RenderJSON(g)
				return replyTool(js, err)
			case "mermaid":
				return replyTool(gr.RenderMermaid(g), nil)
			case "dot":
				return replyTool(gr.RenderDOT(g), nil)
			default:
				return replyTool(gr.RenderASCII(g), nil)
			}
		case "plan_cascade":
			gr := s.graphService()
			if gr == nil {
				return replyTool(nil, fmt.Errorf("graph service unavailable"))
			}
			lms, err := s.loadRegisteredManifests()
			if err != nil {
				return replyTool(nil, err)
			}
			g, err := gr.Build(lms)
			if err != nil {
				return replyTool(nil, err)
			}
			ev := strArg("event")
			if ev == "" {
				ev = "release"
			}
			return replyTool(gr.PlanCascade(g, strArg("bay_id"), ev), nil)
		case "check_contracts":
			creg := s.contractRegistry()
			if creg == nil {
				return replyTool(nil, fmt.Errorf("contract registry unavailable"))
			}
			kind := strArg("adapter")
			if kind == "" {
				kind = "openapi"
			}
			ad, ok := creg.Get(kind)
			if !ok {
				return replyTool(nil, fmt.Errorf("unknown contract adapter %q", kind))
			}
			rep, err := ad.DiffFiles(strArg("base_path"), strArg("next_path"))
			return replyTool(rep, err)
		case "get_queue":
			v, err := s.engine.QueueStatus(strArg("bay_id"))
			return replyTool(v, err)
		case "list_runs":
			v, err := s.engine.ListRuns(strArg("bay_id"), intArg("limit", 20))
			return replyTool(v, err)
		case "get_run_status":
			v, err := s.engine.RunDetail(strArg("run_id"))
			return replyTool(v, err)
		case "get_run_logs":
			v, err := s.engine.Logs(strArg("run_id"), strArg("stage_id"))
			return replyTool(v, err)
		case "get_metrics":
			mc := s.metricsCollector()
			if mc == nil {
				return replyTool(nil, fmt.Errorf("metrics service unavailable"))
			}
			v, err := mc.Summary(strArg("bay_id"))
			return replyTool(v, err)
		case "get_trace":
			tr := s.traceRecorder()
			if tr == nil {
				return replyTool(nil, fmt.Errorf("trace service unavailable"))
			}
			v, err := tr.Tree(strArg("root_run_id"))
			return replyTool(v, err)
		case "get_release_badge":
			rc := s.receiptLedger()
			if rc == nil {
				return replyTool(nil, fmt.Errorf("receipt ledger unavailable"))
			}
			badge, rollup, err := rc.Badge(strArg("bay_id"), strArg("release_ref"))
			return replyTool(map[string]any{"badge": badge, "rollup": rollup}, err)
		case "list_handoffs":
			hb := s.handoffBus()
			if hb == nil {
				return replyTool(nil, fmt.Errorf("handoff bus unavailable"))
			}
			v, err := hb.Ledger(strArg("bay_id"), intArg("limit", 20))
			return replyTool(v, err)
		case "list_templates":
			tpl := s.templateCatalog()
			if tpl == nil {
				return replyTool([]any{}, nil)
			}
			v, err := tpl.List()
			return replyTool(v, err)
		case "query_memory":
			mem := s.memoryStore()
			if mem == nil {
				return replyTool([]memseam.Entry{}, nil)
			}
			v, err := mem.Query(memseam.QueryOptions{BayID: strArg("bay_id"), Tier: strArg("tier")})
			if err == nil && v == nil {
				v = []memseam.Entry{}
			}
			return replyTool(v, err)
		case "run_doctor":
			doc := s.doctorService()
			if doc == nil {
				return replyTool(nil, fmt.Errorf("doctor service unavailable"))
			}
			v, err := doc.Run(false)
			return replyTool(v, err)
		case "verify_audit":
			aud := s.auditService()
			if aud == nil {
				return replyTool(nil, fmt.Errorf("audit service unavailable"))
			}
			v, err := aud.Verify()
			return replyTool(v, err)
		case "enqueue_run":
			if !requireOp() {
				return reply(nil, -32003, "operator role required for enqueue_run")
			}
			v, err := s.engine.Enqueue(engseam.EnqueueRequest{
				BayID:       strArg("bay_id"),
				Mode:        strArg("mode"),
				TriggerType: "mcp",
				InitiatorID: "svc_mcp",
			})
			return replyTool(v, err)
		case "simulate_run":
			if !requireOp() {
				return reply(nil, -32003, "operator role required for simulate_run")
			}
			v, err := s.engine.Enqueue(engseam.EnqueueRequest{
				BayID:       strArg("bay_id"),
				TriggerType: "simulate",
				InitiatorID: "svc_mcp",
				Simulate:    true,
			})
			return replyTool(v, err)
		case "preflight_bay":
			if !requireOp() {
				return reply(nil, -32003, "operator role required for preflight_bay")
			}
			pf := s.preflightRunner()
			if pf == nil {
				return replyTool(nil, fmt.Errorf("preflight runner unavailable"))
			}
			v, err := pf.Run(strArg("bay_id"), strArg("ref"), nil, nil)
			return replyTool(v, err)
		case "send_chat":
			if !requireOp() {
				return reply(nil, -32003, "operator role required for send_chat")
			}
			mgr := s.managerBus()
			if mgr == nil {
				return replyTool(nil, fmt.Errorf("manager bus unavailable"))
			}
			v, err := mgr.SendChat(mgrseam.ChatRequest{
				BayID:    strArg("bay_id"),
				ThreadID: strArg("thread_id"),
				UserID:   "svc_mcp",
				Message:  strArg("message"),
			})
			return replyTool(v, err)
		default:
			return reply(nil, -32601, fmt.Sprintf("unknown MCP tool %q", name))
		}

	default:
		return reply(nil, -32601, fmt.Sprintf("unsupported MCP method %q", req.Method))
	}
}
