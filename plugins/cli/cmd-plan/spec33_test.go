package cmdplan_test

import (
	"bytes"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func runPlan(t *testing.T, args ...string) (string, error) {
	t.Helper()
	ctx, err := profiles.NewContext("ci")
	if err != nil {
		t.Fatal(err)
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

// SPEC-33: `plan --ci` requires a provider bay id; documented example works with api-service + dependent.
func TestSPEC33_PlanCIRequiresProviderID(t *testing.T) {
	glob := filepath.ToSlash(filepath.Join("..", "..", "..", "examples", "core-only", "*", "faktri.yml"))
	if _, err := runPlan(t, "plan", "--ci", "--manifests", glob); err == nil {
		t.Fatal("expected error when provider id is omitted")
	}
	out, err := runPlan(t, "plan", "api-service", "--ci", "--manifests", glob)
	if err != nil {
		t.Fatalf("plan api-service --ci: %v\n%s", err, out)
	}
	if !strings.Contains(out, "web-client") {
		t.Fatalf("expected dependent web-client in output:\n%s", out)
	}
}
