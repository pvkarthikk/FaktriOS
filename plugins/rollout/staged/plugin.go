// Package rolloutstaged implements rollout.engine for staged multi-wave rollouts with auto-withdraw (G7).
package rolloutstaged

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	rlseam "github.com/pvkarthikk/FaktriOS/internal/seams/rollout"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	wdseam "github.com/pvkarthikk/FaktriOS/internal/seams/withdraw"
)

// Plugin provides rollout.engine advancing waves on green receipts and auto-withdrawing past failure threshold.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "rollout/staged" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(hoseam.ServiceKey),
		cordis.Require(rcseam.ServiceKey),
		cordis.Require(wdseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	wd, _ := cordis.MustUse[wdseam.Service](ctx, wdseam.ServiceKey)
	eng := &engine{store: st, handoffs: hb, receipts: rc, withdraw: wd}
	if _, err := ctx.Provide(rlseam.ServiceKey, eng); err != nil {
		return err
	}
	// P1.16: Automatically advance active rollouts when a receipt arrives for their handoff.
	_, err := ctx.On(rcseam.EventReceipt, func(_ *cordis.Context, payload any) {
		rcpt, ok := payload.(rcseam.Receipt)
		if !ok || rcpt.HandoffID == "" {
			return
		}
		eng.advanceForHandoff(rcpt.HandoffID)
	})
	return err
}

type engine struct {
	store    storeseam.Store
	handoffs hoseam.Bus
	receipts rcseam.Ledger
	withdraw wdseam.Service
}

func (e *engine) advanceForHandoff(handoffID string) {
	db, err := e.store.DB()
	if err != nil {
		return
	}
	rows, err := db.Query(`SELECT id FROM rollouts WHERE handoff_id = ? AND status = 'active'`, handoffID)
	if err != nil {
		return
	}
	var ids []string
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	_ = rows.Close()
	for _, id := range ids {
		_, _ = e.Advance(id)
	}
}

func (e *engine) Start(providerBay, handoffID string, waves []rlseam.Wave, maxFailed int, autoWithdraw bool) (rlseam.Rollout, error) {
	return e.StartWithPct(providerBay, handoffID, waves, maxFailed, nil, autoWithdraw)
}

func (e *engine) StartWithPct(providerBay, handoffID string, waves []rlseam.Wave, maxFailed int, maxPct *float64, autoWithdraw bool) (rlseam.Rollout, error) {
	db, err := e.store.DB()
	if err != nil {
		return rlseam.Rollout{}, err
	}
	if len(waves) == 0 {
		return rlseam.Rollout{}, fmt.Errorf("at least one rollout wave is required")
	}
	if maxFailed <= 0 {
		maxFailed = 1
	}
	var idb [6]byte
	_, _ = rand.Read(idb[:])
	id := "rl_" + hex.EncodeToString(idb[:])
	now := time.Now().UTC().Format(time.RFC3339)
	awI := 0
	if autoWithdraw {
		awI = 1
	}
	if _, err := db.Exec(`INSERT INTO rollouts (id, provider_bay, handoff_id, status, max_failed, auto_withdraw, current_wave, created_at)
		VALUES (?, ?, ?, 'active', ?, ?, 0, ?)`, id, providerBay, handoffID, maxFailed, awI, now); err != nil {
		return rlseam.Rollout{}, err
	}
	if maxPct != nil {
		_, _ = db.Exec(`UPDATE rollouts SET max_failed_pct = ? WHERE id = ?`, *maxPct, id)
	}
	for i := range waves {
		waves[i].Index = i
		waves[i].Status = "pending"
		if i == 0 {
			waves[i].Status = "active"
		}
		baysB, _ := json.Marshal(waves[i].Bays)
		_, _ = db.Exec(`INSERT INTO rollout_waves (rollout_id, wave_index, name, bays_json, status) VALUES (?, ?, ?, ?, ?)`,
			id, i, waves[i].Name, string(baysB), waves[i].Status)
	}
	// P1.16: Deliver wave 0 immediately via handoff.bus.
	if e.handoffs != nil && len(waves[0].Bays) > 0 {
		_, _ = e.handoffs.DeliverToBays(handoffID, waves[0].Bays)
	}
	updated, err := e.Status(id)
	if err == nil && updated != nil {
		return *updated, nil
	}
	return rlseam.Rollout{
		ID:           id,
		ProviderBay:  providerBay,
		HandoffID:    handoffID,
		Status:       "active",
		MaxFailed:    maxFailed,
		AutoWithdraw: autoWithdraw,
		CurrentWave:  0,
		Waves:        waves,
		CreatedAt:    now,
	}, nil
}

