// Package harnesscopilot implements the type: copilot build agent harness Cordis plugin (K2).
// Prefers standalone `copilot` CLI on PATH, falling back to `gh copilot -- -p`, and fails
// cleanly with exit code 127 when neither is installed.
package harnesscopilot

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

// Plugin registers the "copilot" agent harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/copilot" }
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

func (adapter) Type() string { return "copilot" }

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("copilot harness requires sandbox instance (S3)")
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

	prompt := req.Stage.Prompt
	if prompt == "" && req.InputsPath != "" {
		prompt = fmt.Sprintf("Follow instructions in read-only %s", req.InputsPath)
	}

	var argv []string
	configured := strings.TrimSpace(req.HarnessConfig.Command)
	if configured == "" {
		configured = strings.TrimSpace(os.Getenv("FAKTRI_COPILOT_CMD"))
	}
	if configured != "" {
		resolved, err := exec.LookPath(configured)
		if err != nil {
			return hseam.Result{
				ExitCode: 127,
				Stderr:   fmt.Sprintf("copilot CLI %q not found on PATH\n", configured),
			}, fmt.Errorf("K2: copilot CLI %q not found on PATH", configured)
		}
		argv = []string{resolved, "-p", prompt}
		if req.HarnessConfig.Model != "" {
			argv = append(argv, "--model", req.HarnessConfig.Model)
		}
		argv = append(argv, req.HarnessConfig.Args...)
	} else if copilotBin, err := exec.LookPath("copilot"); err == nil {
		argv = []string{copilotBin, "-p", prompt, "--allow-all-tools"}
		if req.HarnessConfig.Model != "" {
			argv = append(argv, "--model", req.HarnessConfig.Model)
		}
		argv = append(argv, req.HarnessConfig.Args...)
	} else if ghBin, err := exec.LookPath("gh"); err == nil {
		argv = []string{ghBin, "copilot", "--", "-p", prompt}
		if req.HarnessConfig.Model != "" {
			argv = append(argv, "--model", req.HarnessConfig.Model)
		}
		argv = append(argv, req.HarnessConfig.Args...)
	} else {
		return hseam.Result{
			ExitCode: 127,
			Stderr:   "neither 'copilot' nor 'gh' CLI found on PATH\n",
		}, fmt.Errorf("K2: copilot harness requires 'copilot' or 'gh' CLI on PATH (or configure harness command / FAKTRI_COPILOT_CMD)")
	}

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
		CostUSD      float64 `json:"cost_usd"`
		TotalCostUSD float64 `json:"total_cost_usd"`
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
