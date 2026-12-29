// Package metricssqlite implements the metrics.collector Cordis plugin tracking daily spend and budgets (F13).
package metricssqlite

import (
	"database/sql"
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	metricsseam "github.com/pvkarthikk/FaktriOS/internal/seams/metrics"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides metrics.collector and hooks run/event to record run spend & enforce max_daily_usd (F13).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "metrics/sqlite" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(pauseseam.ServiceKey),
		cordis.Require(policyseam.ServiceKey),
		cordis.Require(mseam.LoaderKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	ps, _ := cordis.MustUse[pauseseam.Controller](ctx, pauseseam.ServiceKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)

	c := &collector{store: st, pause: ps, policy: pol, loader: ldr}
	if _, err := ctx.Provide(metricsseam.ServiceKey, c); err != nil {
		return err
	}
	_, err := ctx.On(engseam.EventRun, func(_ *cordis.Context, payload any) {
		ev, ok := payload.(engseam.RunEventPayload)
		if !ok {
			return
		}
		if ev.Kind == "run_completed" || ev.Kind == "run_failed" {
			_ = c.RecordRun(ev.BayID, ev.Kind == "run_completed", ev.CostUSD)
		}
	})
	return err
}

type collector struct {
	store  storeseam.Store
	pause  pauseseam.Controller
	policy policyseam.Service
	loader mseam.Loader
}

func (c *collector) RecordRun(bayID string, succeeded bool, costUSD float64) error {
	db, err := c.store.DB()
	if err != nil {
		return err
	}
	day := time.Now().UTC().Format("2006-01-02")
	succ, fail := 0, 0
	if succeeded {
		succ = 1
	} else {
		fail = 1
	}
	if _, err := db.Exec(`INSERT INTO metrics_daily (bay_id, day, runs_total, runs_succeeded, runs_failed, spend_usd)
		VALUES (?, ?, 1, ?, ?, ?)
		ON CONFLICT(bay_id, day) DO UPDATE SET
			runs_total = runs_total + 1,
			runs_succeeded = runs_succeeded + excluded.runs_succeeded,
			runs_failed = runs_failed + excluded.runs_failed,
			spend_usd = spend_usd + excluded.spend_usd`,
		bayID, day, succ, fail, costUSD); err != nil {
		return err
	}
	// Check bay max_daily_usd -> pause bay on exceed (F13).
	if bay, err := c.policy.GetBay(bayID); err == nil && bay != nil {
		if lm, err := c.loader.LoadBytes(bay.ManifestPath, []byte(bay.ManifestYAML)); err == nil {
			if lm.Manifest.Budget != nil && lm.Manifest.Budget.MaxDailyUSD > 0 {
				if exc, spent, _ := c.CheckDailyBudget(bayID, lm.Manifest.Budget.MaxDailyUSD); exc {
					_, _ = c.pause.Pause("bay:"+bayID, "svc_budget", fmt.Sprintf("daily budget exceeded ($%.2f > $%.2f)", spent, lm.Manifest.Budget.MaxDailyUSD))
				}
			}
		}
	}
	return nil
}

func (c *collector) Summary(bayID string) (metricsseam.Summary, error) {
	db, err := c.store.DB()
	if err != nil {
		return metricsseam.Summary{}, err
	}
	day := time.Now().UTC().Format("2006-01-02")
	sum := metricsseam.Summary{BayID: bayID, Day: day}
	if bayID == "" {
		err = db.QueryRow(`SELECT COALESCE(SUM(runs_total),0), COALESCE(SUM(runs_succeeded),0), COALESCE(SUM(runs_failed),0), COALESCE(SUM(spend_usd),0)
			FROM metrics_daily WHERE day = ?`, day).Scan(&sum.RunsTotal, &sum.RunsSucceeded, &sum.RunsFailed, &sum.SpendUSD)
	} else {
		err = db.QueryRow(`SELECT runs_total, runs_succeeded, runs_failed, spend_usd FROM metrics_daily WHERE bay_id = ? AND day = ?`,
			bayID, day).Scan(&sum.RunsTotal, &sum.RunsSucceeded, &sum.RunsFailed, &sum.SpendUSD)
		if err == sql.ErrNoRows {
			return sum, nil
		}
	}
	return sum, err
}

func (c *collector) CheckDailyBudget(bayID string, maxDailyUSD float64) (bool, float64, error) {
	s, err := c.Summary(bayID)
	if err != nil {
		return false, 0, err
	}
	return maxDailyUSD > 0 && s.SpendUSD > maxDailyUSD, s.SpendUSD, nil
}
