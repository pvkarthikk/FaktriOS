package graph

import "sort"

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

// CascadePlan captures the read-only downstream cascade preview (F8).
type CascadePlan struct {
	Provider          string        `json:"provider"`
	Event             string        `json:"event"`
	Steps             []CascadeStep `json:"steps"`
	TotalDependents   int           `json:"total_dependents"`
	ApprovalsRequired int           `json:"approvals_required"`
}

// PlanCascade computes all transitive downstream bays impacted when providerID
// emits event (e.g. "release" or "deploy").
func PlanCascade(g *Graph, providerID, event string) CascadePlan {
	if event == "" {
		event = "release"
	}
	type qItem struct {
		bayID string
		depth int
	}
	visited := map[string]bool{providerID: true}
	queue := []qItem{{bayID: providerID, depth: 0}}
	var steps []CascadeStep

	for len(queue) > 0 {
		curr := queue[0]
		queue = queue[1:]
		edges := g.DependentsOf(curr.bayID, event)
		for _, e := range edges {
			mode := e.Mode
			if n, ok := g.Nodes[e.To]; ok {
				for _, dep := range n.Manifest.Manifest.Deps {
					if dep.Bay == curr.bayID && dep.Alias == e.Alias {
						mode = dep.EffectiveMode(event)
						break
					}
				}
			}
			requiresApproval := mode == "approve"
			steps = append(steps, CascadeStep{
				BayID:            e.To,
				Alias:            e.Alias,
				Depth:            curr.depth + 1,
				Event:            event,
				Mode:             mode,
				When:             e.When,
				RequiresApproval: requiresApproval,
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
	return CascadePlan{
		Provider:          providerID,
		Event:             event,
		Steps:             steps,
		TotalDependents:   len(steps),
		ApprovalsRequired: approvals,
	}
}
