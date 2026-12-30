// Package rolloutstaged implements rollout.engine for staged multi-wave rollouts with auto-withdraw (G7).
package rolloutstaged

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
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
		cordis.Optional(authseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	wd, _ := cordis.MustUse[wdseam.Service](ctx, wdseam.ServiceKey)
	eng := &engine{ctx: ctx, store: st, handoffs: hb, receipts: rc, withdraw: wd}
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
	ctx      *cordis.Context
	store    storeseam.Store
	handoffs hoseam.Bus
	receipts rcseam.Ledger
	withdraw wdseam.Service
	mu       sync.Mutex
	clock    func() time.Time
}

func (e *engine) now() time.Time {
	e.mu.Lock()
	c := e.clock
	e.mu.Unlock()
	if c != nil {
		return c().UTC()
	}
	return time.Now().UTC()
}

func (e *engine) SetClock(now func() time.Time) {
	e.mu.Lock()
	e.clock = now
	e.mu.Unlock()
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
	explicit := maxFailed > 0
	if !explicit && maxPct == nil {
		maxFailed = 1
		explicit = true
	}
	return e.StartWithConfig(rlseam.StartConfig{
		ProviderBay:       providerBay,
		HandoffID:         handoffID,
		Waves:             waves,
		ContinueOn:        "green-receipt",
		WaveTimeout:       "24h",
		MaxFailed:         maxFailed,
		MaxFailedExplicit: explicit,
		MaxFailedPct:      maxPct,
		AutoWithdraw:      autoWithdraw,
	})
}

