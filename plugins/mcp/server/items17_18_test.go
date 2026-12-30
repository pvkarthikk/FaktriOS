package mcpserver_test

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	memseam "github.com/pvkarthikk/FaktriOS/internal/seams/memory"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestItem17_PromotePositionalRunID(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	tok, _, err := au.Login("usr_admin")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := ks.Set("cli.session.token", []byte(tok)); err != nil {
		t.Fatalf("store cli token: %v", err)
	}

	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	raw := `apiVersion: faktri/v1
bay:
  id: api-17
  name: API 17
  repo: { url: https://github.com/acme/api-17, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
environments:
  - name: staging
  - name: production
    promotes_from: staging
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - { id: verify, role: verify, harness: ci-shell, command: "` + testutil.CmdTrue() + `" }
`
	lm, err := ldr.LoadBytes("faktri.yml", []byte(raw))
	if err != nil {
		t.Fatalf("load manifest: %v", err)
	}
	if _, _, err := pol.RegisterBay("usr_admin", lm); err != nil {
		t.Fatalf("register bay: %v", err)
	}

	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	root := reg.Root()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	root.SetArgs([]string{"promote", "api-17", "run_abc123", "--to", "staging", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("item 17 promote <bay> <run-id> --to staging failed: %v (out=%s)", err, stdout.String())
	}
	var res struct {
		BayID       string `json:"bay_id"`
		Environment string `json:"environment"`
		CommitOrRun string `json:"commit_or_run"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		t.Fatalf("decode promote JSON: %v (raw=%s)", err, stdout.String())
	}
	if res.BayID != "api-17" || res.Environment != "staging" || res.CommitOrRun != "run_abc123" {
		t.Fatalf("item 17 unexpected promote result: %+v", res)
	}
}

func TestItem18_MCPServeStdioAndScopedQueryMemory(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatalf("mount full: %v", err)
	}
	t.Cleanup(ctx.Dispose)

	mem, _ := cordis.MustUse[memseam.Store](ctx, memseam.ServiceKey)
	if _, err := mem.Record(memseam.RecordRequest{
		BayID:   "provider-bay",
		Tier:    "episodic",
		Key:     "release-note",
		Content: "provider confirmed episode",
		Tainted: false,
	}); err != nil {
		t.Fatalf("record provider episode: %v", err)
	}
	if _, err := mem.Record(memseam.RecordRequest{
		BayID:   "control-bay",
		Tier:    "episodic",
		Key:     "control-note",
		Content: "control confirmed episode",
		Tainted: false,
	}); err != nil {
		t.Fatalf("record control episode: %v", err)
	}

	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	root := reg.Root()
	stdin := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"query_memory","arguments":{"bay_id":"provider-bay","tier":"episodic"}}}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"query_memory","arguments":{"bay_id":"control-bay","tier":"episodic"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"query_memory","arguments":{"bay_id":"empty-bay","tier":"episodic"}}}`,
	}, "\n") + "\n"

	var stdout bytes.Buffer
	root.SetIn(strings.NewReader(stdin))
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	root.SetArgs([]string{"mcp", "serve", "--stdio"})
	if err := root.Execute(); err != nil {
		t.Fatalf("item 18 mcp serve --stdio failed: %v (out=%s)", err, stdout.String())
	}

	lines := strings.Split(strings.TrimSpace(stdout.String()), "\n")
	if len(lines) != 4 {
		t.Fatalf("item 18 expected 4 JSON-RPC lines, got %d:\n%s", len(lines), stdout.String())
	}

	decodeEntries := func(line string) []memseam.Entry {
		var rpc struct {
			Result struct {
				Content []struct {
					Text string `json:"text"`
				} `json:"content"`
				IsError bool `json:"isError"`
			} `json:"result"`
		}
		if err := json.Unmarshal([]byte(line), &rpc); err != nil {
			t.Fatalf("decode rpc line %q: %v", line, err)
		}
		if rpc.Result.IsError || len(rpc.Result.Content) == 0 {
			t.Fatalf("item 18 tool returned error or empty content: %s", line)
		}
		var entries []memseam.Entry
		if err := json.Unmarshal([]byte(rpc.Result.Content[0].Text), &entries); err != nil {
			t.Fatalf("decode memory entries %q: %v", rpc.Result.Content[0].Text, err)
		}
		return entries
	}

	provEntries := decodeEntries(lines[1])
	if len(provEntries) != 1 || provEntries[0].BayID != "provider-bay" || provEntries[0].Content != "provider confirmed episode" {
		t.Fatalf("item 18 expected 1 provider-bay episode, got %+v", provEntries)
	}
	ctrlEntries := decodeEntries(lines[2])
	if len(ctrlEntries) != 1 || ctrlEntries[0].BayID != "control-bay" || ctrlEntries[0].Content != "control confirmed episode" {
		t.Fatalf("item 18 expected 1 control-bay episode, got %+v", ctrlEntries)
	}
	emptyEntries := decodeEntries(lines[3])
	if len(emptyEntries) != 0 {
		t.Fatalf("item 18 expected 0 empty-bay episodes, got %+v", emptyEntries)
	}

	// Verify --bay scoping blocks cross-bay queries.
	var scopedOut bytes.Buffer
	root.SetIn(strings.NewReader(`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"query_memory","arguments":{"bay_id":"control-bay"}}}` + "\n"))
	root.SetOut(&scopedOut)
	root.SetErr(&scopedOut)
	root.SetArgs([]string{"mcp", "serve", "--stdio", "--bay", "provider-bay"})
	if err := root.Execute(); err != nil {
		t.Fatalf("item 18 scoped mcp serve failed: %v", err)
	}
	if !strings.Contains(scopedOut.String(), `"code":-32003`) {
		t.Fatalf("item 18 expected cross-bay call denied under --bay provider-bay, got %s", scopedOut.String())
	}
}
