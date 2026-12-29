package graph

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// RenderASCII produces a deterministic plain-text view of the bay graph.
func RenderASCII(g *Graph) string {
	var b strings.Builder
	b.WriteString("Bays:\n")
	for _, id := range g.NodeOrder {
		b.WriteString("  - ")
		b.WriteString(id)
		if g.Nodes[id].Name != "" && g.Nodes[id].Name != id {
			fmt.Fprintf(&b, " (%s)", g.Nodes[id].Name)
		}
		b.WriteByte('\n')
	}
	b.WriteString("Edges:\n")
	if len(g.Edges) == 0 {
		b.WriteString("  (none)\n")
		return b.String()
	}
	for _, e := range g.Edges {
		fmt.Fprintf(&b, "  %s -> %s [on=%s mode=%s]\n", e.From, e.To, strings.Join(e.Events, ","), e.Mode)
	}
	return b.String()
}

// RenderDOT produces a deterministic Graphviz DOT representation.
func RenderDOT(g *Graph) string {
	var b strings.Builder
	b.WriteString("digraph faktri {\n  rankdir=LR;\n")
	for _, id := range g.NodeOrder {
		fmt.Fprintf(&b, "  %q;\n", id)
	}
	for _, e := range g.Edges {
		label := fmt.Sprintf("%s (%s)", strings.Join(e.Events, ","), e.Mode)
		fmt.Fprintf(&b, "  %q -> %q [label=%q];\n", e.From, e.To, label)
	}
	b.WriteString("}\n")
	return b.String()
}

// RenderMermaid produces a deterministic Mermaid flowchart.
func RenderMermaid(g *Graph) string {
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	seenNodes := map[string]bool{}
	for _, id := range g.NodeOrder {
		seenNodes[id] = true
		fmt.Fprintf(&b, "  %s[%q]\n", mermaidID(id), id)
	}
	extra := []string{}
	for _, e := range g.Edges {
		if !seenNodes[e.From] {
			seenNodes[e.From] = true
			extra = append(extra, e.From)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		fmt.Fprintf(&b, "  %s[%q]\n", mermaidID(id), id)
	}
	for _, e := range g.Edges {
		label := fmt.Sprintf("%s / %s", strings.Join(e.Events, ","), e.Mode)
		fmt.Fprintf(&b, "  %s -->|%s| %s\n", mermaidID(e.From), label, mermaidID(e.To))
	}
	return b.String()
}

func mermaidID(raw string) string {
	r := strings.NewReplacer("-", "_", "/", "_", ".", "_")
	return "bay_" + r.Replace(raw)
}

// RenderJSON produces deterministic indented JSON for the graph.
func RenderJSON(g *Graph) (string, error) {
	type nodeDTO struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	payload := struct {
		Nodes []nodeDTO `json:"nodes"`
		Edges []Edge    `json:"edges"`
	}{
		Nodes: make([]nodeDTO, 0, len(g.NodeOrder)),
		Edges: g.Edges,
	}
	if payload.Edges == nil {
		payload.Edges = []Edge{}
	}
	for _, id := range g.NodeOrder {
		n := g.Nodes[id]
		payload.Nodes = append(payload.Nodes, nodeDTO{ID: n.ID, Name: n.Name})
	}
	data, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", err
	}
	return string(data) + "\n", nil
}
