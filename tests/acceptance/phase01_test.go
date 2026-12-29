//go:build acceptance

package acceptance

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func buildTestBinary(t *testing.T) (binPath string, rootDir string) {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	rootDir = filepath.Clean(filepath.Join(wd, "..", ".."))
	name := "faktri"
	if runtime.GOOS == "windows" {
		name = "faktri.exe"
	}
	binPath = filepath.Join(t.TempDir(), name)
	ldflags := "-X github.com/pvkarthikk/FaktriOS/internal/version.Version=v0.1.0-test " +
		"-X github.com/pvkarthikk/FaktriOS/internal/version.Commit=abc1234 " +
		"-X github.com/pvkarthikk/FaktriOS/internal/version.BuildDate=2026-12-29T00:00:00Z"

	cmd := exec.Command("go", "build", "-ldflags", ldflags, "-o", binPath, "./cmd/faktri")
	cmd.Dir = rootDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go build failed: %v\n%s", err, string(out))
	}
	return binPath, rootDir
}

func runCLI(t *testing.T, bin, dir string, args ...string) (stdout, stderr string, code int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	if err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			code = exitErr.ExitCode()
		} else {
			t.Fatalf("exec failed: %v", err)
		}
	}
	return outBuf.String(), errBuf.String(), code
}

