package manifest_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func hasRule(diags []mseam.Diagnostic, rule string) bool {
	for _, d := range diags {
		if d.Rule == rule && d.Severity == "error" {
			return true
		}
	}
	return false
}

func newManifestContext(t *testing.T) (*cordis.Context, mseam.Loader, mseam.Validator, mseam.Scaffold) {
	t.Helper()
	ctx, err := profiles.NewCIContext()
	if err != nil {
		t.Fatalf("NewCIContext failed: %v", err)
	}
	t.Cleanup(ctx.Dispose)
	ldr, err := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	if err != nil {
		t.Fatal(err)
	}
	val, err := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)
	if err != nil {
		t.Fatal(err)
	}
	scaf, err := cordis.MustUse[mseam.Scaffold](ctx, mseam.ScaffoldKey)
	if err != nil {
		t.Fatal(err)
	}
	return ctx, ldr, val, scaf
}

func TestExampleManifestsValidate(t *testing.T) {
	root := repoRoot(t)
	_, ldr, val, _ := newManifestContext(t)

	for _, rel := range []string{
		"examples/core-only/api-service/faktri.yml",
		"examples/core-only/web-client/faktri.yml",
	} {
		t.Run("core/"+rel, func(t *testing.T) {
			lm, err := ldr.LoadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("LoadFile: %v", err)
			}
			diags := val.Validate(lm, mseam.ValidateOptions{Tier: "v1-core"})
			if mseam.HasErrors(diags) {
				t.Fatalf("expected valid v1-core, got: %+v", diags)
			}
		})
	}
	for _, rel := range []string{
		"examples/payments-api/faktri.yml",
		"examples/web-app/faktri.yml",
	} {
		t.Run("showcase/"+rel, func(t *testing.T) {
			lm, err := ldr.LoadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("LoadFile: %v", err)
			}
			if diags := val.Validate(lm, mseam.ValidateOptions{}); mseam.HasErrors(diags) {
				t.Fatalf("expected showcase valid default, got: %+v", diags)
			}
			if diags := val.Validate(lm, mseam.ValidateOptions{Tier: "v1-core"}); !hasRule(diags, "Q5") {
				t.Fatalf("expected Q5 under --tier v1-core, got: %+v", diags)
			}
		})
	}
}

func TestOnKeyPreservedAsString(t *testing.T) {
	_, ldr, val, _ := newManifestContext(t)
	src := `apiVersion: faktri/v1
bay: { id: consumer-app, name: Consumer App, workspace: { sandbox: { isolation: os-sandbox, network: none } } }
harnesses: { ci-shell: { type: shell, command: /bin/bash } }
deps:
  - bay: provider-api
    alias: api
    on:
      - release
      - withdraw
    mode: approve
flow:
  - id: verify
    role: verify
    harness: ci-shell
    command: echo ok
    allow_failure: false
`
	lm, err := ldr.LoadBytes("consumer/faktri.yml", []byte(src))
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}
	depMap := lm.Raw["deps"].([]any)[0].(map[string]any)
	if _, ok := depMap["on"]; !ok {
		t.Fatalf("expected string key 'on', got %#v", depMap)
	}
	if _, bad := depMap["true"]; bad {
		t.Fatalf("YAML coerced 'on:' into 'true'")
	}
	if diags := val.Validate(lm, mseam.ValidateOptions{}); mseam.HasErrors(diags) {
		t.Fatalf("unexpected validation errors: %+v", diags)
	}
}

