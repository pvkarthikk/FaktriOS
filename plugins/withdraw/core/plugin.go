// Package withdrawcore implements withdraw.service (F7, N11, Q3, N13).
package withdrawcore

import (
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	wdseam "github.com/pvkarthikk/FaktriOS/internal/seams/withdraw"
)

// Plugin provides withdraw.service enforcing N11 origin verification and Q3 cancellation.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "withdraw/core" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(hoseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	_, err := ctx.Provide(wdseam.ServiceKey, &service{store: st, handoffs: hb, engine: eng, audit: aud})
	return err
}

type service struct {
	store    storeseam.Store
	handoffs hoseam.Bus
	engine   engseam.Scheduler
	audit    auditseam.Service
}

func (s *service) Withdraw(originBay, handoffID, actorID, reason string) (wdseam.Result, error) {
	orig, err := s.handoffs.Get(handoffID)
	if err != nil || orig == nil {
		return wdseam.Result{}, fmt.Errorf("handoff %q not found", handoffID)
	}
	// SPEC-04: svc_rollout:<bay> may only withdraw handoffs released by that exact <bay>.
	if len(actorID) > len("svc_rollout:") && actorID[:len("svc_rollout:")] == "svc_rollout:" {
		allowedBay := actorID[len("svc_rollout:"):]
		if allowedBay != originBay || allowedBay != orig.Source.BayID {
			_, _ = s.audit.Append(actorID, "service", "withdraw_denied_rollout_scope", handoffID, map[string]any{
				"actor_bay":     allowedBay,
				"claimed_bay":   originBay,
				"actual_origin": orig.Source.BayID,
			})
			return wdseam.Result{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S21: %s may only withdraw releases for bay %q, not %q", actorID, allowedBay, orig.Source.BayID))
		}
	}
	// N11: ONLY the bay that released the handoff may withdraw it!
	if originBay != orig.Source.BayID {
		_, _ = s.audit.Append(actorID, "operator", "withdraw_denied_n11", handoffID, map[string]any{
			"claimed_origin": originBay,
			"actual_origin":  orig.Source.BayID,
		})
		return wdseam.Result{}, exitcode.Wrap(exitcode.Auth, fmt.Errorf("N11: bay %q cannot withdraw handoff %s released by %q", originBay, handoffID, orig.Source.BayID))
	}

	// Mark original handoff withdrawn (cancels pending deliveries + blocks queued starts via Q3).
	if err := s.handoffs.MarkWithdrawn(handoffID); err != nil {
		return wdseam.Result{}, err
	}

	// Q3: Cancel any non-terminal runs tied to the withdrawn handoff.
	var canceled []string
	if db, err := s.store.DB(); err == nil {
		rows, err := db.Query(`SELECT id FROM runs WHERE handoff_id = ? AND status NOT IN ('completed', 'failed', 'canceled')`, handoffID)
		if err == nil {
			var ids []string
			for rows.Next() {
				var id string
				if rows.Scan(&id) == nil {
					ids = append(ids, id)
				}
			}
			_ = rows.Close()
			for _, id := range ids {
				if err := s.engine.Cancel(id, "handoff_withdrawn"); err == nil {
					canceled = append(canceled, id)
				}
			}
		}
	}

	// Derive superseded_release_tag from original envelope source or payload (F7, item 08).
	supersededTag := orig.Source.ReleaseTag
	if supersededTag == "" && orig.Payload != nil {
		for _, k := range []string{"release_tag", "version", "api_version"} {
			if v, ok := orig.Payload[k].(string); ok && v != "" {
				supersededTag = v
				break
			}
		}
	}

	// Emit signed withdraw envelope superseding handoffID (triggers dependent rollback stages).
	wEnv, dels, err := s.handoffs.Emit(hoseam.EmitRequest{
		BayID:               originBay,
		RootRunID:           orig.Source.RootRunID,
		Event:               "withdraw",
		SupersedesHandoffID: handoffID,
		Payload: map[string]any{
			"withdrawn_handoff_id":   handoffID,
			"superseded_release_tag": supersededTag,
			"reason":                 reason,
		},
	})
	if err != nil {
		return wdseam.Result{}, err
	}

	var rollbackRuns []string
	for _, d := range dels {
		if d.RunID != "" {
			rollbackRuns = append(rollbackRuns, d.RunID)
		}
	}
	_, _ = s.audit.Append(actorID, "operator", "handoff_withdrawn", handoffID, map[string]any{
		"withdraw_handoff_id": wEnv.HandoffID,
		"canceled_runs":       canceled,
		"rollback_runs":       rollbackRuns,
		"reason":              reason,
	})
	return wdseam.Result{
		WithdrawHandoffID: wEnv.HandoffID,
		TargetHandoffID:   handoffID,
		OriginBay:         originBay,
		CanceledRuns:      canceled,
		RollbackRuns:      rollbackRuns,
	}, nil
}
