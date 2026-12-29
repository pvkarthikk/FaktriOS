package graph

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/manifest"
)

func TestBuildTopoRenderAndCascade(t *testing.T) {
	root := filepath.Clean(filepath.Join("..", ".."))
	paths, err := ExpandGlob(filepath.Join(root, "examples", "core-only", "*", "faktri.yml"))
	if err != nil {
		t.Fatalf("ExpandGlob failed: %v", err)
	}
	if len(paths) != 2 {
		t.Fatalf("expected 2 core-only manifests, got %v", paths)
	}

	var lms []*manifest.LoadedManifest
	for _, p := range paths {
		lm, err := manifest.LoadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		lms = append(lms, lm)
	}

	g, err := Build(lms)
	if err != nil {
		t.Fatalf("Build failed: %v", err)
	}
	order, err := TopoSort(g)
	if err != nil {
		t.Fatalf("TopoSort failed: %v", err)
	}
	if len(order) != 2 || order[0] != "api-service" || order[1] != "web-client" {
		t.Fatalf("unexpected topo order: %v", order)
	}

	if out := RenderMermaid(g); !strings.Contains(out, "bay_api_service") || !strings.Contains(out, "bay_web_client") {
		t.Fatalf("unexpected mermaid output:\n%s", out)
	}
	if out := RenderDOT(g); !strings.Contains(out, `"api-service" -> "web-client"`) {
		t.Fatalf("unexpected DOT output:\n%s", out)
	}
	if out := RenderASCII(g); !strings.Contains(out, "api-service -> web-client") {
		t.Fatalf("unexpected ASCII output:\n%s", out)
	}
	if out, err := RenderJSON(g); err != nil || !strings.Contains(out, `"from": "api-service"`) {
		t.Fatalf("unexpected JSON output: err=%v out=%s", err, out)
	}

	plan := PlanCascade(g, "api-service", "release")
	if plan.TotalDependents != 1 || plan.ApprovalsRequired != 1 || plan.Steps[0].BayID != "web-client" {
		t.Fatalf("unexpected cascade plan: %+v", plan)
	}
}

func TestCycleDetection(t *testing.T) {
	a, err := manifest.LoadBytes("a/faktri.yml", []byte(`apiVersion: faktri/v1
bay: { id: bay-alpha, name: Alpha }
deps: [{ bay: bay-beta, alias: beta, on: [release] }]
flow: [{ id: v, role: verify, harness: s, command: "true" }]
`))
	if err != nil {
		t.Fatal(err)
	}
	b, err := manifest.LoadBytes("b/faktri.yml", []byte(`apiVersion: faktri/v1
bay: { id: bay-beta, name: Beta }
deps: [{ bay: bay-alpha, alias: alpha, on: [release] }]
flow: [{ id: v, role: verify, harness: s, command: "true" }]
`))
	if err != nil {
		t.Fatal(err)
	}
	g, err := Build([]*manifest.LoadedManifest{a, b})
	if err != nil {
		t.Fatal(err)
	}
	_, err = TopoSort(g)
	if err == nil || !strings.Contains(err.Error(), "cycle") || !strings.Contains(err.Error(), "bay-alpha") {
		t.Fatalf("expected cycle error naming bay-alpha, got %v", err)
	}
}

func TestRecursiveGlob(t *testing.T) {
	tmp := t.TempDir()
	for _, rel := range []string{"a/faktri.yml", "b/nested/faktri.yml", "ignore.txt"} {
		full := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	matches, err := ExpandGlob(filepath.Join(tmp, "**", "faktri.yml"))
	if err != nil {
		t.Fatalf("ExpandGlob failed: %v", err)
	}
	if len(matches) != 2 {
		t.Fatalf("expected 2 matches, got %v", matches)
	}
}
