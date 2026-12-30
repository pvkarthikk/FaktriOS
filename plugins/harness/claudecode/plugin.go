// Package harnessclaudecode implements the type: claude-code build agent harness Cordis plugin (B7, S2, S10, K2).
package harnessclaudecode

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	harnessshell "github.com/pvkarthikk/FaktriOS/plugins/harness/shell"
)

// Plugin registers the "claude-code" agent harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/claude-code" }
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

func (adapter) Type() string { return "claude-code" }

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("claude-code harness requires sandbox instance (S3)")
	}
	// Explicit stage command overrides CLI invocation (runs through OS-aware shell inside sandbox).
	if strings.TrimSpace(req.Stage.Command) != "" {
		argv := harnessshell.BuildShellArgv(runtime.GOOS, "", req.Stage.Command)
		res, err := req.Sandbox.Exec(ctx, argv, req.Stage.Prompt)
		cost, tokens := parseUsageJSON(res.Stdout)
		return hseam.Result{
			ExitCode:   res.ExitCode,
			Stdout:     res.Stdout,
			Stderr:     res.Stderr,
			TimedOut:   res.TimedOut,
			CostUSD:    cost,
			TokensUsed: tokens,
		}, err
	}

	bin := strings.TrimSpace(req.HarnessConfig.Command)
	if bin == "" {
		bin = strings.TrimSpace(os.Getenv("FAKTRI_CLAUDE_CMD"))
	}
	if bin == "" {
		bin = "claude"
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return hseam.Result{
			ExitCode: 127,
			Stderr:   fmt.Sprintf("claude-code CLI %q not found on PATH\n", bin),
		}, fmt.Errorf("K2: claude-code CLI %q not found on PATH; install Claude Code or configure harness command / FAKTRI_CLAUDE_CMD", bin)
	}

	prompt := req.Stage.Prompt
	if prompt == "" && req.InputsPath != "" {
		prompt = fmt.Sprintf("Follow instructions in read-only %s", req.InputsPath)
	}
	argv := []string{resolved, "-p", prompt, "--output-format", "json"}
	if req.HarnessConfig.Model != "" {
		argv = append(argv, "--model", req.HarnessConfig.Model)
	}
	argv = append(argv, req.HarnessConfig.Args...)

	res, err := req.Sandbox.Exec(ctx, argv, "")
	cost, tokens := parseUsageJSON(res.Stdout)
	return hseam.Result{
		ExitCode:   res.ExitCode,
		Stdout:     res.Stdout,
		Stderr:     res.Stderr,
		TimedOut:   res.TimedOut,
		CostUSD:    cost,
		TokensUsed: tokens,
	}, err
}

func parseUsageJSON(stdout string) (float64, int) {
	trimmed := strings.TrimSpace(stdout)
	if !strings.HasPrefix(trimmed, "{") {
		return 0, 0
	}
	var payload struct {
		TotalCostUSD float64 `json:"total_cost_usd"`
		CostUSD      float64 `json:"cost_usd"`
		Usage        struct {
			InputTokens  int `json:"input_tokens"`
			OutputTokens int `json:"output_tokens"`
		} `json:"usage"`
	}
	if json.Unmarshal([]byte(trimmed), &payload) != nil {
		return 0, 0
	}
	cost := payload.TotalCostUSD
	if cost == 0 {
		cost = payload.CostUSD
	}
	return cost, payload.Usage.InputTokens + payload.Usage.OutputTokens
}
