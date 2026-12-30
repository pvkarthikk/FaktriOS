// Package harnessextra registers `custom` (with S14 plugin_sha256 verification before spawn)
// and `openhands` (B8, K2) stage harnesses onto harness.registry.
package harnessextra

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	harnessshell "github.com/pvkarthikk/FaktriOS/plugins/harness/shell"
)

// Plugin mounts custom (S14) and openhands (B8) harnesses onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/extra" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(hseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[hseam.Registry](ctx, hseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(customAdapter{}))
	ctx.Effect(reg.Register(openhandsAdapter{}))
	return nil
}

type customAdapter struct{}

func (customAdapter) Type() string { return "custom" }

func (customAdapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("custom harness requires sandbox (S3)")
	}
	bin := req.HarnessConfig.Command
	if bin == "" {
		return hseam.Result{ExitCode: 2}, fmt.Errorf("custom harness requires command path")
	}
	// S14: Verify plugin_sha256 against the binary file BEFORE exec.Command!
	expected := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(req.HarnessConfig.PluginSHA256)), "sha256:")
	if expected == "" {
		return hseam.Result{ExitCode: exitcode.Auth}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S14: custom harness %q requires plugin_sha256", bin))
	}
	raw, err := os.ReadFile(bin)
	if err != nil {
		return hseam.Result{ExitCode: exitcode.Auth}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S14: cannot read custom plugin %q: %w", bin, err))
	}
	sum := sha256.Sum256(raw)
	actual := hex.EncodeToString(sum[:])
	if actual != expected {
		return hseam.Result{ExitCode: exitcode.Auth}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S14: plugin_sha256 mismatch for %q: expected %s, got %s (execution blocked before spawn)", bin, expected, actual))
	}
	argv := append([]string{bin}, req.HarnessConfig.Args...)
	res, err := req.Sandbox.Exec(ctx, argv, req.Stage.Prompt)
	return hseam.Result{ExitCode: res.ExitCode, Stdout: res.Stdout, Stderr: res.Stderr, TimedOut: res.TimedOut}, err
}

type openhandsAdapter struct{}

func (openhandsAdapter) Type() string { return "openhands" }

func (openhandsAdapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("openhands harness requires sandbox (S3)")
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
		bin = strings.TrimSpace(os.Getenv("FAKTRI_OPENHANDS_CMD"))
	}
	if bin == "" {
		bin = "openhands"
	}
	resolved, err := exec.LookPath(bin)
	if err != nil {
		return hseam.Result{
			ExitCode: 127,
			Stderr:   fmt.Sprintf("openhands CLI %q not found on PATH\n", bin),
		}, fmt.Errorf("K2: openhands CLI %q not found on PATH; install OpenHands or configure harness command / FAKTRI_OPENHANDS_CMD", bin)
	}
	prompt := req.Stage.Prompt
	if prompt == "" && req.InputsPath != "" {
		prompt = fmt.Sprintf("Follow instructions in read-only %s", req.InputsPath)
	}
	argv := append([]string{resolved, "-t", prompt}, req.HarnessConfig.Args...)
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
