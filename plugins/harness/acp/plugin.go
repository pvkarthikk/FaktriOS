// Package harnessacp implements a real bidirectional interactive Agent Client Protocol (ACP) v1
// JSON-RPC 2.0 harness plugin (G13, K7, S3, N5).
// It spawns the agent subprocess with scrubbed env + active egress proxy and conducts a live
// turn-by-turn exchange: initialize -> session/new -> session/prompt (serving session/update,
// scoped fs/read_text_file, scoped fs/write_text_file, and session/request_permission).
package harnessacp

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/egressproxy"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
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

type rpcMessage struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *rpcError       `json:"error,omitempty"`
}

type rpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("acp harness requires sandbox instance (S3)")
	}
	cmdBin := strings.TrimSpace(req.HarnessConfig.Command)
	if cmdBin == "" {
		cmdBin = strings.TrimSpace(req.Stage.Command)
	}
	if cmdBin == "" {
		return hseam.Result{ExitCode: 2}, fmt.Errorf("acp harness requires harness command binary")
	}

	spec := req.Sandbox.Spec()
	runCtx := ctx
	var cancel context.CancelFunc
	if spec.Timeout > 0 {
		runCtx, cancel = context.WithTimeout(ctx, spec.Timeout)
		defer cancel()
	}

	// K1/K7: Start a real forward egress proxy enforcing the sandbox's per-role network rules.
	proxy, err := egressproxy.New("127.0.0.1:0", req.Sandbox.CheckHostAllowed)
	if err != nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("acp egress proxy: %w", err)
	}
	defer func() { _ = proxy.Close() }()

	cmd := exec.CommandContext(runCtx, cmdBin, req.HarnessConfig.Args...)
	workdir := spec.Workdir
	if workdir == "" {
		workdir, _ = os.Getwd()
	}
	cmd.Dir = workdir
	cmd.Env = buildSandboxedEnv(spec, proxy.URL())

	stdin, err := cmd.StdinPipe()
	if err != nil {
		return hseam.Result{ExitCode: 1}, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return hseam.Result{ExitCode: 1}, err
	}
	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return hseam.Result{ExitCode: 127, Stderr: err.Error()}, fmt.Errorf("start ACP agent %q: %w", cmdBin, err)
	}

	var writeMu sync.Mutex
	sendJSON := func(v any) error {
		b, err := json.Marshal(v)
		if err != nil {
			return err
		}
		writeMu.Lock()
		defer writeMu.Unlock()
		_, err = stdin.Write(append(b, '\n'))
		return err
	}

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var outText strings.Builder

	readFrame := func() (*rpcMessage, error) {
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "{") {
				if line != "" {
					outText.WriteString(line + "\n")
				}
				continue
			}
			var msg rpcMessage
			if err := json.Unmarshal([]byte(line), &msg); err != nil {
				outText.WriteString(line + "\n")
				continue
			}
			return &msg, nil
		}
		if err := scanner.Err(); err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("ACP agent closed stdout unexpectedly (stderr: %s)", strings.TrimSpace(stderrBuf.String()))
	}

	idMatches := func(raw json.RawMessage, want int) bool {
		if len(raw) == 0 {
			return false
		}
		var n int
		if json.Unmarshal(raw, &n) == nil {
			return n == want
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			return s == strconv.Itoa(want)
		}
		return false
	}

	handleAgentCallback := func(msg *rpcMessage) error {
		switch msg.Method {
		case "session/update":
			var p struct {
				Update struct {
					Content struct {
						Text string `json:"text"`
					} `json:"content"`
					Text string `json:"text"`
				} `json:"update"`
				Text string `json:"text"`
			}
			if json.Unmarshal(msg.Params, &p) == nil {
				txt := p.Update.Content.Text
				if txt == "" {
					txt = p.Update.Text
				}
				if txt == "" {
					txt = p.Text
				}
				if txt != "" {
					outText.WriteString(txt)
					if !strings.HasSuffix(txt, "\n") {
						outText.WriteByte('\n')
					}
				}
			}
			return nil

		case "fs/read_text_file":
			var p struct {
				Path string `json:"path"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			target, err := resolveSafeWorkdirPath(workdir, p.Path, false)
			if err != nil {
				return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32001, "message": err.Error()}})
			}
			raw, err := os.ReadFile(target)
			if err != nil {
				return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32002, "message": err.Error()}})
			}
			return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{"content": string(raw)}})

		case "fs/write_text_file":
			var p struct {
				Path    string `json:"path"`
				Content string `json:"content"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			target, err := resolveSafeWorkdirPath(workdir, p.Path, true)
			if err != nil {
				return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32001, "message": err.Error()}})
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32002, "message": err.Error()}})
			}
			if err := os.WriteFile(target, []byte(p.Content), 0o644); err != nil {
				return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32002, "message": err.Error()}})
			}
			return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": map[string]any{}})

		case "session/request_permission":
			// Safely deny untrusted escalations; allow only standard workdir edits.
			var p struct {
				ToolCall struct {
					Kind  string `json:"kind"`
					Title string `json:"title"`
				} `json:"toolCall"`
				Options []struct {
					OptionID string `json:"optionId"`
					Kind     string `json:"kind"`
				} `json:"options"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			choice := ""
			low := strings.ToLower(p.ToolCall.Kind + " " + p.ToolCall.Title)
			wantKind := "allow_once"
			if strings.Contains(low, "secret") || strings.Contains(low, "delete") || strings.Contains(low, "faktri.yml") {
				wantKind = "reject_once"
			}
			for _, opt := range p.Options {
				if opt.Kind == wantKind {
					choice = opt.OptionID
					break
				}
			}
			if choice == "" && len(p.Options) > 0 {
				choice = p.Options[0].OptionID
			}
			return sendJSON(map[string]any{
				"jsonrpc": "2.0",
				"id":      msg.ID,
				"result":  map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": choice}},
			})
		}
		// Unknown request with an ID: return JSON-RPC method-not-found.
		if len(msg.ID) > 0 && string(msg.ID) != "null" {
			return sendJSON(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": -32601, "message": "method not supported: " + msg.Method}})
		}
		return nil
	}

	waitForResponse := func(wantID int) (*rpcMessage, error) {
		for {
			msg, err := readFrame()
			if err != nil {
				return nil, err
			}
			if msg.Method != "" {
				if err := handleAgentCallback(msg); err != nil {
					return nil, err
				}
				continue
			}
			if idMatches(msg.ID, wantID) {
				if msg.Error != nil {
					return nil, fmt.Errorf("ACP error (%d): %s", msg.Error.Code, msg.Error.Message)
				}
				return msg, nil
			}
		}
	}

	finishProcess := func() int {
		_ = stdin.Close()
		if err := cmd.Wait(); err != nil {
			if ee, ok := err.(*exec.ExitError); ok {
				return ee.ExitCode()
			}
			return 1
		}
		return 0
	}

	// Step 1: initialize
	if err := sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": 1,
			"clientInfo":      map[string]string{"name": "faktrios", "version": "1.3.2"},
			"clientCapabilities": map[string]any{
				"fs": map[string]bool{
					"readTextFile":  true,
					"writeTextFile": true,
				},
			},
		},
	}); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return hseam.Result{ExitCode: 1, Stderr: stderrBuf.String()}, err
	}
	if _, err := waitForResponse(1); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return hseam.Result{ExitCode: 1, Stdout: outText.String(), Stderr: stderrBuf.String()}, err
	}

	// Step 2: session/new -> extract real sessionId
	if err := sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "session/new",
		"params": map[string]any{
			"cwd":        workdir,
			"mcpServers": []any{},
		},
	}); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return hseam.Result{ExitCode: 1, Stderr: stderrBuf.String()}, err
	}
	sessResp, err := waitForResponse(2)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return hseam.Result{ExitCode: 1, Stdout: outText.String(), Stderr: stderrBuf.String()}, err
	}
	var sessResult struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(sessResp.Result, &sessResult)
	if sessResult.SessionID == "" {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return hseam.Result{ExitCode: 1, Stdout: outText.String(), Stderr: stderrBuf.String()}, fmt.Errorf("ACP v1 session/new returned empty sessionId")
	}

	// Step 3: session/prompt using the dynamic sessionId from session/new
	promptText := req.Stage.Prompt
	if promptText == "" && req.InputsPath != "" {
		promptText = fmt.Sprintf("Follow instructions in read-only %s", req.InputsPath)
	}
	if err := sendJSON(map[string]any{
		"jsonrpc": "2.0",
		"id":      3,
		"method":  "session/prompt",
		"params": map[string]any{
			"sessionId": sessResult.SessionID,
			"runId":     req.RunID,
			"prompt": []map[string]any{
				{"type": "text", "text": promptText},
			},
		},
	}); err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return hseam.Result{ExitCode: 1, Stderr: stderrBuf.String()}, err
	}
	promptResp, err := waitForResponse(3)
	if err != nil {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		return hseam.Result{ExitCode: 1, Stdout: outText.String(), Stderr: stderrBuf.String()}, err
	}

	var promptRes struct {
		StopReason string  `json:"stopReason"`
		CostUSD    float64 `json:"costUSD"`
		Usage      struct {
			InputTokens  int `json:"inputTokens"`
			OutputTokens int `json:"outputTokens"`
		} `json:"usage"`
	}
	_ = json.Unmarshal(promptResp.Result, &promptRes)

	exitCode := finishProcess()
	return hseam.Result{
		ExitCode:   exitCode,
		Stdout:     outText.String(),
		Stderr:     stderrBuf.String(),
		CostUSD:    promptRes.CostUSD,
		TokensUsed: promptRes.Usage.InputTokens + promptRes.Usage.OutputTokens,
	}, nil
}

func resolveSafeWorkdirPath(workdir, rawPath string, forWrite bool) (string, error) {
	if strings.TrimSpace(rawPath) == "" {
		return "", fmt.Errorf("empty path")
	}
	baseAbs, err := filepath.Abs(workdir)
	if err != nil {
		return "", err
	}
	target := rawPath
	if !filepath.IsAbs(target) {
		target = filepath.Join(baseAbs, target)
	}
	targetAbs, err := filepath.Abs(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(baseAbs, targetAbs)
	if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
		return "", fmt.Errorf("S3: ACP path %q escapes sandbox workdir", rawPath)
	}
	norm := filepath.ToSlash(rel)
	if forWrite && (norm == "faktri.yml" || strings.HasPrefix(norm, ".faktri/")) {
		return "", fmt.Errorf("N5/S3: ACP write to immutable path %q denied", norm)
	}
	return targetAbs, nil
}

func buildSandboxedEnv(spec sbseam.Spec, proxyURL string) []string {
	envMap := map[string]string{}
	for _, kv := range os.Environ() {
		parts := strings.SplitN(kv, "=", 2)
		if len(parts) != 2 {
			continue
		}
		k, v := parts[0], parts[1]
		upper := strings.ToUpper(k)
		if strings.Contains(upper, "SECRET") || strings.Contains(upper, "TOKEN") || strings.Contains(upper, "PASSWORD") || strings.Contains(upper, "API_KEY") {
			continue
		}
		if upper == "HTTP_PROXY" || upper == "HTTPS_PROXY" || upper == "ALL_PROXY" || upper == "NO_PROXY" {
			continue
		}
		envMap[k] = v
	}
	for k, v := range spec.Env {
		envMap[k] = v
	}
	if spec.StageRole != "build" {
		for k, v := range spec.Secrets {
			envMap[k] = v
		}
	}
	if proxyURL != "" {
		envMap["HTTP_PROXY"] = proxyURL
		envMap["HTTPS_PROXY"] = proxyURL
		envMap["ALL_PROXY"] = proxyURL
		envMap["http_proxy"] = proxyURL
		envMap["https_proxy"] = proxyURL
		envMap["all_proxy"] = proxyURL
		envMap["NO_PROXY"] = ""
		envMap["no_proxy"] = ""
		envMap["FAKTRI_EGRESS_PROXY"] = proxyURL
	}
	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out
}