func TestSecurityAndQueueRules(t *testing.T) {
	_, ldr, val, _ := newManifestContext(t)
	base := `apiVersion: faktri/v1
bay:
  id: test-bay
  name: Test Bay
  workspace:
    strategy: git-worktree
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/toolchain-node22@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses: { ci-shell: { type: shell, command: /bin/bash } }
flow:
  - id: verify
    role: verify
    harness: ci-shell
    command: echo ok
    allow_failure: false
`
	cases := []struct{ name, yaml, rule string }{
		{"S2 command", strings.Replace(base, "echo ok", "echo ${inputs.foo}", 1), "S2"},
		{"S2 prompt", base + "  - { id: b, role: build, harness: ci-shell, prompt: '${deps.api.ver}' }\n", "S2"},
		{"S4 allow_failure", strings.Replace(base, "allow_failure: false", "allow_failure: true", 1), "S4"},
		{"S4 missing verify", base + "  - { id: land, role: land, harness: ci-shell }\n", "S4"},
		{"S14 unpinned image", strings.Replace(base, "ghcr.io/faktrios/toolchain-node22@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d", "node:22", 1), "S14"},
		{"S15 traversal", base + "outputs: { release: { source: '../outside.json' } }\n", "S15"},
		{"S15 absolute", base + "outputs: { release: { source: '/etc/passwd' } }\n", "S15"},
		{"S15 http ref", base + "inputs: { '$ref': 'https://evil.example/s.json' }\n", "S15"},
		{"Q4 max_concurrent_runs", base + "policy: { max_concurrent_runs: 1 }\n", "Q4"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lm, err := ldr.LoadBytes("t/faktri.yml", []byte(tc.yaml))
			if err != nil {
				t.Fatalf("LoadBytes: %v", err)
			}
			if diags := val.Validate(lm, mseam.ValidateOptions{}); !hasRule(diags, tc.rule) {
				t.Fatalf("expected rule %s, got: %+v", tc.rule, diags)
			}
		})
	}
}

