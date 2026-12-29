// Package graph defines the graph.service capability seam for cross-bay DAGs.
package graph

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

// ServiceKey names the cross-bay dependency graph service inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "graph.service"

// Node represents a bay in the dependency graph.
type Node struct {
	ID       string
	Name     string
	Path     string
	Manifest *manifest.LoadedManifest
}

// Edge represents a directed provider -> dependent relationship.
type Edge struct {
	From     string   `json:"from"`
	To       string   `json:"to"`
	Alias    string   `json:"alias"`
	Events   []string `json:"events"`
	Mode     string   `json:"mode"`
	When     string   `json:"when,omitempty"`
	Remote   bool     `json:"remote,omitempty"`
	Required bool     `json:"required,omitempty"`
}

// Graph holds bay nodes and deterministically sorted edges.
type Graph struct {
	Nodes     map[string]*Node
	NodeOrder []string
	Edges     []Edge
}

// DependentsOf returns all direct edges emitted by providerID (optionally filtered by event).
func (g *Graph) DependentsOf(providerID, event string) []Edge {
	var out []Edge
	for _, e := range g.Edges {
		if e.From != providerID {
			continue
		}
		if event != "" {
			found := false
			for _, ev := range e.Events {
				if ev == event {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// CascadeStep describes one downstream bay triggered by a provider event.
type CascadeStep struct {
	BayID            string `json:"bay_id"`
	Alias            string `json:"alias"`
	Depth            int    `json:"depth"`
	Event            string `json:"event"`
	Mode             string `json:"mode"`
	When             string `json:"when,omitempty"`
	RequiresApproval bool   `json:"requires_approval"`
	From             string `json:"from"`
}

// CascadePlan captures a read-only downstream cascade preview (F8).
type CascadePlan struct {
	Provider          string        `json:"provider"`
	Event             string        `json:"event"`
	Steps             []CascadeStep `json:"steps"`
	TotalDependents   int           `json:"total_dependents"`
	ApprovalsRequired int           `json:"approvals_required"`
}

// Service defines operations provided by plugins/graph/core.
type Service interface {
	ExpandGlob(pattern string) ([]string, error)
	Build(manifests []*manifest.LoadedManifest) (*Graph, error)
	TopoSort(g *Graph) ([]string, error)
	RenderASCII(g *Graph) string
	RenderDOT(g *Graph) string
	RenderMermaid(g *Graph) string
	RenderJSON(g *Graph) (string, error)
	PlanCascade(g *Graph, providerID, event string) CascadePlan
}
