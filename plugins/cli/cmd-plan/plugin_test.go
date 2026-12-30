package cmdplan_test

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestP0_11_PlanEvaluatesPayloadWhenAndSchemasAndP0_10_MultiProvider(t *testing.T) {
	dir := t.TempDir()
	prov1 := filepath.Join(dir, "prov1")
	prov2 := filepath.Join(dir, "prov2")
	cons := filepath.Join(dir, "cons")
	for _, d := range []string{prov1, prov2, cons} {
		_ = os.MkdirAll(d, 0o755)
	}

	_ = os.WriteFile(filepath.Join(prov1, "faktri.yml"), []byte(`apiVersion: faktri/v1
bay:
  id: prov-ok
  name: Prov OK
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
outputs:
  release:
    schema:
      type: object
      required: [version, env]
      properties:
        version: { type: string }
        env: { type: string }
harnesses:
  ci-shell: { type: shell }
flow:
  - { id: build, role: build, harness: ci-shell, command: "echo ok" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "echo ok" }
`), 0o644)

	_ = os.WriteFile(filepath.Join(prov2, "faktri.yml"), []byte(`apiVersion: faktri/v1
bay:
  id: prov-bad
  name: Prov Bad
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
outputs:
  release:
    schema:
      type: object
      required: [ver]
      properties:
        ver: { type: integer }
harnesses:
  ci-shell: { type: shell }
flow:
  - { id: build, role: build, harness: ci-shell, command: "echo ok" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "echo ok" }
`), 0o644)

	_ = os.WriteFile(filepath.Join(cons, "faktri.yml"), []byte(`apiVersion: faktri/v1
bay:
  id: cons-a
  name: Consumer A
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: prov-ok
    alias: ok
    on: [release]
    mode: auto
    when: "$.payload.env == 'prod'"
    input_schema:
      type: object
      required: [version]
      properties:
        version: { type: string }
    map:
      v: $.payload.version
  - bay: prov-bad
    alias: bad
    on: [release]
    mode: auto
    input_schema:
      type: object
      required: [ver]
      properties:
        ver: { type: string }
harnesses:
  ci-shell: { type: shell }
flow:
  - { id: build, role: build, harness: ci-shell, command: "echo ok" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "echo ok" }
`), 0o644)

	glob := filepath.Join(dir, "**", "faktri.yml")

	// 1. P0.11: plan --payload filtering out dependent via `when`.
	devPayload := filepath.Join(dir, "dev.json")
	_ = os.WriteFile(devPayload, []byte(`{"version":"1.0.0","env":"dev"}`), 0o644)

	runCLI := func(args ...string) (string, error) {
		ctx, err := profiles.NewContext("ci")
		if err != nil {
			t.Fatalf("mount ci-stateless: %v", err)
		}
		defer ctx.Dispose()
		reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
		var out bytes.Buffer
		root := reg.Root()
		root.SetOut(&out)
		root.SetErr(&out)
		root.SetArgs(args)
		err = root.Execute()
		return out.String(), err
	}

	out, err := runCLI("plan", "prov-ok", "--manifests", glob, "--payload", devPayload, "--format", "json")
	if err != nil {
		t.Fatalf("P0.11 valid dev payload plan failed: %v\n%s", err, out)
	}
	if !strings.Contains(out, `"filtered_out"`) {
		t.Fatalf("P0.11 expected filtered_out for env=dev, got:\n%s", out)
	}

	// 2. P0.11: plan --payload with invalid schema fails with Contract exit code!
	badPayload := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(badPayload, []byte(`{"version":123,"env":"prod"}`), 0o644)
	outBad, errBad := runCLI("plan", "prov-ok", "--manifests", glob, "--payload", badPayload, "--format", "json")
	if exitcode.Code(errBad) != exitcode.Contract || !strings.Contains(outBad, `"schema_mismatch"`) {
		t.Fatalf("P0.11 expected exitcode.Contract + schema_mismatch, got err=%v out:\n%s", errBad, outBad)
	}

	// 3. P0.10: check-contracts --strict with NO bay-id MUST check ALL providers (prov-ok AND prov-bad) and fail on prov-bad!
	outChk, errChk := runCLI("check-contracts", "--strict", "--manifests", glob, "--format", "json")
	if exitcode.Code(errChk) != exitcode.Contract || !strings.Contains(outChk, "prov-bad") {
		t.Fatalf("P0.10 multi-provider check-contracts --strict must catch prov-bad, got err=%v out:\n%s", errChk, outChk)
	}
}
