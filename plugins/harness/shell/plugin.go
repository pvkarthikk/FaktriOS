// Package harnessshell implements the type: shell harness Cordis plugin (B7, K4).
// Defaults to PowerShell on Windows (pwsh -> powershell.exe) and /bin/sh on Unix.
package harnessshell

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin registers the "shell" stage harness onto harness.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "harness/shell" }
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

func (adapter) Type() string { return "shell" }

// BuildShellArgv builds the OS-appropriate argv for a shell stage command (K4).
func BuildShellArgv(goos, configuredBin, cmdStr string) []string {
	bin := strings.TrimSpace(configuredBin)
	if bin == "" {
		if goos == "windows" {
			if cmdStr == "" {
				cmdStr = "exit 0"
			}
			bin = defaultWindowsShell()
			return []string{bin, "-NoProfile", "-NonInteractive", "-Command", cmdStr}
		}
		if cmdStr == "" {
			cmdStr = "true"
		}
		return []string{"/bin/sh", "-c", cmdStr}
	}
	base := strings.ToLower(strings.TrimSuffix(filepath.Base(strings.ReplaceAll(bin, "\\", "/")), ".exe"))
	switch base {
	case "pwsh", "powershell":
		if cmdStr == "" {
			cmdStr = "exit 0"
		}
		return []string{bin, "-NoProfile", "-NonInteractive", "-Command", cmdStr}
	case "cmd":
		if cmdStr == "" {
			cmdStr = "exit /b 0"
		}
		return []string{bin, "/C", cmdStr}
	default:
		if cmdStr == "" {
			cmdStr = "true"
		}
		return []string{bin, "-c", cmdStr}
	}
}

func defaultWindowsShell() string {
	if p, err := exec.LookPath("pwsh"); err == nil {
		return p
	}
	if p, err := exec.LookPath("powershell.exe"); err == nil {
		return p
	}
	return "powershell.exe"
}

func (adapter) Run(ctx context.Context, req hseam.Request) (hseam.Result, error) {
	if req.Sandbox == nil {
		return hseam.Result{ExitCode: 1}, fmt.Errorf("shell harness requires sandbox instance")
	}
	var argv []string
	if len(req.Stage.Argv) > 0 {
		argv = append([]string(nil), req.Stage.Argv...)
	} else {
		argv = BuildShellArgv(runtime.GOOS, req.HarnessConfig.Command, req.Stage.Command)
	}
	res, err := req.Sandbox.Exec(ctx, argv, "")
	out := hseam.Result{
		ExitCode: res.ExitCode,
		Stdout:   res.Stdout,
		Stderr:   res.Stderr,
		TimedOut: res.TimedOut,
	}
	if err != nil {
		return out, err
	}
	// Load stage outputs_file if declared and present.
	if req.Stage.OutputsFile != "" && req.Worktree != nil {
		p := filepath.Join(req.Worktree.Path, filepath.FromSlash(req.Stage.OutputsFile))
		if b, err := os.ReadFile(p); err == nil {
			var m map[string]any
			if json.Unmarshal(b, &m) == nil {
				out.Outputs = m
			}
		}
	}
	return out, nil
}