func TestDynamicRulePluginAndDisposal(t *testing.T) {
	ctx, ldr, val, _ := newManifestContext(t)
	lm, err := ldr.LoadBytes("x/faktri.yml", []byte(`apiVersion: faktri/v1
bay: { id: custom-rule, name: Custom Rule }
flow: [{ id: v, role: verify, harness: shell, command: "true" }]
`))
	if err != nil {
		t.Fatal(err)
	}

	// Mount a custom rule plugin onto manifest/validate waterfall.
	scope, err := ctx.Plugin(cordis.FuncPlugin{
		ID: "test/custom-rule",
		Fn: func(c *cordis.Context, _ any) error {
			_, err := c.Waterfall(mseam.EventValidate, func(_ *cordis.Context, p any, next cordis.WaterfallNext) (any, error) {
				req := p.(*mseam.ValidateRequest)
				req.Diagnostics = append(req.Diagnostics, mseam.Diagnostic{Rule: "CUSTOM", Path: "$", Message: "boom", Severity: "error"})
				return next(req)
			})
			return err
		},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(val.Validate(lm, mseam.ValidateOptions{}), "CUSTOM") {
		t.Fatalf("expected CUSTOM rule diagnostic while plugin mounted")
	}

	// Dispose -> reversible effect removes the listener immediately.
	scope.Dispose()
	if hasRule(val.Validate(lm, mseam.ValidateOptions{}), "CUSTOM") {
		t.Fatalf("expected CUSTOM rule removed after dispose")
	}
}

func TestSymlinkEscapeAndScaffold(t *testing.T) {
	if runtime.GOOS != "windows" {
		outside := filepath.Join(t.TempDir(), "secret.yaml")
		if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		bayDir := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(bayDir, "escape.yaml")); err != nil {
			t.Fatal(err)
		}
		if err := mseam.CheckContainedPath(bayDir, "escape.yaml"); err == nil {
			t.Fatalf("expected symlink escape rejection")
		}
	}

	_, ldr, val, scaf := newManifestContext(t)
	p, err := scaf.InitBay(t.TempDir(), "demo-api", "go")
	if err != nil {
		t.Fatal(err)
	}
	lm, err := ldr.LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if diags := val.Validate(lm, mseam.ValidateOptions{Tier: "v1-core"}); mseam.HasErrors(diags) {
		t.Fatalf("scaffold invalid: %+v", diags)
	}
}

func TestItems01_02_03_ManifestValidationRules(t *testing.T) {
	_, ldr, val, _ := newManifestContext(t)
	check := func(name, yaml, wantRule string, wantErr bool) {
		t.Run(name, func(t *testing.T) {
			lm, err := ldr.LoadBytes("t/faktri.yml", []byte(yaml))
			if err != nil {
				t.Fatalf("LoadBytes: %v", err)
			}
			diags := val.Validate(lm, mseam.ValidateOptions{})
			hasErr := mseam.HasErrors(diags)
			if hasErr != wantErr {
				t.Fatalf("wantErr=%v got=%v diags=%+v", wantErr, hasErr, diags)
			}
			if wantRule != "" && !hasRule(diags, wantRule) {
				t.Fatalf("expected rule %s, got diags=%+v", wantRule, diags)
			}
		})
	}

	// Item 01: verify must resolve to a deterministic harness type.
	check("01 codex alias verify rejected", `apiVersion: faktri/v1
bay: { id: det-bay, name: Det }
harnesses:
  my-verifier: { type: codex }
flow:
  - { id: verify, role: verify, harness: my-verifier, command: "true" }
`, "S4", true)
	check("01 custom agentic true verify rejected", `apiVersion: faktri/v1
bay: { id: det-bay, name: Det }
harnesses:
  my-custom: { type: custom, agentic: true, plugin_sha256: "0000000000000000000000000000000000000000000000000000000000000000" }
flow:
  - { id: verify, role: verify, harness: my-custom, command: "true" }
`, "S4", true)
	check("01 custom agentic false verify allowed", `apiVersion: faktri/v1
bay: { id: det-bay, name: Det, workspace: { sandbox: { isolation: os-sandbox, network: none } } }
harnesses:
  my-custom: { type: custom, agentic: false, plugin_sha256: "0000000000000000000000000000000000000000000000000000000000000000" }
flow:
  - { id: verify, role: verify, harness: my-custom, command: "true" }
`, "", false)

	// Item 02: missing harness, self-dependency, duplicate trigger IDs, 4-field cron.
	check("02 missing harness rejected", `apiVersion: faktri/v1
bay: { id: miss-bay, name: Miss }
flow:
  - { id: verify, role: verify, harness: nonexistent, command: "true" }
`, "harness", true)
	check("02 self dependency rejected", `apiVersion: faktri/v1
bay: { id: self-bay, name: Self }
deps:
  - { bay: self-bay, alias: me, on: [release], mode: notify }
flow:
  - { id: verify, role: verify, harness: shell, command: "true" }
`, "deps", true)
	check("02 local-factory self dependency rejected", `apiVersion: faktri/v1
bay: { id: self-bay, name: Self }
deps:
  - { bay: local-factory/self-bay, alias: me, on: [release], mode: notify }
flow:
  - { id: verify, role: verify, harness: shell, command: "true" }
`, "deps", true)
	check("02 duplicate trigger id rejected", `apiVersion: faktri/v1
bay: { id: trig-bay, name: Trig }
triggers:
  - { id: nightly, type: cron, schedule: "0 9 * * *" }
  - { id: nightly, type: cli }
flow:
  - { id: verify, role: verify, harness: shell, command: "true" }
`, "triggers", true)
	check("02 four-field cron rejected", `apiVersion: faktri/v1
bay: { id: cron-bay, name: Cron }
triggers:
  - { id: nightly, type: cron, schedule: "0 9 * *" }
flow:
  - { id: verify, role: verify, harness: shell, command: "true" }
`, "triggers", true)
	check("02 valid five-field cron allowed", `apiVersion: faktri/v1
bay: { id: cron-bay, name: Cron, workspace: { sandbox: { isolation: os-sandbox, network: none } } }
triggers:
  - { id: nightly, type: cron, schedule: "0 9 * * MON-FRI" }
flow:
  - { id: verify, role: verify, harness: shell, command: "true" }
`, "", false)

	// Item 03: in-place workspace rejects max_lines > 1 and default_mode: parallel.
	check("03 in-place max_lines=2 rejected", `apiVersion: faktri/v1
bay:
  id: ip-bay
  name: InPlace
  workspace: { strategy: in-place }
  assembly_lines: { max_lines: 2 }
flow:
  - { id: verify, role: verify, harness: shell, command: "true" }
`, "F21", true)
	check("03 in-place default_mode=parallel rejected", `apiVersion: faktri/v1
bay:
  id: ip-bay
  name: InPlace
  workspace: { strategy: in-place }
  assembly_lines: { default_mode: parallel }
flow:
  - { id: verify, role: verify, harness: shell, command: "true" }
`, "F21", true)
}
