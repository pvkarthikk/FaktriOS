package graphcore_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	gseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestGraphPluginEndToEnd(t *testing.T) {
	ctx, err := profiles.NewCIContext()
	if err != nil {
		t.Fatal(err)
	}
	defer ctx.Dispose()
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	gs, _ := cordis.MustUse[gseam.Service](ctx, gseam.ServiceKey)

	root := filepath.Clean(filepath.Join("..", "..", ".."))
	paths, err := gs.ExpandGlob(filepath.Join(root, "examples", "core-only", "*", "faktri.yml"))
	if err != nil || len(paths) != 2 {
		t.Fatalf("ExpandGlob: err=%v paths=%v", err, paths)
	}
	var lms []*mseam.LoadedManifest
	for _, p := range paths {
		lm, err := ldr.LoadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		lms = append(lms, lm)
	}
	g, err := gs.Build(lms)
	if err != nil {
		t.Fatal(err)
	}
	order, err := gs.TopoSort(g)
	if err != nil || order[0] != "api-service" || order[1] != "web-client" {
		t.Fatalf("unexpected topo: %v (err=%v)", order, err)
	}
	if !strings.Contains(gs.RenderMermaid(g), "bay_api_service") {
		t.Fatalf("unexpected mermaid output")
	}
	if plan := gs.PlanCascade(g, "api-service", "release"); plan.TotalDependents != 1 || plan.ApprovalsRequired != 1 {
		t.Fatalf("unexpected cascade: %+v", plan)
	}

	// Recursive glob.
	tmp := t.TempDir()
	for _, rel := range []string{"a/faktri.yml", "b/nested/faktri.yml", "ignore.txt"} {
		full := filepath.Join(tmp, filepath.FromSlash(rel))
		_ = os.MkdirAll(filepath.Dir(full), 0o755)
		_ = os.WriteFile(full, []byte("x"), 0o644)
	}
	if got, err := gs.ExpandGlob(filepath.Join(tmp, "**", "faktri.yml")); err != nil || len(got) != 2 {
		t.Fatalf("recursive glob: err=%v got=%v", err, got)
	}

	// Cycle detection.
	a, _ := ldr.LoadBytes("a/faktri.yml", []byte("apiVersion: faktri/v1\nbay: { id: cyc-a, name: A }\ndeps: [{ bay: cyc-b, alias: b, on: [release] }]\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n"))
	b, _ := ldr.LoadBytes("b/faktri.yml", []byte("apiVersion: faktri/v1\nbay: { id: cyc-b, name: B }\ndeps: [{ bay: cyc-a, alias: a, on: [release] }]\nflow: [{ id: v, role: verify, harness: shell, command: 'true' }]\n"))
	cg, _ := gs.Build([]*mseam.LoadedManifest{a, b})
	if _, err := gs.TopoSort(cg); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cycle error, got %v", err)
	}
}
