// Package metrics defines the metrics.collector capability seam for cost/latency metrics & daily budgets (F13).
package metrics

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the SQLite metrics & daily budget collector inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "metrics.collector"

// Summary aggregates runs, failures, and spend for a bay or whole factory.
type Summary struct {
	BayID         string  `json:"bay_id"`
	Day           string  `json:"day"`
	RunsTotal     int     `json:"runs_total"`
	RunsSucceeded int     `json:"runs_succeeded"`
	RunsFailed    int     `json:"runs_failed"`
	SpendUSD      float64 `json:"spend_usd"`
	BudgetMaxUSD  float64 `json:"budget_max_usd,omitempty"`
	BudgetExceed  bool    `json:"budget_exceeded"`
}

// Collector tracks per-bay daily cost and enforces max_daily_usd budgets (F13).
type Collector interface {
	RecordRun(bayID string, succeeded bool, costUSD float64) error
	Summary(bayID string) (Summary, error)
	CheckDailyBudget(bayID string, maxDailyUSD float64) (exceeded bool, spent float64, err error)
}
