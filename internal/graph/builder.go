package graph

import (
	"fmt"
	"sort"

	"github.com/pvkarthikk/FaktriOS/internal/manifest"
)

// Node represents a registered or discovered bay in the dependency graph.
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

// Graph holds all bay nodes and directed provider -> dependent edges.
type Graph struct {
	Nodes     map[string]*Node
	NodeOrder []string // sorted node IDs
	Edges     []Edge   // deterministically sorted edges
}

// Build constructs a Graph from a set of loaded manifests.
func Build(manifests []*manifest.LoadedManifest) (*Graph, error) {
	g := &Graph{
		Nodes: make(map[string]*Node, len(manifests)),
	}

	for _, lm := range manifests {
		id := lm.Manifest.Bay.ID
		if id == "" {
			return nil, fmt.Errorf("manifest %q is missing bay.id", lm.Path)
		}
		if prev, exists := g.Nodes[id]; exists {
			return nil, fmt.Errorf("duplicate bay id %q in %q and %q", id, prev.Path, lm.Path)
		}
		g.Nodes[id] = &Node{
			ID:       id,
			Name:     lm.Manifest.Bay.Name,
			Path:     lm.Path,
			Manifest: lm,
		}
		g.NodeOrder = append(g.NodeOrder, id)
	}
	sort.Strings(g.NodeOrder)

	for _, id := range g.NodeOrder {
		lm := g.Nodes[id].Manifest
		for _, dep := range lm.Manifest.Deps {
			if dep.External != nil || dep.Bay == "" {
				continue
			}
			events := append([]string(nil), dep.On...)
			if len(events) == 0 {
				events = []string{"release"}
			}
			sort.Strings(events)

			mode := dep.EffectiveMode(events[0])
			required := dep.Required != nil && *dep.Required
			g.Edges = append(g.Edges, Edge{
				From:     dep.Bay,
				To:       id,
				Alias:    dep.Alias,
				Events:   events,
				Mode:     mode,
				When:     dep.EffectiveWhen(events[0]),
				Remote:   dep.IsRemote(),
				Required: required,
			})
		}
	}

	sort.Slice(g.Edges, func(i, j int) bool {
		a, b := g.Edges[i], g.Edges[j]
		if a.From != b.From {
			return a.From < b.From
		}
		if a.To != b.To {
			return a.To < b.To
		}
		return a.Alias < b.Alias
	})

	return g, nil
}

// DependentsOf returns all direct edges emitted by providerID (optionally
// filtered to a specific event).
func (g *Graph) DependentsOf(providerID, event string) []Edge {
	var out []Edge
	for _, e := range g.Edges {
		if e.From != providerID {
			continue
		}
		if event != "" && !contains(e.Events, event) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func contains(list []string, target string) bool {
	for _, item := range list {
		if item == target {
			return true
		}
	}
	return false
}
