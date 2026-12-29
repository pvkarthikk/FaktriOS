package openapi_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/pvkarthikk/FaktriOS/plugins/contract/openapi"
	contractreg "github.com/pvkarthikk/FaktriOS/plugins/contract/registry"
)

func TestOpenAPIPluginMountDiffAndDispose(t *testing.T) {
	ctx := cordis.New()
	defer ctx.Dispose()
	if _, err := ctx.Plugin(contractreg.Plugin, nil); err != nil {
		t.Fatal(err)
	}
	adpScope, err := ctx.Plugin(openapi.Plugin, nil)
	if err != nil {
		t.Fatal(err)
	}
	creg, err := cordis.MustUse[cseam.Registry](ctx, cseam.ServiceKey)
	if err != nil {
		t.Fatal(err)
	}
	adp, ok := creg.Get("openapi")
	if !ok {
		t.Fatal("expected openapi adapter registered")
	}

	root := filepath.Clean(filepath.Join("..", "..", ".."))
	base := filepath.Join(root, "tests", "testdata", "openapi", "base.yaml")
	additive := filepath.Join(root, "tests", "testdata", "openapi", "additive.yaml")
	breaking := filepath.Join(root, "tests", "testdata", "openapi", "breaking.yaml")

	addRep, err := adp.DiffFiles(base, additive)
	if err != nil || !addRep.Compatible || len(addRep.Additive) == 0 {
		t.Fatalf("expected additive compatible: err=%v rep=%+v", err, addRep)
	}
	brkRep, err := adp.DiffFiles(base, breaking)
	if err != nil || brkRep.Compatible {
		t.Fatalf("expected breaking incompatible: err=%v rep=%+v", err, brkRep)
	}

	for _, rel := range []string{
		"examples/core-only/api-service/api/openapi.yaml",
		"examples/payments-api/api/openapi.yaml",
	} {
		if err := adp.ValidateFile(filepath.Join(root, rel)); err != nil {
			t.Errorf("failed offline parse %s: %v", rel, err)
		}
	}

	// S15: external $ref blocked.
	bad := filepath.Join(t.TempDir(), "bad.yaml")
	_ = os.WriteFile(bad, []byte("openapi: 3.0.3\ninfo: { title: B, version: '1' }\npaths: { /x: { get: { responses: { '200': { description: ok, content: { application/json: { schema: { '$ref': 'https://evil.example/x.json' } } } } } } } }\n"), 0o644)
	if err := adp.ValidateFile(bad); err == nil {
		t.Fatal("expected external $ref blocked")
	}

	// Consumer schema/map check.
	prov := &mseam.Manifest{
		Bay: mseam.Bay{ID: "api-service"},
		Outputs: map[string]mseam.Output{
			"release": {Schema: map[string]any{"type": "object", "properties": map[string]any{"api_version": map[string]any{"type": "string"}}}},
		},
	}
	dep := mseam.Dependency{
		Bay: "api-service", Alias: "api", On: []string{"release"},
		InputSchema: map[string]any{"type": "object", "required": []any{"api_version", "sdk_package"}},
		Map:         map[string]string{"pkg": "$.payload.sdk_package"},
	}
	if issues := creg.CheckConsumer(prov, dep, "web-client", "release"); len(issues) != 2 {
		t.Fatalf("expected 2 consumer issues, got %+v", issues)
	}

	// Reversible effect: disposing plugin unregisters "openapi".
	adpScope.Dispose()
	if _, still := creg.Get("openapi"); still {
		t.Fatal("expected openapi adapter unregistered on scope dispose")
	}
}
