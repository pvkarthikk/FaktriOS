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

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func buildTestBinary(t *testing.T) (binPath, rootDir string) {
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
	ldflags := "-X github.com/pvkarthikk/FaktriOS/internal/version.Version=v0.1.1-test " +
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

	// AC-1.1
	t.Run("AC-1.1 version", func(t *testing.T) {
		out, errOut, code := runCLI(t, bin, root, "version", "--json")
		if code != 0 {
			t.Fatalf("exit %d: %s %s", code, out, errOut)
		}
		var info map[string]any
		if err := json.Unmarshal([]byte(out), &info); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		if info["version"] != "v0.1.1-test" || info["commit"] != "abc1234" {
			t.Fatalf("unexpected version payload: %+v", info)
		}
	})

	// AC-1.2
	t.Run("AC-1.2 init", func(t *testing.T) {
		tmp := t.TempDir()
		if out, errOut, code := runCLI(t, bin, root, "init", tmp, "--bay", "demo-api"); code != 0 {
			t.Fatalf("init exit %d: %s %s", code, out, errOut)
		}
		if out, errOut, code := runCLI(t, bin, root, "validate", filepath.Join(tmp, "faktri.yml"), "--tier", "v1-core", "--ci"); code != 0 {
			t.Fatalf("validate exit %d: %s %s", code, out, errOut)
		}
	})

	// AC-1.3 & AC-1.4
	t.Run("AC-1.3 core-only v1-core", func(t *testing.T) {
		for _, p := range []string{
			"examples/core-only/api-service/faktri.yml",
			"examples/core-only/web-client/faktri.yml",
		} {
			if out, errOut, code := runCLI(t, bin, root, "validate", p, "--tier", "v1-core", "--ci"); code != 0 {
				t.Fatalf("%s exit %d: %s %s", p, code, out, errOut)
			}
		}
	})
	t.Run("AC-1.4 showcase tiers", func(t *testing.T) {
		for _, p := range []string{
			"examples/payments-api/faktri.yml",
			"examples/web-app/faktri.yml",
		} {
			if out, errOut, code := runCLI(t, bin, root, "validate", p, "--ci"); code != 0 {
				t.Fatalf("%s default exit %d: %s %s", p, code, out, errOut)
			}
			if out, errOut, code := runCLI(t, bin, root, "validate", p, "--tier", "v1-core", "--ci"); code != 2 || !strings.Contains(out, "Q5") {
				t.Fatalf("%s expected exit 2 with Q5, got %d: %s %s", p, code, out, errOut)
			}
		}
	})

	// AC-1.5
	t.Run("AC-1.5 graph", func(t *testing.T) {
		for _, fm := range []string{"ascii", "dot", "mermaid", "json"} {
			if out, errOut, code := runCLI(t, bin, root, "graph", "--manifests", coreGlob, "--format", fm); code != 0 || !strings.Contains(out, "api") || !strings.Contains(out, "web") {
				t.Fatalf("graph %s exit %d: %s %s", fm, code, out, errOut)
			}
		}
	})

	// AC-1.6 (P1, P2)
	t.Run("AC-1.6 check-contracts openapi fixtures", func(t *testing.T) {
		base := filepath.Join("tests", "testdata", "openapi", "base.yaml")
		additive := filepath.Join("tests", "testdata", "openapi", "additive.yaml")
		breaking := filepath.Join("tests", "testdata", "openapi", "breaking.yaml")
		if out, errOut, code := runCLI(t, bin, root, "check-contracts", "api-service", "--ci", "--manifests", coreGlob, "--against", base, "--spec", additive); code != 0 {
			t.Fatalf("additive expected exit 0, got %d: %s %s", code, out, errOut)
		}
		for _, fm := range []string{"github-pr-comment", "gitlab-mr", "json", "sarif"} {
			if out, errOut, code := runCLI(t, bin, root, "check-contracts", "api-service", "--ci", "--manifests", coreGlob, "--against", base, "--spec", breaking, "--format", fm); code != 3 {
				t.Fatalf("breaking %s expected exit 3, got %d: %s %s", fm, code, out, errOut)
			}
		}
	})

	// AC-1.7 & AC-1.8 (T5)
	t.Run("AC-1.7 plan and AC-1.8 impact counts-only", func(t *testing.T) {
		if out, errOut, code := runCLI(t, bin, root, "plan", "api-service", "--event", "release", "--ci", "--manifests", coreGlob); code != 0 || !strings.Contains(out, "web-client") || !strings.Contains(out, "approve") {
			t.Fatalf("plan exit %d: %s %s", code, out, errOut)
		}
		outCounts, errOut, code := runCLI(t, bin, root, "impact", "api-service", "--counts-only", "--format", "github-pr-comment", "--manifests", coreGlob)
		if code != 0 || strings.Contains(outCounts, "web-client") || !strings.Contains(outCounts, "Total dependents | 1") {
			t.Fatalf("impact counts-only exit %d: %s %s", code, outCounts, errOut)
		}
	})

	// AC-1.18 (T2)
	t.Run("AC-1.18 T2 zero dependents notice", func(t *testing.T) {
		singleGlob := filepath.Join("examples", "core-only", "api-service", "faktri.yml")
		if out, errOut, code := runCLI(t, bin, root, "plan", "api-service", "--ci", "--manifests", singleGlob); code != 0 || !strings.Contains(out, "check out dependent repositories") {
			t.Fatalf("expected T2 notice, exit %d: %s %s", code, out, errOut)
		}
	})

	// AC-1.9..AC-1.14 & AC-1.17 (P5)
	t.Run("AC-1.9..1.14 negative rules and AC-1.17 on key", func(t *testing.T) {
		tmp := t.TempDir()
		write := func(name, content string) string {
			p := filepath.Join(tmp, name)
			_ = os.MkdirAll(filepath.Dir(p), 0o755)
			if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
				t.Fatal(err)
			}
			return p
		}
		pOn := write("onkey/faktri.yml", "apiVersion: faktri/v1\nbay: { id: on-key-bay, name: On Key }\ndeps: [{ bay: api-service, alias: api, on: [release], mode: approve }]\nflow: [{ id: verify, role: verify, harness: shell, command: 'true', allow_failure: false }]\n")
		if out, errOut, code := runCLI(t, bin, root, "validate", pOn, "--ci"); code != 0 {
			t.Fatalf("P5 on: key exit %d: %s %s", code, out, errOut)
		}
		for _, tc := range []struct{ name, body, rule string }{
			{"S2", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\nflow: [{ id: v, role: verify, harness: shell, command: 'echo ${inputs.x}', allow_failure: false }]\n", "S2"},
			{"S4", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\nflow: [{ id: v, role: verify, harness: shell, command: 'true', allow_failure: true }]\n", "S4"},
			{"S14", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg, workspace: { sandbox: { isolation: container, image: 'node:22' } } }\nflow: [{ id: v, role: verify, harness: shell, command: 'true', allow_failure: false }]\n", "S14"},
			{"S15", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\noutputs: { release: { source: '../escape.json' } }\nflow: [{ id: v, role: verify, harness: shell, command: 'true', allow_failure: false }]\n", "S15"},
			{"Q4", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\npolicy: { max_concurrent_runs: 1 }\nflow: [{ id: v, role: verify, harness: shell, command: 'true', allow_failure: false }]\n", "Q4"},
			{"Item01_codex_verify", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\nharnesses: { my-codex: { type: codex } }\nflow: [{ id: v, role: verify, harness: my-codex, command: 'true' }]\n", "S4"},
			{"Item02_missing_harness", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\nflow: [{ id: v, role: verify, harness: ghost, command: 'true' }]\n", "harness"},
			{"Item02_self_dep", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\ndeps: [{ bay: neg-bay, alias: self, on: [release], mode: notify }]\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n", "deps"},
			{"Item02_dup_trigger", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\ntriggers: [{ id: t1, type: cli }, { id: t1, type: cli }]\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n", "triggers"},
			{"Item02_4field_cron", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg }\ntriggers: [{ id: c1, type: cron, schedule: '0 9 * *' }]\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n", "triggers"},
			{"Item03_inplace_maxlines", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg, workspace: { strategy: in-place }, assembly_lines: { max_lines: 2 } }\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n", "F21"},
			{"Item03_inplace_parallel", "apiVersion: faktri/v1\nbay: { id: neg-bay, name: Neg, workspace: { strategy: in-place }, assembly_lines: { default_mode: parallel } }\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n", "F21"},
		} {
			p := write(tc.name+"/faktri.yml", tc.body)
			if out, errOut, code := runCLI(t, bin, root, "validate", p, "--ci"); code != 2 || !strings.Contains(out, tc.rule) {
				t.Fatalf("%s expected exit 2 with %s, got %d: %s %s", tc.name, tc.rule, code, out, errOut)
			}
		}
		write("cycle-a/faktri.yml", "apiVersion: faktri/v1\nbay: { id: cyc-a, name: A }\ndeps: [{ bay: cyc-b, alias: b, on: [release] }]\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n")
		write("cycle-b/faktri.yml", "apiVersion: faktri/v1\nbay: { id: cyc-b, name: B }\ndeps: [{ bay: cyc-a, alias: a, on: [release] }]\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n")
		if out, errOut, code := runCLI(t, bin, root, "graph", "--manifests", filepath.Join(tmp, "cycle-*", "faktri.yml")); code != 2 || !strings.Contains(errOut+out, "cycle") {
			t.Fatalf("cycle expected exit 2, got %d: %s %s", code, out, errOut)
		}
	})

	// AC-1.20: Cordis plugins list introspection, Sealed plugin flag, graph, and reversible unload.
	t.Run("AC-1.20 cordis plugins list and graph", func(t *testing.T) {
		out, errOut, code := runCLI(t, bin, root, "--profile", "ci", "plugins", "list", "--format", "json")
		if code != 0 {
			t.Fatalf("plugins list exit %d: %s %s", code, out, errOut)
		}
		var snap cordis.RegistrySnapshot
		if err := json.Unmarshal([]byte(out), &snap); err != nil {
			t.Fatalf("invalid snapshot json: %v\n%s", err, out)
		}
		if snap.Profile != "ci" || len(snap.Plugins) != 22 {
			t.Fatalf("expected profile=ci with 22 plugins, got profile=%q count=%d", snap.Profile, len(snap.Plugins))
		}
		var foundSealed bool
		wantAdapters := map[string]bool{
			"contract/openapi":  false,
			"contract/protobuf": false,
			"contract/graphql":  false,
			"contract/ts-types": false,
		}
		for _, p := range snap.Plugins {
			if p.State != cordis.StateActive {
				t.Fatalf("plugin %s not active: %s", p.Name, p.State)
			}
			if p.Name == "manifest/rules-security" && p.Sealed {
				foundSealed = true
			}
			if _, ok := wantAdapters[p.Name]; ok {
				wantAdapters[p.Name] = true
			}
		}
		if !foundSealed {
			t.Fatalf("expected manifest/rules-security to be marked sealed: true")
		}
		for name, found := range wantAdapters {
			if !found {
				t.Fatalf("expected contract adapter %s to be active in ci profile", name)
			}
		}
		mermaidOut, errOut, code := runCLI(t, bin, root, "plugins", "list", "--format", "mermaid")
		if code != 0 || !strings.Contains(mermaidOut, "flowchart LR") || !strings.Contains(mermaidOut, "plg_core_schemas") {
			t.Fatalf("unexpected mermaid plugins output exit=%d: %s %s", code, mermaidOut, errOut)
		}

		// Verify unloading a CLI plugin removes its Cobra subcommand cleanly.
		ctx, err := profiles.NewCIContext()
		if err != nil {
			t.Fatal(err)
		}
		defer ctx.Dispose()
		reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
		before := len(reg.Root().Commands())
		ctx.Dispose()
		if after := len(reg.Root().Commands()); after != 0 || before == 0 {
			t.Fatalf("expected all commands removed on dispose: before=%d after=%d", before, after)
		}
	})
}
