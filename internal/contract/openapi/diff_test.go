package openapi

import (
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/manifest"
)

func TestFixtureDiffAdditiveAndBreaking(t *testing.T) {
	dir := filepath.Clean(filepath.Join("..", "..", "..", "tests", "testdata", "openapi"))
	base, err := LoadFile(filepath.Join(dir, "base.yaml"))
	if err != nil {
		t.Fatalf("load base.yaml: %v", err)
	}
	additive, err := LoadFile(filepath.Join(dir, "additive.yaml"))
	if err != nil {
		t.Fatalf("load additive.yaml: %v", err)
	}
	breaking, err := LoadFile(filepath.Join(dir, "breaking.yaml"))
	if err != nil {
		t.Fatalf("load breaking.yaml: %v", err)
	}

	addRep := Diff(base, additive)
	if !addRep.Compatible || len(addRep.Breaking) != 0 {
		t.Fatalf("expected additive.yaml to be compatible, got: %+v", addRep)
	}
	if len(addRep.Additive) == 0 {
		t.Fatalf("expected additive changes to be reported, got: %+v", addRep)
	}

	brkRep := Diff(base, breaking)
	if brkRep.Compatible {
		t.Fatalf("expected breaking.yaml to be incompatible, got: %+v", brkRep)
	}
	wantKinds := map[string]bool{
		"path_removed":           false,
		"enum_value_removed":     false,
		"type_changed":           false,
		"request_required_added": false,
	}
	for _, c := range brkRep.Breaking {
		if _, ok := wantKinds[c.Kind]; ok {
			wantKinds[c.Kind] = true
		}
	}
	for kind, found := range wantKinds {
		if !found {
			t.Errorf("expected breaking change kind %q in report: %+v", kind, brkRep.Breaking)
		}
	}
}

func TestExampleOpenAPISpecsParseOffline(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", "..", ".."))
	for _, rel := range []string{
		"examples/core-only/api-service/api/openapi.yaml",
		"examples/payments-api/api/openapi.yaml",
	} {
		if _, err := LoadFile(filepath.Join(root, rel)); err != nil {
			t.Errorf("failed to parse %s offline: %v", rel, err)
		}
	}
}

func TestExternalRefBlocked(t *testing.T) {
	doc := `openapi: 3.0.3
info: { title: Bad, version: "1.0.0" }
paths:
  /x:
    get:
      responses:
        "200":
          description: ok
          content:
            application/json:
              schema:
                $ref: "https://evil.example/order.json"
`
	if _, err := LoadBytes("bad.yaml", []byte(doc)); err == nil {
		t.Fatalf("expected external $ref to be blocked offline (S15)")
	}
}

func TestConsumerCompatibility(t *testing.T) {
	provider := &manifest.Manifest{
		Bay: manifest.Bay{ID: "api-service"},
		Outputs: map[string]manifest.Output{
			"release": {
				Schema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"api_version": map[string]any{"type": "string"},
					},
				},
			},
		},
	}
	dep := manifest.Dependency{
		Bay:   "api-service",
		Alias: "api",
		On:    []string{"release"},
		InputSchema: map[string]any{
			"type":     "object",
			"required": []any{"api_version", "sdk_package"},
		},
		Map: map[string]string{
			"pkg": "$.payload.sdk_package",
		},
	}
	issues := CheckConsumerCompatibility(provider, dep, "web-client", "release")
	if len(issues) != 2 {
		t.Fatalf("expected 2 consumer compatibility issues, got %+v", issues)
	}
}
