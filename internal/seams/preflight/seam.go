// Package preflight defines the preflight.runner capability seam for zero-secret downstream verification (G3, N12).
package preflight

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the downstream pre-flight verifier inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "preflight.runner"

// DependentResult records one dependent bay's zero-secret build+verify pre-flight outcome.
type DependentResult struct {
	BayID      string `json:"bay_id"`
	Status     string `json:"status"` // "passed", "failed", "skipped"
	RunID      string `json:"run_id,omitempty"`
	DurationMs int64  `json:"duration_ms"`
	Error      string `json:"error,omitempty"`
}

// Report aggregates all dependent pre-flight results for a provider release candidate.
type Report struct {
	ProviderBay string            `json:"provider_bay"`
	Ref         string            `json:"ref"`
	Total       int               `json:"total"`
	Passed      int               `json:"passed"`
	Failed      int               `json:"failed"`
	Summary     string            `json:"summary"` // e.g. "1 of 1 dependents pass"
	AllPassed   bool              `json:"all_passed"`
	Results     []DependentResult `json:"results"`
}

// Runner executes zero-secret downstream pre-flight checks.
type Runner interface {
	Run(providerBay, ref string, payload map[string]any, dependentFilter []string) (Report, error)
}
