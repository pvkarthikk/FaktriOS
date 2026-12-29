// Package impact defines the impact.formatter capability seam for deterministic
// CI/PR reports with optional counts-only privacy mode (G8, T5).
package impact

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/seams/contract"
)

// ServiceKey names the impact report formatter inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "impact.formatter"

// DependentStatus summarizes how one dependent bay is affected by a provider change.
type DependentStatus struct {
	BayID            string   `json:"bay_id"`
	Alias            string   `json:"alias"`
	Event            string   `json:"event"`
	Mode             string   `json:"mode"`
	Status           string   `json:"status"` // "ok" or "breaking"
	RequiresApproval bool     `json:"requires_approval"`
	Issues           []string `json:"issues,omitempty"`
}

// Report is the canonical input to all deterministic output formatters.
type Report struct {
	Provider          string              `json:"provider"`
	Event             string              `json:"event"`
	CountsOnly        bool                `json:"counts_only"`
	TotalDependents   int                 `json:"total_dependents"`
	CompatibleCount   int                 `json:"compatible_count"`
	BreakingCount     int                 `json:"breaking_count"`
	ApprovalsRequired int                 `json:"approvals_required"`
	ContractDiff      contract.DiffReport `json:"contract_diff"`
	Dependents        []DependentStatus   `json:"dependents,omitempty"`
	Notice            string              `json:"notice,omitempty"`
}

// Finalize computes aggregate counts and, when CountsOnly is true, strips all
// dependent bay names/aliases/issues before serialization (T5).
func (r *Report) Finalize() {
	r.TotalDependents = len(r.Dependents)
	r.CompatibleCount = 0
	r.BreakingCount = 0
	r.ApprovalsRequired = 0
	for _, d := range r.Dependents {
		if d.Status == "breaking" {
			r.BreakingCount++
		} else {
			r.CompatibleCount++
		}
		if d.RequiresApproval {
			r.ApprovalsRequired++
		}
	}
	if r.CountsOnly {
		r.Dependents = nil
	}
}

// FormatFunc renders a finalized Report in a specific output format.
type FormatFunc func(rep Report) (string, error)

// Service allows plugins to register/unregister formats and render reports.
type Service interface {
	RegisterFormat(name string, fn FormatFunc) cordis.Disposer
	Formats() []string
	Format(rep Report, format string) (string, error)
}