func (e *engine) StartWithConfig(cfg rlseam.StartConfig) (rlseam.Rollout, error) {
	db, err := e.store.DB()
	if err != nil {
		return rlseam.Rollout{}, err
	}
	if len(cfg.Waves) == 0 {
		return rlseam.Rollout{}, fmt.Errorf("at least one rollout wave is required")
	}
	continueOn := cfg.ContinueOn
	if continueOn == "" {
		continueOn = "green-receipt"
	}
	if continueOn != "green-receipt" && continueOn != "manual" {
		return rlseam.Rollout{}, fmt.Errorf("invalid continue_on %q (want green-receipt or manual)", continueOn)
	}
	waveTimeout := cfg.WaveTimeout
	if waveTimeout == "" {
		waveTimeout = "24h"
	}
	maxFailed := cfg.MaxFailed
	explicit := cfg.MaxFailedExplicit || maxFailed > 0
	if !explicit && cfg.MaxFailedPct == nil {
		maxFailed = 1
		explicit = true
	}
	var idb [6]byte
	_, _ = rand.Read(idb[:])
	id := "rl_" + hex.EncodeToString(idb[:])
	now := e.now().Format(time.RFC3339Nano)
	awI := 0
	if cfg.AutoWithdraw {
		awI = 1
	}
	expI := 0
	if explicit {
		expI = 1
	}
	if _, err := db.Exec(`INSERT INTO rollouts (id, provider_bay, handoff_id, status, continue_on, wave_timeout, max_failed, max_failed_explicit, auto_withdraw, current_wave, created_at)
		VALUES (?, ?, ?, 'active', ?, ?, ?, ?, ?, 0, ?)`, id, cfg.ProviderBay, cfg.HandoffID, continueOn, waveTimeout, maxFailed, expI, awI, now); err != nil {
		return rlseam.Rollout{}, err
	}
	if cfg.MaxFailedPct != nil {
		_, _ = db.Exec(`UPDATE rollouts SET max_failed_pct = ? WHERE id = ?`, *cfg.MaxFailedPct, id)
	}
	waves := make([]rlseam.Wave, len(cfg.Waves))
	copy(waves, cfg.Waves)
	for i := range waves {
		waves[i].Index = i
		waves[i].Status = "pending"
		waves[i].StartedAt = ""
		waves[i].GreenAt = ""
		if i == 0 {
			waves[i].Status = "active"
			waves[i].StartedAt = now
		}
		baysB, _ := json.Marshal(waves[i].Bays)
		_, _ = db.Exec(`INSERT INTO rollout_waves (rollout_id, wave_index, name, bays_json, soak, started_at, green_at, status) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, i, waves[i].Name, string(baysB), waves[i].Soak, waves[i].StartedAt, "", waves[i].Status)
	}
	// P1.16: Deliver wave 0 immediately via handoff.bus.
	if e.handoffs != nil && len(waves[0].Bays) > 0 {
		_, _ = e.handoffs.DeliverToBays(cfg.HandoffID, waves[0].Bays)
	}
	updated, err := e.Status(id)
	if err == nil && updated != nil {
		return *updated, nil
	}
	return rlseam.Rollout{
		ID:                id,
		ProviderBay:       cfg.ProviderBay,
		HandoffID:         cfg.HandoffID,
		Status:            "active",
		ContinueOn:        continueOn,
		WaveTimeout:       waveTimeout,
		MaxFailed:         maxFailed,
		MaxFailedExplicit: explicit,
		MaxFailedPct:      cfg.MaxFailedPct,
		AutoWithdraw:      cfg.AutoWithdraw,
		CurrentWave:       0,
		Waves:             waves,
		CreatedAt:         now,
	}, nil
}

func (e *engine) Advance(rolloutID string) (rlseam.Rollout, error) {
	return e.advanceInternal(rolloutID, false)
}

// Continue advances a rollout waiting in continue_on: manual mode; requires operator+ (never svc_rollout:*).
func (e *engine) Continue(rolloutID, actorID string) (rlseam.Rollout, error) {
	if strings.HasPrefix(actorID, "svc_rollout:") {
		return rlseam.Rollout{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S21: %s cannot advance rollout waves; only withdraw is permitted", actorID))
	}
	rl, err := e.Status(rolloutID)
	if err != nil || rl == nil {
		return rlseam.Rollout{}, fmt.Errorf("rollout %q not found", rolloutID)
	}
	if e.ctx != nil {
		if au, _ := cordis.Use[authseam.Service](e.ctx, authseam.ServiceKey); au != nil {
			if ok, _ := au.CheckRole(actorID, authseam.RoleOperator, "bay", rl.ProviderBay); !ok {
				return rlseam.Rollout{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("operator or admin role required to continue rollout %s", rolloutID))
			}
		}
	}
	return e.advanceInternal(rolloutID, true)
}

func (e *engine) advanceInternal(rolloutID string, manualConfirm bool) (rlseam.Rollout, error) {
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

	now := e.now()
	timedOut := false
	if cur.StartedAt != "" {
		wtDur := 24 * time.Hour
		if rl.WaveTimeout != "" {
			if d, pErr := time.ParseDuration(rl.WaveTimeout); pErr == nil && d > 0 {
				wtDur = d
			}
		}
		if started, pErr := time.Parse(time.RFC3339Nano, cur.StartedAt); pErr == nil && now.Sub(started) >= wtDur {
			timedOut = true
		}
	}

	failed := 0
	succeeded := 0
	for _, b := range cur.Bays {
		switch bayOutcome[b] {
		case "succeeded":
			succeeded++
		case "failed", "rejected", "schema_mismatch", "rolled_back":
			failed++
		default:
			if timedOut {
				failed++
			}
		}
	}

	db, _ := e.store.DB()
	effMaxFailed := rl.MaxFailed
	if !rl.MaxFailedExplicit && rl.MaxFailedPct != nil {
		effMaxFailed = 0
	}
	if rlseam.ThresholdExceeded(failed, len(cur.Bays), effMaxFailed, rl.MaxFailedPct) {
		cur.Status = "failed"
		_, _ = db.Exec(`UPDATE rollout_waves SET status = 'failed' WHERE rollout_id = ? AND wave_index = ?`, rl.ID, cur.Index)
		if rl.AutoWithdraw {
			// SPEC-04: svc_rollout:<bay> only withdraws for that exact bay; daemon advances waves.
			return e.Withdraw(rl.ID, "svc_rollout:"+rl.ProviderBay, fmt.Sprintf("wave %s failed (%d of %d failed; max_failed %d)", cur.Name, failed, len(cur.Bays), rl.MaxFailed))
		}
		rl.Status = "paused"
		_, _ = db.Exec(`UPDATE rollouts SET status = 'paused' WHERE id = ?`, rl.ID)
		return *rl, nil
	}

	if succeeded == len(cur.Bays) {
		if cur.GreenAt == "" {
			cur.GreenAt = now.Format(time.RFC3339Nano)
			_, _ = db.Exec(`UPDATE rollout_waves SET green_at = ? WHERE rollout_id = ? AND wave_index = ?`, cur.GreenAt, rl.ID, cur.Index)
		}
		// SPEC-04: In manual mode, wait for explicit operator Continue.
		if rl.ContinueOn == "manual" && !manualConfirm {
			return *rl, nil
		}
		// SPEC-04: In green-receipt mode, wait until soak duration has elapsed.
		if rl.ContinueOn != "manual" && cur.Soak != "" {
			if soakDur, pErr := time.ParseDuration(cur.Soak); pErr == nil && soakDur > 0 {
				if greenAt, gErr := time.Parse(time.RFC3339Nano, cur.GreenAt); gErr == nil && now.Sub(greenAt) < soakDur {
					return *rl, nil
				}
			}
		}

		cur.Status = "passed"
		_, _ = db.Exec(`UPDATE rollout_waves SET status = 'passed' WHERE rollout_id = ? AND wave_index = ?`, rl.ID, cur.Index)
		if rl.CurrentWave+1 < len(rl.Waves) {
			rl.CurrentWave++
			rl.Waves[rl.CurrentWave].Status = "active"
			startedAt := now.Format(time.RFC3339Nano)
			rl.Waves[rl.CurrentWave].StartedAt = startedAt
			_, _ = db.Exec(`UPDATE rollouts SET current_wave = ? WHERE id = ?`, rl.CurrentWave, rl.ID)
			_, _ = db.Exec(`UPDATE rollout_waves SET status = 'active', started_at = ? WHERE rollout_id = ? AND wave_index = ?`, startedAt, rl.ID, rl.CurrentWave)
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
	var awI, expI int
	var pct sql.NullFloat64
	err = db.QueryRow(`SELECT id, provider_bay, handoff_id, status, continue_on, wave_timeout, max_failed, max_failed_explicit, max_failed_pct, auto_withdraw, current_wave, created_at FROM rollouts WHERE id = ?`, rolloutID).
		Scan(&rl.ID, &rl.ProviderBay, &rl.HandoffID, &rl.Status, &rl.ContinueOn, &rl.WaveTimeout, &rl.MaxFailed, &expI, &pct, &awI, &rl.CurrentWave, &rl.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rl.AutoWithdraw = awI == 1
	rl.MaxFailedExplicit = expI == 1
	if pct.Valid {
		v := pct.Float64
		rl.MaxFailedPct = &v
	}
	rows, err := db.Query(`SELECT wave_index, name, bays_json, soak, started_at, green_at, status FROM rollout_waves WHERE rollout_id = ? ORDER BY wave_index ASC`, rolloutID)
	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var w rlseam.Wave
			var bj string
			if rows.Scan(&w.Index, &w.Name, &bj, &w.Soak, &w.StartedAt, &w.GreenAt, &w.Status) == nil {
				_ = json.Unmarshal([]byte(bj), &w.Bays)
				rl.Waves = append(rl.Waves, w)
			}
		}
	}
	return &rl, nil
}
