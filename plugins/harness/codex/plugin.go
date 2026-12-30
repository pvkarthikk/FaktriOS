// Package harnesscodex implements the type: codex build agent harness Cordis plugin (B7, S2, S10, K2).
package harnesscodex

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

// Plugin registers the "codex" agent harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/codex" }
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

func (adapter) Type() string { return "codex" }

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("codex harness requires sandbox instance (S3)")
	}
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
		bin = strings.TrimSpace(os.Getenv("FAKTRI_CODEX_CMD"))
	}
	if bin == "" {
		bin = "codex"
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return hseam.Result{
			ExitCode: 127,
			Stderr:   fmt.Sprintf("codex CLI %q not found on PATH\n", bin),
		}, fmt.Errorf("K2: codex CLI %q not found on PATH; install OpenAI Codex CLI or configure harness command / FAKTRI_CODEX_CMD", bin)
	}

	prompt := req.Stage.Prompt
	if prompt == "" && req.InputsPath != "" {
		prompt = fmt.Sprintf("Follow instructions in read-only %s", req.InputsPath)
	}
	argv := []string{resolved, "exec", "--json"}
	if req.HarnessConfig.Model != "" {
		argv = append(argv, "--model", req.HarnessConfig.Model)
	}
	argv = append(argv, req.HarnessConfig.Args...)
	argv = append(argv, prompt)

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
	var cost float64
	var tokens int
	for _, line := range strings.Split(stdout, "\n") {
		line = strings.TrimSpace(line)
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var payload struct {
			CostUSD      float64 `json:"cost_usd"`
			TotalCostUSD float64 `json:"total_cost_usd"`
			Usage        struct {
				InputTokens  int `json:"input_tokens"`
				OutputTokens int `json:"output_tokens"`
			} `json:"usage"`
		}
		if json.Unmarshal([]byte(line), &payload) != nil {
			continue
		}
		if payload.TotalCostUSD > 0 {
			cost = payload.TotalCostUSD
		} else if payload.CostUSD > 0 {
			cost = payload.CostUSD
		}
		tokens += payload.Usage.InputTokens + payload.Usage.OutputTokens
	}
	return cost, tokens
}
