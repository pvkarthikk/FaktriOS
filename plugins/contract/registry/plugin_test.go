package registry_test

import (
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	contractreg "github.com/pvkarthikk/FaktriOS/plugins/contract/registry"
)

func TestP0_10_StrictClosedSchemaWidenedEnumOptionalAndNestedMap(t *testing.T) {
	ctx := cordis.New()
	t.Cleanup(ctx.Dispose)
	if _, err := ctx.Plugin(contractreg.Plugin, nil); err != nil {
		t.Fatal(err)
	}
	creg, _ := cordis.MustUse[cseam.Registry](ctx, cseam.ServiceKey)

	prov := &mseam.Manifest{
		Bay: mseam.Bay{ID: "prov"},
		Outputs: map[string]mseam.Output{
			"release": {
				Schema: map[string]any{
					"type":     "object",
					"required": []any{"status", "nested"},
					"properties": map[string]any{
						"status": map[string]any{"type": "string", "enum": []any{"ok", "degraded", "boom"}},
						"extra":  map[string]any{"type": "string"},
						"opt":    map[string]any{"type": "string"},
						"nested": map[string]any{
							"type": "object",
							"properties": map[string]any{
								"version": map[string]any{"type": "string"},
							},
						},
					},
				},
			},
		},
	}

	dep := mseam.Dependency{
		Bay:   "prov",
		Alias: "p",
		On:    []string{"release"},
		InputSchema: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []any{"status", "opt"},
			"properties": map[string]any{
				"status": map[string]any{"type": "string", "enum": []any{"ok", "degraded"}},
				"opt":    map[string]any{"type": "string"},
				"nested": map[string]any{"type": "object"},
			},
		},
		Map: map[string]string{
			"ok_nested":  "$.payload.nested.version",
			"bad_nested": "$.payload.nested.missing",
		},
	}

	issues := creg.CheckConsumer(prov, dep, "cons", "release")
	kinds := map[string]bool{}
	for _, ch := range issues {
		kinds[ch.Kind] = true
	}
	for _, want := range []string{
		"consumer_closed_schema_extra_property",
		"consumer_enum_widened",
		"consumer_required_field_optional",
		"consumer_map_missing_field",
	} {
		if !kinds[want] {
			t.Fatalf("P0.10 expected issue kind %q, got issues: %+v", want, issues)
		}
	}
}