func (e *engine) Advance(rolloutID string) (rlseam.Rollout, error) {
	rl, err := e.Status(rolloutID)
	if err != nil || rl == nil {
		return rlseam.Rollout{}, fmt.Errorf("rollout %q not found", rolloutID)
	}
	if rl.Status != "active" {
		return *rl, nil
	}
	ru, err := e.receipts.Rollup(rl.HandoffID)
	if err != nil {
		return *rl, err
	}
	cur := &rl.Waves[rl.CurrentWave]
	bayOutcome := map[string]string{}
	for _, r := range ru.Receipts {
		bayOutcome[r.Responder.BayID] = r.Outcome
	}

	failed := 0
	succeeded := 0
	for _, b := range cur.Bays {
		switch bayOutcome[b] {
		case "succeeded":
			succeeded++
		case "failed", "rejected", "schema_mismatch":
			failed++
		}
	}

	db, _ := e.store.DB()
	if rlseam.ThresholdExceeded(failed, len(cur.Bays), rl.MaxFailed, rl.MaxFailedPct) {
		cur.Status = "failed"
		_, _ = db.Exec(`UPDATE rollout_waves SET status = 'failed' WHERE rollout_id = ? AND wave_index = ?`, rl.ID, cur.Index)
		if rl.AutoWithdraw {
			return e.Withdraw(rl.ID, "svc_rollout", fmt.Sprintf("wave %s failed (%d of %d failed; max_failed %d)", cur.Name, failed, len(cur.Bays), rl.MaxFailed))
		}
		rl.Status = "paused"
		_, _ = db.Exec(`UPDATE rollouts SET status = 'paused' WHERE id = ?`, rl.ID)
		return *rl, nil
	}

	if succeeded == len(cur.Bays) {
		cur.Status = "passed"
		_, _ = db.Exec(`UPDATE rollout_waves SET status = 'passed' WHERE rollout_id = ? AND wave_index = ?`, rl.ID, cur.Index)
		if rl.CurrentWave+1 < len(rl.Waves) {
			rl.CurrentWave++
			rl.Waves[rl.CurrentWave].Status = "active"
			_, _ = db.Exec(`UPDATE rollouts SET current_wave = ? WHERE id = ?`, rl.CurrentWave, rl.ID)
			_, _ = db.Exec(`UPDATE rollout_waves SET status = 'active' WHERE rollout_id = ? AND wave_index = ?`, rl.ID, rl.CurrentWave)
			// P1.16: Automatically dispatch the next wave's bays!
			if e.handoffs != nil && len(rl.Waves[rl.CurrentWave].Bays) > 0 {
				_, _ = e.handoffs.DeliverToBays(rl.HandoffID, rl.Waves[rl.CurrentWave].Bays)
			}
			if refreshed, err := e.Status(rl.ID); err == nil && refreshed != nil {
				return *refreshed, nil
			}
		} else {
			rl.Status = "completed"
			_, _ = db.Exec(`UPDATE rollouts SET status = 'completed' WHERE id = ?`, rl.ID)
		}
	}
	return *rl, nil
}

func (e *engine) Pause(rolloutID string) (rlseam.Rollout, error) {
	db, err := e.store.DB()
	if err != nil {
		return rlseam.Rollout{}, err
	}
	_, _ = db.Exec(`UPDATE rollouts SET status = 'paused' WHERE id = ?`, rolloutID)
	rl, err := e.Status(rolloutID)
	if err != nil || rl == nil {
		return rlseam.Rollout{}, fmt.Errorf("rollout %q not found", rolloutID)
	}
	return *rl, nil
}

func (e *engine) Withdraw(rolloutID, actorID, reason string) (rlseam.Rollout, error) {
	rl, err := e.Status(rolloutID)
	if err != nil || rl == nil {
		return rlseam.Rollout{}, fmt.Errorf("rollout %q not found", rolloutID)
	}
	if _, err := e.withdraw.Withdraw(rl.ProviderBay, rl.HandoffID, actorID, reason); err != nil {
		return *rl, err
	}
	if db, err := e.store.DB(); err == nil {
		_, _ = db.Exec(`UPDATE rollouts SET status = 'withdrawn' WHERE id = ?`, rl.ID)
		_, _ = db.Exec(`UPDATE rollout_waves SET status = 'withdrawn' WHERE rollout_id = ? AND status IN ('pending','active')`, rl.ID)
	}
	updated, _ := e.Status(rolloutID)
	return *updated, nil
}

func (e *engine) Status(rolloutID string) (*rlseam.Rollout, error) {
	db, err := e.store.DB()
	if err != nil {
		return nil, err
	}
	var rl rlseam.Rollout
	var awI int
	err = db.QueryRow(`SELECT id, provider_bay, handoff_id, status, max_failed, auto_withdraw, current_wave, created_at FROM rollouts WHERE id = ?`, rolloutID).
		Scan(&rl.ID, &rl.ProviderBay, &rl.HandoffID, &rl.Status, &rl.MaxFailed, &awI, &rl.CurrentWave, &rl.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rl.AutoWithdraw = awI == 1
	var pct sql.NullFloat64
	if db.QueryRow(`SELECT max_failed_pct FROM rollouts WHERE id = ?`, rolloutID).Scan(&pct) == nil && pct.Valid {
		v := pct.Float64
		rl.MaxFailedPct = &v
	}
	rows, err := db.Query(`SELECT wave_index, name, bays_json, status FROM rollout_waves WHERE rollout_id = ? ORDER BY wave_index ASC`, rolloutID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var w rlseam.Wave
			var bj string
			if rows.Scan(&w.Index, &w.Name, &bj, &w.Status) == nil {
				_ = json.Unmarshal([]byte(bj), &w.Bays)
				rl.Waves = append(rl.Waves, w)
			}
		}
	}
	return &rl, nil
}
