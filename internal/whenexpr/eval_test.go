package whenexpr_test

import (
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/whenexpr"
)

func TestEvalAndResolveJSONPath(t *testing.T) {
	payload := map[string]any{
		"breaking_changes": true,
		"env":              "prod",
		"severity":         int64(3),
		"nested": map[string]any{
			"flag": true,
			"tier": "critical",
		},
		"items": []any{
			map[string]any{"name": "sdk-core"},
		},
	}
	vars := map[string]any{
		"event":         "release",
		"run.event":     "release",
		"trigger.event": "release",
		"trigger.type":  "handoff",
		"source.bay_id": "api-svc",
		"payload":       payload,
		"$": map[string]any{
			"event":   "release",
			"payload": payload,
		},
	}

	if v, ok := whenexpr.ResolveJSONPath("$.payload.items[0].name", vars["$"]); !ok || v != "sdk-core" {
		t.Fatalf("expected sdk-core, got %v (%v)", v, ok)
	}
	if _, ok := whenexpr.ResolveJSONPath("$.payload.nested.missing", vars["$"]); ok {
		t.Fatal("expected missing path to return ok=false")
	}

	cases := []struct {
		expr string
		want bool
	}{
		{"", true},
		{"true", true},
		{"false", false},
		{"run.event == 'release'", true},
		{"trigger.event == 'withdraw'", false},
		{"$.payload.nested.flag == true && $.payload.env in ['prod', 'staging']", true},
		{"$.payload.nested.tier == 'low' || $.payload.severity >= 3", true},
		{"!$.payload.breaking_changes", false},
		{"$.payload.items[0].name startsWith 'sdk-'", true},
		{"$.payload.env != 'dev' && ($.payload.nested.flag && $.payload.severity < 5)", true},
	}
	for _, tc := range cases {
		got, err := whenexpr.Eval(tc.expr, vars)
		if err != nil {
			t.Fatalf("Eval(%q) unexpected err: %v", tc.expr, err)
		}
		if got != tc.want {
			t.Fatalf("Eval(%q) = %v, want %v", tc.expr, got, tc.want)
		}
	}

	// Syntax error must fail closed (false, err).
	if got, err := whenexpr.Eval("payload.env = 'prod'", vars); err == nil || got {
		t.Fatalf("expected fail-closed syntax error, got (%v, %v)", got, err)
	}
}
