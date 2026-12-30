package rolloutstaged_test

import (
	"strings"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	rlseam "github.com/pvkarthikk/FaktriOS/internal/seams/rollout"
	wdseam "github.com/pvkarthikk/FaktriOS/internal/seams/withdraw"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestSPEC04_05_SoakManualSvcRolloutAndTimeouts(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("full")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctx.Dispose)

	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "team")
	_ = au.AddUser("usr_admin", "usr_op", "Op", authseam.RoleOperator)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	rl, _ := cordis.MustUse[rlseam.Engine](ctx, rlseam.ServiceKey)
	wd, _ := cordis.MustUse[wdseam.Service](ctx, wdseam.ServiceKey)
	cfg := rl.(rlseam.Configurer)

	baseTime := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	now := baseTime
	cfg.SetClock(func() time.Time { return now })

	env, _, err := hb.Emit(hoseam.EmitRequest{BayID: "prov", Event: "release", Payload: map[string]any{"v": "1"}, DeferDelivery: true})
	if err != nil {
		t.Fatal(err)
	}

	// 1. green-receipt waits for soak duration before advancing.
	r, err := cfg.StartWithConfig(rlseam.StartConfig{
		ProviderBay:  "prov",
		HandoffID:    env.HandoffID,
		ContinueOn:   "green-receipt",
		WaveTimeout:  "24h",
		MaxFailed:    1,
		AutoWithdraw: true,
		Waves: []rlseam.Wave{
			{Name: "w0", Bays: []string{"cons-a"}, Soak: "10m"},
			{Name: "w1", Bays: []string{"cons-b"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rc.Record(rcseam.Receipt{HandoffID: env.HandoffID, DeliveryID: "d_a", Responder: rcseam.Responder{BayID: "cons-a"}, Outcome: "succeeded"})
	r2, err := rl.Advance(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r2.CurrentWave != 0 {
		t.Fatalf("expected rollout to hold on wave 0 during soak, got wave %d", r2.CurrentWave)
	}
	now = now.Add(11 * time.Minute)
	r3, err := rl.Advance(r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r3.CurrentWave != 1 {
		t.Fatalf("expected rollout to advance after soak elapsed, got wave %d", r3.CurrentWave)
	}

	// 2. manual mode waits until operator Continue; svc_rollout:* CANNOT advance waves!
	envM, _, _ := hb.Emit(hoseam.EmitRequest{BayID: "prov", Event: "release", Payload: map[string]any{"v": "2"}, DeferDelivery: true})
	rm, err := cfg.StartWithConfig(rlseam.StartConfig{
		ProviderBay: "prov",
		HandoffID:   envM.HandoffID,
		ContinueOn:  "manual",
		Waves: []rlseam.Wave{
			{Name: "w0", Bays: []string{"cons-a"}},
			{Name: "w1", Bays: []string{"cons-b"}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _ = rc.Record(rcseam.Receipt{HandoffID: envM.HandoffID, DeliveryID: "d_m1", Responder: rcseam.Responder{BayID: "cons-a"}, Outcome: "succeeded"})
	rm2, _ := rl.Advance(rm.ID)
	if rm2.CurrentWave != 0 {
		t.Fatalf("manual rollout must wait for Continue, got wave %d", rm2.CurrentWave)
	}
	if _, err := cfg.Continue(rm.ID, "svc_rollout:prov"); err == nil {
		t.Fatal("svc_rollout:prov must NOT be allowed to advance waves")
	}
	rm3, err := cfg.Continue(rm.ID, "usr_op")
	if err != nil || rm3.CurrentWave != 1 {
		t.Fatalf("operator Continue failed: wave=%d err=%v", rm3.CurrentWave, err)
	}

	// 3. svc_rollout:<other> denied on withdraw.
	if _, err := wd.Withdraw("prov", envM.HandoffID, "svc_rollout:other-bay", "nope"); err == nil || !strings.Contains(err.Error(), "S21") {
		t.Fatalf("expected S21 deny for wrong svc_rollout bay, got %v", err)
	}

	// 4. wave_timeout triggers auto-withdraw under svc_rollout:prov.
	envT, _, _ := hb.Emit(hoseam.EmitRequest{BayID: "prov", Event: "release", Payload: map[string]any{"v": "3"}, DeferDelivery: true})
	rt, err := cfg.StartWithConfig(rlseam.StartConfig{
		ProviderBay:  "prov",
		HandoffID:    envT.HandoffID,
		WaveTimeout:  "1m",
		MaxFailed:    1,
		AutoWithdraw: true,
		Waves:        []rlseam.Wave{{Name: "w0", Bays: []string{"cons-missing"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	rt2, err := rl.Advance(rt.ID)
	if err != nil || rt2.Status != "withdrawn" {
		t.Fatalf("expected auto-withdraw on wave_timeout, got status=%q err=%v", rt2.Status, err)
	}
	if !hb.IsWithdrawn(envT.HandoffID) {
		t.Fatal("expected handoff withdrawn after wave_timeout")
	}

	// 5. rolled_back receipt counts as failure and trips threshold.
	envRB, _, _ := hb.Emit(hoseam.EmitRequest{BayID: "prov", Event: "release", Payload: map[string]any{"v": "4"}, DeferDelivery: true})
	rrb, _ := cfg.StartWithConfig(rlseam.StartConfig{
		ProviderBay:  "prov",
		HandoffID:    envRB.HandoffID,
		MaxFailed:    1,
		AutoWithdraw: true,
		Waves:        []rlseam.Wave{{Name: "w0", Bays: []string{"cons-rb"}}},
	})
	_, _ = rc.Record(rcseam.Receipt{HandoffID: envRB.HandoffID, DeliveryID: "d_rb", Responder: rcseam.Responder{BayID: "cons-rb"}, Outcome: "rolled_back"})
	rrb2, _ := rl.Status(rrb.ID)
	if rrb2.Status != "withdrawn" {
		t.Fatalf("expected rolled_back to trip threshold & auto-withdraw, got %q", rrb2.Status)
	}
}
