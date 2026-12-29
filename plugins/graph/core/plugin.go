// Package graphcore implements the graph.service Cordis plugin (recursive glob,
// DAG builder, Kahn cycle detector, ASCII/DOT/Mermaid/JSON renderers, cascade planner).
package graphcore

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	gseam "github.com/pvkarthikk/FaktriOS/internal/seams/graph"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

// Plugin provides graph.service.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "graph/core" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(gseam.ServiceKey, service{})
	return err
}

type service struct{}

func (service) ExpandGlob(pattern string) ([]string, error) {
	if pattern == "" {
		return nil, fmt.Errorf("manifest glob pattern is empty")
	}
	norm := filepath.ToSlash(pattern)
	if !strings.Contains(norm, "**") {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid glob %q: %w", pattern, err)
		}
		sort.Strings(matches)
		return matches, nil
	}
	parts := strings.Split(norm, "/")
	rootParts := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.ContainsAny(p, "*?[]") {
			break
		}
		rootParts = append(rootParts, p)
	}
	root := "."
	if len(rootParts) > 0 {
		root = strings.Join(rootParts, "/")
		if root == "" {
			root = "/"
		}
	}
	re, err := globToRegexp(norm)
	if err != nil {
		return nil, fmt.Errorf("compile glob %q: %w", pattern, err)
	}
	seen := map[string]bool{}
	var matches []string
	err = filepath.WalkDir(filepath.FromSlash(root), func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		if re.MatchString(filepath.ToSlash(path)) && !seen[path] {
			seen[path] = true
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

func globToRegexp(pattern string) (*regexp.Regexp, error) {
	pattern = strings.TrimPrefix(pattern, "./")
	var b strings.Builder
	b.WriteString(`^(?:\./)?`)
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
					b.WriteString(`(?:.*/)?`)
				} else {
					b.WriteString(`.*`)
				}
			} else {
				b.WriteString(`[^/]*`)
			}
		case '?':
			b.WriteString(`[^/]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteByte('$')
	return regexp.Compile(b.String())
}

func (service) Build(manifests []*mseam.LoadedManifest) (*gseam.Graph, error) {
	g := &gseam.Graph{Nodes: make(map[string]*gseam.Node, len(manifests))}
	for _, lm := range manifests {
		id := lm.Manifest.Bay.ID
		if id == "" {
			return nil, fmt.Errorf("manifest %q is missing bay.id", lm.Path)
		}
		if prev, exists := g.Nodes[id]; exists {
			return nil, fmt.Errorf("duplicate bay id %q in %q and %q", id, prev.Path, lm.Path)
		}
		g.Nodes[id] = &gseam.Node{ID: id, Name: lm.Manifest.Bay.Name, Path: lm.Path, Manifest: lm}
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
			g.Edges = append(g.Edges, gseam.Edge{
				From:     dep.Bay,
				To:       id,
				Alias:    dep.Alias,
				Events:   events,
				Mode:     dep.EffectiveMode(events[0]),
				When:     dep.EffectiveWhen(events[0]),
				Remote:   dep.IsRemote(),
				Required: dep.Required != nil && *dep.Required,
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

func (service) TopoSort(g *gseam.Graph) ([]string, error) {
	inDegree := make(map[string]int, len(g.Nodes))
	adj := make(map[string][]string, len(g.Nodes))
	for _, id := range g.NodeOrder {
		inDegree[id] = 0
	}
	for _, e := range g.Edges {
		if _, ok := g.Nodes[e.From]; !ok {
			continue
		}
		if _, ok := g.Nodes[e.To]; !ok {
			continue
		}
		adj[e.From] = append(adj[e.From], e.To)
		inDegree[e.To]++
	}
	for k := range adj {
		sort.Strings(adj[k])
	}
	var queue []string
	for _, id := range g.NodeOrder {
		if inDegree[id] == 0 {
			queue = append(queue, id)
		}
	}
	var order []string
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		order = append(order, curr)
		for _, next := range adj[curr] {
			inDegree[next]--
			if inDegree[next] == 0 {
				queue = append(queue, next)
			}
		}
		sort.Strings(queue)
	}
	if len(order) != len(g.Nodes) {
		if cycle := findCyclePath(g.NodeOrder, adj); len(cycle) > 0 {
			return nil, fmt.Errorf("dependency cycle detected: %s", strings.Join(cycle, " -> "))
		}
		return nil, fmt.Errorf("dependency cycle detected across bays")
	}
	return order, nil
}

func findCyclePath(nodes []string, adj map[string][]string) []string {
	state := map[string]int{}
	var stack []string
	var dfs func(u string) []string
	dfs = func(u string) []string {
		state[u] = 1
		stack = append(stack, u)
		for _, v := range adj[u] {
			if state[v] == 1 {
				for i, s := range stack {
					if s == v {
						return append(append([]string(nil), stack[i:]...), v)
					}
				}
			}
			if state[v] == 0 {
				if c := dfs(v); len(c) > 0 {
					return c
				}
			}
		}
		stack = stack[:len(stack)-1]
		state[u] = 2
		return nil
	}
	for _, id := range nodes {
		if state[id] == 0 {
			if c := dfs(id); len(c) > 0 {
				return c
			}
		}
	}
	return nil
}

func (service) RenderASCII(g *gseam.Graph) string {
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

func (service) RenderDOT(g *gseam.Graph) string {
	var b strings.Builder
	b.WriteString("digraph faktri {\n  rankdir=LR;\n")
	for _, id := range g.NodeOrder {
		fmt.Fprintf(&b, "  %q;\n", id)
	}
	for _, e := range g.Edges {
		fmt.Fprintf(&b, "  %q -> %q [label=%q];\n", e.From, e.To, fmt.Sprintf("%s (%s)", strings.Join(e.Events, ","), e.Mode))
	}
	b.WriteString("}\n")
	return b.String()
}

func (service) RenderMermaid(g *gseam.Graph) string {
	var b strings.Builder
	b.WriteString("flowchart LR\n")
	seen := map[string]bool{}
	for _, id := range g.NodeOrder {
		seen[id] = true
		fmt.Fprintf(&b, "  %s[%q]\n", mermaidID(id), id)
	}
	var extra []string
	for _, e := range g.Edges {
		if !seen[e.From] {
			seen[e.From] = true
			extra = append(extra, e.From)
		}
	}
	sort.Strings(extra)
	for _, id := range extra {
		fmt.Fprintf(&b, "  %s[%q]\n", mermaidID(id), id)
	}
	for _, e := range g.Edges {
		fmt.Fprintf(&b, "  %s -->|%s / %s| %s\n", mermaidID(e.From), strings.Join(e.Events, ","), e.Mode, mermaidID(e.To))
	}
	return b.String()
}

func mermaidID(raw string) string {
	return "bay_" + strings.NewReplacer("-", "_", "/", "_", ".", "_").Replace(raw)
}

func (service) RenderJSON(g *gseam.Graph) (string, error) {
	type nodeDTO struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	payload := struct {
		Nodes []nodeDTO    `json:"nodes"`
		Edges []gseam.Edge `json:"edges"`
	}{
		Nodes: make([]nodeDTO, 0, len(g.NodeOrder)),
		Edges: g.Edges,
	}
	if payload.Edges == nil {
		payload.Edges = []gseam.Edge{}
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

func (service) PlanCascade(g *gseam.Graph, providerID, event string) gseam.CascadePlan {
	if event == "" {
		event = "release"
	}
	type qItem struct {
		bayID string
		depth int
	}
	visited := map[string]bool{providerID: true}
	queue := []qItem{{bayID: providerID, depth: 0}}
	var steps []gseam.CascadeStep
	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		for _, e := range g.DependentsOf(curr.bayID, event) {
			mode := e.Mode
			if n, ok := g.Nodes[e.To]; ok {
				for _, dep := range n.Manifest.Manifest.Deps {
					if dep.Bay == curr.bayID && dep.Alias == e.Alias {
						mode = dep.EffectiveMode(event)
						break
					}
				}
			}
			steps = append(steps, gseam.CascadeStep{
				BayID:            e.To,
				Alias:            e.Alias,
				Depth:            curr.depth + 1,
				Event:            event,
				Mode:             mode,
				When:             e.When,
				RequiresApproval: mode == "approve",
				From:             curr.bayID,
			})
			if !visited[e.To] {
				visited[e.To] = true
				queue = append(queue, qItem{bayID: e.To, depth: curr.depth + 1})
			}
		}
	}
	sort.Slice(steps, func(i, j int) bool {
		if steps[i].Depth != steps[j].Depth {
			return steps[i].Depth < steps[j].Depth
		}
		if steps[i].BayID != steps[j].BayID {
			return steps[i].BayID < steps[j].BayID
		}
		return steps[i].From < steps[j].From
	})
	approvals := 0
	for _, s := range steps {
		if s.RequiresApproval {
			approvals++
		}
	}
	return gseam.CascadePlan{
		Provider:          providerID,
		Event:             event,
		Steps:             steps,
		TotalDependents:   len(steps),
		ApprovalsRequired: approvals,
	}
}
