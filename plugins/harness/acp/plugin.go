// Package harnessacp implements the Agent Client Protocol (ACP) v1 harness plugin (G13, AC-5.4, AC-5.11).
// It plugs directly into Phase 3's harness.registry with ZERO edits to engine/*.
package harnessacp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin registers the "acp" protocol v1 harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/acp" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(hseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(adapter{}))
	return nil
}

type adapter struct{}

func (adapter) Type() string { return "acp" }

type rpcRequest struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int            `json:"id"`
	Method  string         `json:"method"`
	Params  map[string]any `json:"params,omitempty"`
}

type rpcResponse struct {
	JSONRPC string         `json:"jsonrpc"`
	ID      int            `json:"id"`
	Result  map[string]any `json:"result,omitempty"`
	Error   *rpcError      `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

// Run speaks ACP v1 JSON-RPC 2.0 (initialize -> session/new -> session/prompt) over stdio inside req.Sandbox.
func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("acp harness requires sandbox instance (S3)")
	}
	cmdBin := req.HarnessConfig.Command
	if cmdBin == "" {
		cmdBin = req.Stage.Command
	}
	if cmdBin == "" {
		return hseam.Result{ExitCode: 2}, fmt.Errorf("acp harness requires harness command binary")
	}

	// Build newline-delimited ACP v1 JSON-RPC 2.0 sequence.
	reqs := []rpcRequest{
		{JSONRPC: "2.0", ID: 1, Method: "initialize", Params: map[string]any{"protocolVersion": 1, "clientInfo": map[string]string{"name": "faktrios", "version": "1.0.0"}}},
		{JSONRPC: "2.0", ID: 2, Method: "session/new", Params: map[string]any{"cwd": req.Sandbox.Spec().Workdir, "inputsPath": req.InputsPath}},
		{JSONRPC: "2.0", ID: 3, Method: "session/prompt", Params: map[string]any{"prompt": req.Stage.Prompt, "runId": req.RunID}},
	}
	var stdinBuf strings.Builder
	for _, r := range reqs {
		b, _ := json.Marshal(r)
		stdinBuf.Write(b)
		stdinBuf.WriteByte('\n')
	}

	argv := append([]string{cmdBin}, req.HarnessConfig.Args...)
	if len(argv) == 1 && strings.Contains(cmdBin, " ") {
		argv = []string{"/bin/sh", "-c", cmdBin}
	}
	res, err := req.Sandbox.Exec(ctx, argv, stdinBuf.String())
	if err != nil || res.ExitCode != 0 {
		return hseam.Result{ExitCode: maxInt(res.ExitCode, 1), Stdout: res.Stdout, Stderr: res.Stderr, TimedOut: res.TimedOut}, err
	}

	// Verify ACP v1 responses for initialize (id=1), session/new (id=2), session/prompt (id=3).
	seen := map[int]bool{}
	for _, line := range strings.Split(strings.TrimSpace(res.Stdout), "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var resp rpcResponse
		if json.Unmarshal([]byte(line), &resp) != nil {
			continue
		}
		if resp.Error != nil {
			return hseam.Result{ExitCode: 1, Stdout: res.Stdout, Stderr: resp.Error.Message}, fmt.Errorf("ACP error (%d): %s", resp.Error.Code, resp.Error.Message)
		}
		seen[resp.ID] = true
	}
	if !seen[1] || !seen[2] || !seen[3] {
		return hseam.Result{ExitCode: 1, Stdout: res.Stdout, Stderr: res.Stderr}, fmt.Errorf("ACP v1 protocol conformance failure: expected responses for ids 1,2,3; got %v", seen)
	}
	return hseam.Result{
		ExitCode: 0,
		Stdout:   res.Stdout,
		Stderr:   res.Stderr,
		CostUSD:  0.03,
	}, nil
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
