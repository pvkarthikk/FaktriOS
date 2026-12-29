package impact

import (
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/contract/openapi"
)

func TestFormatDeterministicAndCountsOnly(t *testing.T) {
	rep := Report{
		Provider: "api-service",
		Event:    "release",
		ContractDiff: openapi.DiffReport{
			Compatible: false,
			Breaking: []openapi.Change{
				{Kind: "path_removed", Severity: "breaking", Location: "/v1/orders/{id}", Message: "path /v1/orders/{id} was removed"},
			},
		},
		Dependents: []DependentStatus{
			{BayID: "secret-internal-web", Alias: "privweb", Event: "release", Mode: "approve", Status: "breaking", RequiresApproval: true, Issues: []string{"secret-internal-web broke"}},
		},
	}

	// Deterministic full report.
	out1, err := Format(rep, "github-pr-comment")
	if err != nil {
		t.Fatal(err)
	}
	out2, err := Format(rep, "github-pr-comment")
	if err != nil {
		t.Fatal(err)
	}
	if out1 != out2 {
		t.Fatalf("expected deterministic output")
	}
	if !strings.Contains(out1, "<!-- faktri-impact -->") || !strings.Contains(out1, "secret-internal-web") {
		t.Fatalf("unexpected full markdown output:\n%s", out1)
	}

	// Counts-only mode MUST hide dependent bay names, aliases, and issues across ALL formats (T5).
	rep.CountsOnly = true
	for _, fm := range []string{"text", "github-pr-comment", "gitlab-mr", "json", "sarif"} {
		out, err := Format(rep, fm)
		if err != nil {
			t.Fatalf("format %s failed: %v", fm, err)
		}
		if strings.Contains(out, "secret-internal-web") || strings.Contains(out, "privweb") {
			t.Fatalf("format %s leaked dependent identity in counts-only mode:\n%s", fm, out)
		}
	}
}