func TestPhase01Acceptance(t *testing.T) {
	bin, root := buildTestBinary(t)
	coreGlob := filepath.Join("examples", "core-only", "*", "faktri.yml")

	// AC-1.1: version --json with ldflags injection.
	t.Run("AC-1.1 version", func(t *testing.T) {
		out, errOut, code := runCLI(t, bin, root, "version", "--json")
		if code != 0 {
			t.Fatalf("exit %d: %s %s", code, out, errOut)
		}
		var info map[string]any
		if err := json.Unmarshal([]byte(out), &info); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		if info["version"] != "v0.1.0-test" || info["commit"] != "abc1234" {
			t.Fatalf("unexpected version payload: %+v", info)
		}
	})

	// AC-1.2: init produces valid v1-core manifest.
	t.Run("AC-1.2 init", func(t *testing.T) {
		tmp := t.TempDir()
		out, errOut, code := runCLI(t, bin, root, "init", tmp, "--bay", "demo-api")
		if code != 0 {
			t.Fatalf("init exit %d: %s %s", code, out, errOut)
		}
		out, errOut, code = runCLI(t, bin, root, "validate", filepath.Join(tmp, "faktri.yml"), "--tier", "v1-core", "--ci")
		if code != 0 {
			t.Fatalf("validate exit %d: %s %s", code, out, errOut)
		}
	})

	// AC-1.3 & AC-1.4: core-only passes --tier v1-core; showcases pass default & fail --tier v1-core.
	t.Run("AC-1.3 core-only v1-core", func(t *testing.T) {
		for _, p := range []string{
			"examples/core-only/api-service/faktri.yml",
			"examples/core-only/web-client/faktri.yml",
		} {
			out, errOut, code := runCLI(t, bin, root, "validate", p, "--tier", "v1-core", "--ci")
			if code != 0 {
				t.Fatalf("%s exit %d: %s %s", p, code, out, errOut)
			}
		}
	})
	t.Run("AC-1.4 showcase tiers", func(t *testing.T) {
		for _, p := range []string{
			"examples/payments-api/faktri.yml",
			"examples/web-app/faktri.yml",
		} {
			out, errOut, code := runCLI(t, bin, root, "validate", p, "--ci")
			if code != 0 {
				t.Fatalf("%s default exit %d: %s %s", p, code, out, errOut)
			}
			out, errOut, code = runCLI(t, bin, root, "validate", p, "--tier", "v1-core", "--ci")
			if code != 2 || !strings.Contains(out, "Q5") {
				t.Fatalf("%s expected exit 2 with Q5, got %d: %s %s", p, code, out, errOut)
			}
		}
	})

	// AC-1.5: graph formats.
	t.Run("AC-1.5 graph", func(t *testing.T) {
		for _, fm := range []string{"ascii", "dot", "mermaid", "json"} {
			out, errOut, code := runCLI(t, bin, root, "graph", "--manifests", coreGlob, "--format", fm)
			if code != 0 || !strings.Contains(out, "api") || !strings.Contains(out, "web") {
				t.Fatalf("graph %s exit %d: %s %s", fm, code, out, errOut)
			}
		}
	})

	// AC-1.6 (P1, P2): check-contracts against OpenAPI fixtures.
	t.Run("AC-1.6 check-contracts openapi fixtures", func(t *testing.T) {
		base := filepath.Join("tests", "testdata", "openapi", "base.yaml")
		additive := filepath.Join("tests", "testdata", "openapi", "additive.yaml")
		breaking := filepath.Join("tests", "testdata", "openapi", "breaking.yaml")

		out, errOut, code := runCLI(t, bin, root, "check-contracts", "api-service", "--ci", "--manifests", coreGlob, "--against", base, "--spec", additive)
		if code != 0 {
			t.Fatalf("additive expected exit 0, got %d: %s %s", code, out, errOut)
		}
		for _, fm := range []string{"github-pr-comment", "gitlab-mr", "json", "sarif"} {
			out, errOut, code = runCLI(t, bin, root, "check-contracts", "api-service", "--ci", "--manifests", coreGlob, "--against", base, "--spec", breaking, "--format", fm)
			if code != 3 {
				t.Fatalf("breaking %s expected exit 3, got %d: %s %s", fm, code, out, errOut)
			}
		}
	})

	// AC-1.7 & AC-1.8 (T5): plan and impact including --counts-only.
	t.Run("AC-1.7 plan and AC-1.8 impact counts-only", func(t *testing.T) {
		out, errOut, code := runCLI(t, bin, root, "plan", "api-service", "--event", "release", "--ci", "--manifests", coreGlob)
		if code != 0 || !strings.Contains(out, "web-client") || !strings.Contains(out, "approve") {
			t.Fatalf("plan exit %d: %s %s", code, out, errOut)
		}

		outFull, errOut, code := runCLI(t, bin, root, "impact", "api-service", "--format", "github-pr-comment", "--manifests", coreGlob)
		if code != 0 || !strings.Contains(outFull, "web-client") {
			t.Fatalf("impact full exit %d: %s %s", code, outFull, errOut)
		}
		outCounts, errOut, code := runCLI(t, bin, root, "impact", "api-service", "--counts-only", "--format", "github-pr-comment", "--manifests", coreGlob)
		if code != 0 {
			t.Fatalf("impact counts-only exit %d: %s %s", code, outCounts, errOut)
		}
		if strings.Contains(outCounts, "web-client") {
			t.Fatalf("counts-only leaked dependent name:\n%s", outCounts)
		}
		if !strings.Contains(outCounts, "Total dependents | 1") {
			t.Fatalf("counts-only missing aggregate count:\n%s", outCounts)
		}
	})

	// AC-1.18 (T2): zero dependents reminder in CI mode.
	t.Run("AC-1.18 T2 zero dependents notice", func(t *testing.T) {
		singleGlob := filepath.Join("examples", "core-only", "api-service", "faktri.yml")
		out, errOut, code := runCLI(t, bin, root, "plan", "api-service", "--ci", "--manifests", singleGlob)
		if code != 0 || !strings.Contains(out, "check out dependent repositories") {
			t.Fatalf("expected T2 zero-dependents notice, exit %d: %s %s", code, out, errOut)
		}
	})

	// AC-1.9..AC-1.14 & AC-1.17 (P5): negative rules and unquoted on: key.
	t.Run("AC-1.9..1.14 negative rules and AC-1.17 on key", func(t *testing.T) {
		tmp := t.TempDir()
		write := func(name, content string) string {
			p := filepath.Join(tmp, name)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		}

		// P5: unquoted `on:` under deps[].
		pOn := write("onkey/faktri.yml", `apiVersion: faktri/v1
bay: { id: on-key-bay, name: On Key Bay }
deps:
  - bay: api-service
    alias: api
    on:
      - release
    mode: approve
flow:
  - id: verify
    role: verify
    harness: s
    command: "true"
    allow_failure: false
`)
		if out, errOut, code := runCLI(t, bin, root, "validate", pOn, "--ci"); code != 0 {
			t.Fatalf("P5 on: key validate exit %d: %s %s", code, out, errOut)
		}

		// S2, S4, S14, S15, Q4.
		negCases := []struct {
			name string
			body string
			rule string
		}{
			{"S2", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\nflow: [{ id: v, role: verify, harness: s, command: 'echo ${inputs.x}', allow_failure: false }]\n", "S2"},
			{"S4", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\nflow: [{ id: v, role: verify, harness: s, command: 'true', allow_failure: true }]\n", "S4"},
			{"S14", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg, workspace: { sandbox: { isolation: container, image: 'node:22' } } }\nflow: [{ id: v, role: verify, harness: s, command: 'true', allow_failure: false }]\n", "S14"},
			{"S15", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\noutputs: { release: { source: '../escape.json' } }\nflow: [{ id: v, role: verify, harness: s, command: 'true', allow_failure: false }]\n", "S15"},
			{"Q4", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\npolicy: { max_concurrent_runs: 1 }\nflow: [{ id: v, role: verify, harness: s, command: 'true', allow_failure: false }]\n", "Q4"},
		}
		for _, tc := range negCases {
			p := write(tc.name+"/faktri.yml", tc.body)
			out, errOut, code := runCLI(t, bin, root, "validate", p, "--ci")
			if code != 2 || !strings.Contains(out, tc.rule) {
				t.Fatalf("%s expected exit 2 with %s, got %d: %s %s", tc.name, tc.rule, code, out, errOut)
			}
		}

		// Cycle detection.
		write("cycle-a/faktri.yml", "apiVersion: faktri/v1\nbay: { id: cyc-a, name: A }\ndeps: [{ bay: cyc-b, alias: b, on: [release] }]\nflow: [{ id: v, role: verify, harness: s, command: 'true' }]\n")
		write("cycle-b/faktri.yml", "apiVersion: faktri/v1\nbay: { id: cyc-b, name: B }\ndeps: [{ bay: cyc-a, alias: a, on: [release] }]\nflow: [{ id: v, role: verify, harness: s, command: 'true' }]\n")
		cycGlob := filepath.Join(tmp, "cycle-*", "faktri.yml")
		if out, errOut, code := runCLI(t, bin, root, "graph", "--manifests", cycGlob); code != 2 || !strings.Contains(errOut+out, "cycle") {
			t.Fatalf("cycle expected exit 2, got %d: %s %s", code, out, errOut)
		}
	})
}
