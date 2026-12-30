package manifest_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func loadAndValidate(t *testing.T, ctx *cordis.Context, yamlBody string, opts mseam.ValidateOptions) (*mseam.LoadedManifest, []mseam.Diagnostic) {
	t.Helper()
	p := filepath.Join(t.TempDir(), "faktri.yml")
	if err := os.WriteFile(p, []byte(yamlBody), 0o644); err != nil {
		t.Fatal(err)
	}
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	val, _ := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)
	lm, err := ldr.LoadFile(p)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	return lm, val.Validate(lm, opts)
}

func hasDiag(diags []mseam.Diagnostic, substr string) bool {
	for _, d := range diags {
		if strings.Contains(strings.ToLower(d.Message), strings.ToLower(substr)) || strings.Contains(strings.ToLower(d.Path), strings.ToLower(substr)) {
			return true
		}
	}
	return false
}

func TestSPEC13_OutputsWithdrawValidatedAndRejectedInV1Core(t *testing.T) {
	ctx, err := profiles.NewContext("ci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctx.Dispose)

	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	val, _ := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)
	exPath := filepath.Join("..", "..", "examples", "payments-api", "faktri.yml")
	lm, err := ldr.LoadFile(exPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range []string{"release", "deploy", "withdraw"} {
		if _, ok := lm.Manifest.Outputs[ev]; !ok {
			t.Fatalf("expected examples/payments-api/faktri.yml to declare outputs.%s", ev)
		}
	}
	if diags := val.Validate(lm, mseam.ValidateOptions{}); len(diags) > 0 {
		t.Fatalf("payments-api failed validation: %+v", diags)
	}
	v1Diags := val.Validate(lm, mseam.ValidateOptions{Tier: "v1-core"})
	if !hasDiag(v1Diags, "outputs.withdraw") {
		t.Fatalf("expected outputs.withdraw rejected under v1-core, got: %+v", v1Diags)
	}
}

func TestSPEC14_ConcurrencyHintsAndSPEC22_NestedTriggersInputs(t *testing.T) {
	ctx, err := profiles.NewContext("ci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctx.Dispose)

	base := `apiVersion: faktri/v1
bay:
  id: hint-bay
  name: Hint
  workspace: { sandbox: { isolation: os-sandbox, network: none } }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - { id: build, role: build, harness: ci-shell, command: "` + testutil.CmdTrue() + `" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "` + testutil.CmdTrue() + `" }
`
	_, d1 := loadAndValidate(t, ctx, base+"policy:\n  max_concurrent_runs: 2\n", mseam.ValidateOptions{})
	if !hasDiag(d1, "bay.assembly_lines.max_lines") {
		t.Fatalf("expected migration hint for policy.max_concurrent_runs: %+v", d1)
	}
	_, d2 := loadAndValidate(t, ctx, base+"concurrency: 2\n", mseam.ValidateOptions{})
	if !hasDiag(d2, "bay.assembly_lines.max_lines") {
		t.Fatalf("expected migration hint for concurrency: %+v", d2)
	}
	nested := strings.Replace(base, "  workspace:", "  triggers: [{ id: t1, type: cli }]\n  inputs: { type: object }\n  workspace:", 1)
	_, d3 := loadAndValidate(t, ctx, nested+"triggers: [{ id: t2, type: cli }]\ninputs: { type: object }\n", mseam.ValidateOptions{})
	if !hasDiag(d3, "top-level triggers") || !hasDiag(d3, "top-level inputs") {
		t.Fatalf("expected migration hints for conflicting nested bay.triggers/bay.inputs: %+v", d3)
	}
}

func TestSPEC15_NetworkDefaultsNoneAndSPEC16_ImplicitContainerRequiresImage(t *testing.T) {
	ctx, err := profiles.NewContext("ci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctx.Dispose)

	// Schema default for sandbox.network must be "none".
	raw, err := os.ReadFile(filepath.Join("..", "..", "schemas", "faktri.v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sch map[string]any
	if err := json.Unmarshal(raw, &sch); err != nil {
		t.Fatal(err)
	}
	defs := sch["$defs"].(map[string]any)
	sbProps := defs["sandbox"].(map[string]any)["properties"].(map[string]any)
	if def := sbProps["network"].(map[string]any)["default"]; def != "none" {
		t.Fatalf("schema sandbox.network default = %v, want none", def)
	}

	// Loader defaults omitted sandbox.network to "none".
	lm, diags := loadAndValidate(t, ctx, `apiVersion: faktri/v1
bay:
  id: net-bay
  name: Net
  workspace: { sandbox: { isolation: os-sandbox } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`, mseam.ValidateOptions{})
	if len(diags) > 0 {
		t.Fatalf("os-sandbox without image should pass: %+v", diags)
	}
	if lm.Manifest.Bay.Workspace.Sandbox.Network != "none" {
		t.Fatalf("loader defaulted network to %q, want none", lm.Manifest.Bay.Workspace.Sandbox.Network)
	}

	// SPEC-16: omitted workspace, omitted sandbox, omitted isolation (implicit container) must ALL fail without image!
	for _, tc := range []struct {
		name string
		ws   string
	}{
		{"omitted workspace", ""},
		{"omitted sandbox", "  workspace: { strategy: worktree }\n"},
		{"omitted isolation", "  workspace: { sandbox: { network: none } }\n"},
		{"explicit container no image", "  workspace: { sandbox: { isolation: container, network: none } }\n"},
	} {
		_, ds := loadAndValidate(t, ctx, `apiVersion: faktri/v1
bay:
  id: img-bay
  name: Img
`+tc.ws+`harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`, mseam.ValidateOptions{})
		if !hasDiag(ds, "image") {
			t.Errorf("%s: expected image-required diagnostic, got %+v", tc.name, ds)
		}
	}

	// SPEC-16: isolation: none fails by default.
	_, noneDiags := loadAndValidate(t, ctx, `apiVersion: faktri/v1
bay:
  id: unsandboxed
  name: Unsandboxed
  workspace: { sandbox: { isolation: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`, mseam.ValidateOptions{})
	if !hasDiag(noneDiags, "isolation: none") {
		t.Fatalf("expected isolation: none rejected by default, got %+v", noneDiags)
	}
}

func TestSPEC17_CanonicalHarnessTypesAgreeAcrossSchemaHelpAndValidation(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "schemas", "faktri.v1.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sch struct {
		Defs struct {
			Harness struct {
				Properties struct {
					Type struct {
						Enum []string `json:"enum"`
					} `json:"type"`
				} `json:"properties"`
			} `json:"harness"`
		} `json:"$defs"`
	}
	if err := json.Unmarshal(raw, &sch); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(sch.Defs.Harness.Properties.Type.Enum, hseam.SupportedManifestHarnessTypes) {
		t.Fatalf("schema harness enum %v != canonical %v", sch.Defs.Harness.Properties.Type.Enum, hseam.SupportedManifestHarnessTypes)
	}
	ctx, err := profiles.NewContext("ci")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctx.Dispose)
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	var out bytes.Buffer
	root := reg.Root()
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"validate", "--help"})
	_ = root.Execute()
	for _, ht := range hseam.SupportedManifestHarnessTypes {
		if !strings.Contains(out.String(), ht) {
			t.Errorf("validate --help missing harness type %q", ht)
		}
	}
}

func TestSPEC18_EffectiveExecutionModePrecedence(t *testing.T) {
	d := mseam.Dependency{
		ExecutionMode: "queue",
		Events: map[string]mseam.DepEventConfig{
			"deploy": {ExecutionMode: "parallel"},
		},
	}
	// 1. event overrides dependency & bay
	if got := d.EffectiveExecutionMode("deploy", "queue"); got != "parallel" {
		t.Fatalf("event override: got %q want parallel", got)
	}
	// 2. dependency overrides bay when event omitted
	if got := d.EffectiveExecutionMode("release", "parallel"); got != "queue" {
		t.Fatalf("dep override: got %q want queue", got)
	}
	// 3. bay default used when event and dep omitted
	empty := mseam.Dependency{}
	if got := empty.EffectiveExecutionMode("release", "parallel"); got != "parallel" {
		t.Fatalf("bay default: got %q want parallel", got)
	}
	// 4. queue fallback when all omitted
	if got := empty.EffectiveExecutionMode("release", ""); got != "queue" {
		t.Fatalf("fallback: got %q want queue", got)
	}
}
