package manifest

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func repoRoot(t *testing.T) string {
	t.Helper()
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Clean(filepath.Join(wd, "..", ".."))
}

func hasRule(diags []Diagnostic, rule string) bool {
	for _, d := range diags {
		if d.Rule == rule && d.Severity == "error" {
			return true
		}
	}
	return false
}

func TestExampleManifestsValidate(t *testing.T) {
	root := repoRoot(t)

	coreOnly := []string{
		"examples/core-only/api-service/faktri.yml",
		"examples/core-only/web-client/faktri.yml",
	}
	for _, rel := range coreOnly {
		t.Run("core/"+rel, func(t *testing.T) {
			lm, err := LoadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("LoadFile failed: %v", err)
			}
			diags := Validate(lm, ValidateOptions{Tier: "v1-core"})
			if HasErrors(diags) {
				t.Fatalf("expected core-only manifest to pass --tier v1-core, got: %+v", diags)
			}
		})
	}

	showcases := []string{
		"examples/payments-api/faktri.yml",
		"examples/web-app/faktri.yml",
	}
	for _, rel := range showcases {
		t.Run("showcase/"+rel, func(t *testing.T) {
			lm, err := LoadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatalf("LoadFile failed: %v", err)
			}
			diags := Validate(lm, ValidateOptions{})
			if HasErrors(diags) {
				t.Fatalf("expected showcase manifest to pass default validate, got: %+v", diags)
			}
			tierDiags := Validate(lm, ValidateOptions{Tier: "v1-core"})
			if !hasRule(tierDiags, "Q5") {
				t.Fatalf("expected showcase manifest to fail --tier v1-core with Q5, got: %+v", tierDiags)
			}
		})
	}
}

// TestOnKeyPreservedAsString (P5): ensures unquoted `on:` under `deps[]` is
// never parsed as YAML 1.1 boolean `true` and validates cleanly against Draft 2020-12.
func TestOnKeyPreservedAsString(t *testing.T) {
	src := `apiVersion: faktri/v1
bay:
  id: consumer-app
  name: Consumer App
  workspace:
    strategy: git-worktree
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/toolchain-node22@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
harnesses:
  ci-shell:
    type: shell
    command: /bin/bash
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
	lm, err := LoadBytes("consumer/faktri.yml", []byte(src))
	if err != nil {
		t.Fatalf("LoadBytes failed: %v", err)
	}
	depsRaw, ok := lm.Raw["deps"].([]any)
	if !ok || len(depsRaw) != 1 {
		t.Fatalf("expected 1 dep in raw map, got %#v", lm.Raw["deps"])
	}
	depMap, ok := depsRaw[0].(map[string]any)
	if !ok {
		t.Fatalf("expected dep map, got %#v", depsRaw[0])
	}
	onVal, hasOn := depMap["on"]
	if !hasOn {
		t.Fatalf("expected string key 'on' in dep map, got keys: %#v", depMap)
	}
	if _, hasTrue := depMap["true"]; hasTrue {
		t.Fatalf("found coerced key 'true' instead of 'on'")
	}
	onList, ok := onVal.([]any)
	if !ok || len(onList) != 2 || onList[0] != "release" || onList[1] != "withdraw" {
		t.Fatalf("unexpected deps[0].on value: %#v", onVal)
	}
	if len(lm.Manifest.Deps[0].On) != 2 || lm.Manifest.Deps[0].On[0] != "release" || lm.Manifest.Deps[0].On[1] != "withdraw" {
		t.Fatalf("unexpected typed Deps[0].On: %#v", lm.Manifest.Deps[0].On)
	}
	if diags := Validate(lm, ValidateOptions{}); HasErrors(diags) {
		t.Fatalf("expected valid manifest with unquoted on:, got: %+v", diags)
	}
}

func TestSecurityAndQueueRules(t *testing.T) {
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
harnesses:
  ci-shell:
    type: shell
    command: /bin/bash
flow:
  - id: verify
    role: verify
    harness: ci-shell
    command: echo ok
    allow_failure: false
`

	cases := []struct {
		name     string
		yaml     string
		wantRule string
	}{
		{
			name:     "S2 interpolation in command",
			yaml:     strings.Replace(base, "echo ok", "echo ${inputs.foo}", 1),
			wantRule: "S2",
		},
		{
			name:     "S2 interpolation in prompt",
			yaml:     base + "  - id: build\n    role: build\n    harness: ci-shell\n    prompt: Use ${deps.api.version}\n",
			wantRule: "S2",
		},
		{
			name:     "S4 verify allow_failure true",
			yaml:     strings.Replace(base, "allow_failure: false", "allow_failure: true", 1),
			wantRule: "S4",
		},
		{
			name:     "S4 land missing verify ancestor",
			yaml:     base + "  - id: land\n    role: land\n    harness: ci-shell\n",
			wantRule: "S4",
		},
		{
			name:     "S14 mutable sandbox image tag",
			yaml:     strings.Replace(base, "ghcr.io/faktrios/toolchain-node22@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d", "node:22", 1),
			wantRule: "S14",
		},
		{
			name:     "S15 parent traversal path",
			yaml:     base + "outputs:\n  release:\n    source: ../outside.json\n",
			wantRule: "S15",
		},
		{
			name:     "S15 absolute unix path",
			yaml:     base + "outputs:\n  release:\n    source: /etc/passwd\n",
			wantRule: "S15",
		},
		{
			name:     "S15 remote http schema ref",
			yaml:     base + "inputs:\n  $ref: https://evil.example/schema.json\n",
			wantRule: "S15",
		},
		{
			name:     "Q4 removed max_concurrent_runs",
			yaml:     base + "policy:\n  max_concurrent_runs: 1\n",
			wantRule: "Q4",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lm, err := LoadBytes("test/faktri.yml", []byte(tc.yaml))
			if err != nil {
				t.Fatalf("LoadBytes failed: %v", err)
			}
			diags := Validate(lm, ValidateOptions{})
			if !hasRule(diags, tc.wantRule) {
				t.Fatalf("expected rule %s error, got: %+v", tc.wantRule, diags)
			}
		})
	}
}

func TestSymlinkEscapeBlocked(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation may require elevated privileges on Windows")
	}
	outsideDir := t.TempDir()
	outsideFile := filepath.Join(outsideDir, "secret.yaml")
	if err := os.WriteFile(outsideFile, []byte("openapi: 3.0.3\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	bayDir := t.TempDir()
	linkPath := filepath.Join(bayDir, "escape.yaml")
	if err := os.Symlink(outsideFile, linkPath); err != nil {
		t.Fatal(err)
	}
	if err := CheckContainedPath(bayDir, "escape.yaml"); err == nil {
		t.Fatalf("expected symlink escape to be rejected")
	}
}

func TestInitBayProducesValidV1Core(t *testing.T) {
	dir := t.TempDir()
	path, err := InitBay(dir, "demo-api", "go")
	if err != nil {
		t.Fatalf("InitBay failed: %v", err)
	}
	lm, err := LoadFile(path)
	if err != nil {
		t.Fatalf("LoadFile failed: %v", err)
	}
	diags := Validate(lm, ValidateOptions{Tier: "v1-core"})
	if HasErrors(diags) {
		t.Fatalf("scaffolded manifest failed validation: %+v", diags)
	}
}
