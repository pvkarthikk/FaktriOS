package mcpserver_test

import (
	"encoding/json"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	mcpseam "github.com/pvkarthikk/FaktriOS/internal/seams/mcp"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestK6_MCPHandshakeAnd22ToolsAndN2Cap(t *testing.T) {
	home := t.TempDir()
	t.Setenv("FAKTRI_HOME", home)
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	srv, _ := cordis.MustUse[mcpseam.Server](ctx, mcpseam.ServiceKey)

	// 1. initialize handshake
	initRaw, err := srv.HandleJSONRPC("admin", []byte(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05","clientInfo":{"name":"test"}}}`))
	if err != nil {
		t.Fatalf("initialize error: %v", err)
	}
	var initResp struct {
		EffectiveRole string `json:"effective_role"`
		Result        struct {
			ProtocolVersion string         `json:"protocolVersion"`
			Capabilities    map[string]any `json:"capabilities"`
			ServerInfo      struct {
				Name string `json:"name"`
			} `json:"serverInfo"`
		} `json:"result"`
	}
	if err := json.Unmarshal(initRaw, &initResp); err != nil {
		t.Fatalf("decode init: %v", err)
	}
	if initResp.Result.ProtocolVersion != "2024-11-05" || initResp.Result.ServerInfo.Name != "faktrios" {
		t.Fatalf("K6 unexpected initialize result: %s", string(initRaw))
	}
	if initResp.EffectiveRole != "operator" {
		t.Fatalf("N2 expected role capped at operator, got %q", initResp.EffectiveRole)
	}

	// 2. notifications/initialized produces NO response frame.
	notifRaw, err := srv.HandleJSONRPC("operator", []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}`))
	if err != nil || len(notifRaw) != 0 {
		t.Fatalf("K6 notification must return empty response, got %q (%v)", string(notifRaw), err)
	}

	// 3. tools/list returns >= 20 tools with inputSchema and ZERO forbidden tools.
	tools := srv.Tools()
	if len(tools) < 20 {
		t.Fatalf("K6 expected >=20 MCP tools, got %d", len(tools))
	}
	for _, ts := range tools {
		if ts.InputSchema == nil {
			t.Fatalf("K6 tool %q missing inputSchema", ts.Name)
		}
		if ts.MinRole != "viewer" && ts.MinRole != "operator" {
			t.Fatalf("N2 tool %q has forbidden min_role %q", ts.Name, ts.MinRole)
		}
	}

	// 4. tools/call returns standard MCP CallToolResult content array.
	callRaw, err := srv.HandleJSONRPC("operator", []byte(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"list_bays","arguments":{}}}`))
	if err != nil {
		t.Fatalf("tools/call error: %v", err)
	}
	var callResp struct {
		Result struct {
			Content []struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"content"`
			IsError bool `json:"isError"`
		} `json:"result"`
	}
	if err := json.Unmarshal(callRaw, &callResp); err != nil {
		t.Fatalf("decode call: %v", err)
	}
	if callResp.Result.IsError || len(callResp.Result.Content) == 0 || callResp.Result.Content[0].Type != "text" {
		t.Fatalf("K6 unexpected CallToolResult: %s", string(callRaw))
	}

	// 5. Forbidden approval tool still rejected with -32003.
	denyRaw, _ := srv.HandleJSONRPC("admin", []byte(`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"approve_run"}}`))
	var denyResp struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	_ = json.Unmarshal(denyRaw, &denyResp)
	if denyResp.Error == nil || denyResp.Error.Code != -32003 {
		t.Fatalf("N2 expected -32003 on approve_run, got %s", string(denyRaw))
	}
}
