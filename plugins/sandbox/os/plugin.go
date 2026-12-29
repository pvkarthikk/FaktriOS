// Package sandboxos implements an OS-level sandbox.runner Cordis plugin (S3, S10, N1, R2).
package sandboxos

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	sbseam "github.com/pvkarthikk/FaktriOS/internal/seams/sandbox"
)

// Plugin provides an os-sandbox implementation of sandbox.runner.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "sandbox/os" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Optional(policyseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(sbseam.ServiceKey, NewRunner())
	return err
}

// NewRunner creates an OS-level sandbox runner directly usable by tests and container fallback.
func NewRunner() sbseam.Runner {
	return &runner{}
}

type runner struct{}

func (*runner) Name() string { return "os-sandbox" }

func (*runner) Prepare(spec sbseam.Spec) (sbseam.Instance, error) {
	if len(spec.BlockedPorts) == 0 {
		spec.BlockedPorts = []int{7421, 7422} // N1: daemon IPC + federation ports
	}
	if spec.Network == "" {
		spec.Network = "none"
	}
	// S10: Build/agent stages NEVER receive stage secrets.
	cleanSecrets := map[string]string{}
	if spec.StageRole != "build" {
		for k, v := range spec.Secrets {
			cleanSecrets[k] = v
		}
	}
	spec.Secrets = cleanSecrets

	return &instance{spec: spec}, nil
}

type instance struct {
	spec sbseam.Spec
}

func (i *instance) Spec() sbseam.Spec { return i.spec }

func (i *instance) CheckHostAllowed(host string, port int) error {
	h := strings.ToLower(strings.TrimSpace(host))
	// N1: Always block daemon loopback ports 7421 and 7422.
	if h == "127.0.0.1" || h == "localhost" || h == "::1" {
		for _, bp := range i.spec.BlockedPorts {
			if port == bp {
				return fmt.Errorf("sandbox policy (N1): access to daemon port %s:%d is blocked", host, port)
			}
		}
	}
	if i.spec.Network == "none" {
		return fmt.Errorf("sandbox policy (R2): stage role %q has network=none; host %q denied", i.spec.StageRole, host)
	}
	for _, ah := range i.spec.AllowedHosts {
		if strings.EqualFold(strings.TrimSpace(ah), h) {
			return nil
		}
	}
	return fmt.Errorf("sandbox policy (R2): host %q is not in allowed_hosts for role %q", host, i.spec.StageRole)
}

func (i *instance) buildEnv() ([]string, map[string]string) {
	envMap := map[string]string{}
	// Inherit minimal safe host vars for toolchains (PATH, HOME, TEMP, etc.)
	// while stripping any host FAKTRI_* secret or credential tokens.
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
		envMap[k] = v
	}
	for k, v := range i.spec.Env {
		envMap[k] = v
	}
	// Inject secrets ONLY for non-build roles (S10).
	if i.spec.StageRole != "build" {
		for k, v := range i.spec.Secrets {
			envMap[k] = v
		}
	}
	blocked := make([]string, 0, len(i.spec.BlockedPorts))
	for _, p := range i.spec.BlockedPorts {
		blocked = append(blocked, strconv.Itoa(p))
	}
	envMap["FAKTRI_SANDBOX"] = "os-sandbox"
	envMap["FAKTRI_STAGE_ROLE"] = i.spec.StageRole
	envMap["FAKTRI_NETWORK_MODE"] = i.spec.Network
	envMap["FAKTRI_ALLOWED_HOSTS"] = strings.Join(i.spec.AllowedHosts, ",")
	envMap["FAKTRI_BLOCKED_PORTS"] = strings.Join(blocked, ",")

	out := make([]string, 0, len(envMap))
	for k, v := range envMap {
		out = append(out, k+"="+v)
	}
	return out, envMap
}

func (i *instance) Exec(ctx context.Context, argv []string, stdin string) (sbseam.ExecResult, error) {
	if len(argv) == 0 {
		return sbseam.ExecResult{}, fmt.Errorf("empty argv")
	}
	execCtx := ctx
	var cancel context.CancelFunc
	if i.spec.Timeout > 0 {
		execCtx, cancel = context.WithTimeout(ctx, i.spec.Timeout)
		defer cancel()
	}

	name, args := resolveArgv(argv)
	cmd := exec.CommandContext(execCtx, name, args...)
	if i.spec.Workdir != "" {
		cmd.Dir = i.spec.Workdir
	}
	envSlice, envMap := i.buildEnv()
	cmd.Env = envSlice
	if stdin != "" {
		cmd.Stdin = strings.NewReader(stdin)
	}
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	start := time.Now()
	err := cmd.Run()
	dur := time.Since(start)

	res := sbseam.ExecResult{
		Stdout:       stdout.String(),
		Stderr:       stderr.String(),
		Duration:     dur,
		EffectiveEnv: envMap,
	}
	if err != nil {
		if errors.Is(execCtx.Err(), context.DeadlineExceeded) {
			res.TimedOut = true
			res.ExitCode = 124
			return res, nil
		}
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			res.ExitCode = exitErr.ExitCode()
			return res, nil
		}
		res.ExitCode = 1
		return res, err
	}
	return res, nil
}

func resolveArgv(argv []string) (string, []string) {
	if runtime.GOOS == "windows" && (argv[0] == "/bin/sh" || argv[0] == "/bin/bash" || argv[0] == "sh" || argv[0] == "bash") {
		if shPath, err := exec.LookPath("sh"); err == nil {
			return shPath, argv[1:]
		}
		if len(argv) >= 3 && argv[1] == "-c" {
			return "cmd", []string{"/C", argv[2]}
		}
	}
	return argv[0], argv[1:]
}

func (*instance) Cleanup() error { return nil }
