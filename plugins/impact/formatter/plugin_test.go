package formatter_test

import (
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	iseam "github.com/pvkarthikk/FaktriOS/internal/seams/impact"
	"github.com/pvkarthikk/FaktriOS/plugins/impact/formatter"
)

func TestFormatterPluginCountsOnlyAndDeterminism(t *testing.T) {
	ctx := cordis.New()
	defer ctx.Dispose()
	if _, err := ctx.Plugin(formatter.Plugin, nil); err != nil {
		t.Fatal(err)
	}
	svc, err := cordis.MustUse[iseam.Service](ctx, iseam.ServiceKey)
	if err != nil {
		t.Fatal(err)
	}
	rep := iseam.Report{
		Provider:     "api-service",
		Event:        "release",
		ContractDiff: cseam.DiffReport{Compatible: false, Breaking: []cseam.Change{{Kind: "path_removed", Severity: "breaking", Location: "/v1/orders/{id}", Message: "removed"}}},
		Dependents: []iseam.DependentStatus{
			{BayID: "secret-internal-web", Alias: "privweb", Event: "release", Mode: "approve", Status: "breaking", RequiresApproval: true, Issues: []string{"secret-internal-web broke"}},
		},
	}

	out1, err := svc.Format(rep, "github-pr-comment")
	if err != nil {
		t.Fatal(err)
	}
	out2, err := svc.Format(rep, "github-pr-comment")
	if err != nil || out1 != out2 {
		t.Fatalf("expected deterministic output")
	}

	rep.CountsOnly = true
	for _, fm := range svc.Formats() {
		out, err := svc.Format(rep, fm)
		if err != nil {
			t.Fatalf("format %s: %v", fm, err)
		}
		if strings.Contains(out, "secret-internal-web") || strings.Contains(out, "privweb") {
			t.Fatalf("format %s leaked dependent name:\n%s", fm, out)
		}
	}
}
