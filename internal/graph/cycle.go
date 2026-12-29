package graph

import (
	"fmt"
	"sort"
	"strings"
)

// TopoSort runs Kahn's algorithm across local bay nodes in the graph.
// If a dependency cycle exists, it returns an error containing the exact cycle path.
func TopoSort(g *Graph) ([]string, error) {
	inDegree := make(map[string]int, len(g.Nodes))
	adj := make(map[string][]string, len(g.Nodes))
	for _, id := range g.NodeOrder {
		inDegree[id] = 0
	}
	for _, e := range g.Edges {
		if _, okFrom := g.Nodes[e.From]; !okFrom {
			continue
		}
		if _, okTo := g.Nodes[e.To]; !okTo {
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
		cycle := findCyclePath(g.NodeOrder, adj)
		if len(cycle) > 0 {
			return nil, fmt.Errorf("dependency cycle detected: %s", strings.Join(cycle, " -> "))
		}
		return nil, fmt.Errorf("dependency cycle detected across bays")
	}
	return order, nil
}

func findCyclePath(nodes []string, adj map[string][]string) []string {
	state := map[string]int{} // 0=unvisited, 1=visiting, 2=done
	var stack []string

	var dfs func(u string) []string
	dfs = func(u string) []string {
		state[u] = 1
		stack = append(stack, u)
		for _, v := range adj[u] {
			if state[v] == 1 {
				for i, s := range stack {
					if s == v {
						cycle := append([]string(nil), stack[i:]...)
						cycle = append(cycle, v)
						return cycle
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
