// Package receiptrollup implements the receipt.ledger Cordis plugin (F6, G14).
package receiptrollup

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides receipt.ledger for faktri.receipt/v1 validation, rollups, and release badges (G14).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "receipt/rollup" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(schemaseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(hoseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	sch, _ := cordis.MustUse[schemaseam.Registry](ctx, schemaseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	l := &ledger{ctx: ctx, store: st, schemas: sch, ks: ks, handoffs: hb}
	if _, err := ctx.Provide(rcseam.ServiceKey, l); err != nil {
		return err
	}
	// P0.7: Automatically generate signed receipts whenever a handoff-triggered run finishes.
	_, err := ctx.On(engseam.EventRun, func(_ *cordis.Context, payload any) {
		rp, ok := payload.(engseam.RunEventPayload)
		if !ok {
			return
		}
		if rp.Kind != "run_completed" && rp.Kind != "run_failed" && rp.Kind != "run_canceled" && rp.Kind != "run_rejected" {
			return
		}
		l.recordAutoReceiptForRun(rp)
	})
	return err
}

type ledger struct {
	ctx      *cordis.Context
	store    storeseam.Store
	schemas  schemaseam.Registry
	ks       ksseam.Store
	handoffs hoseam.Bus
}

func (l *ledger) recordAutoReceiptForRun(rp engseam.RunEventPayload) {
	db, err := l.store.DB()
	if err != nil {
		return
	}
	var handoffID, bayID, cancelReason, prURL string
	if err := db.QueryRow(`SELECT handoff_id, bay_id, cancel_reason, pr_url FROM runs WHERE id = ?`, rp.RunID).
		Scan(&handoffID, &bayID, &cancelReason, &prURL); err != nil || handoffID == "" {
		return
	}
	var deliveryID string
	_ = db.QueryRow(`SELECT id FROM handoff_deliveries WHERE run_id = ? ORDER BY rowid DESC LIMIT 1`, rp.RunID).Scan(&deliveryID)
	if deliveryID == "" {
		_ = db.QueryRow(`SELECT id FROM handoff_deliveries WHERE handoff_id = ? AND target_bay_id = ? ORDER BY rowid DESC LIMIT 1`, handoffID, bayID).Scan(&deliveryID)
	}
	outcome := "failed"
	summary := fmt.Sprintf("Run %s ended with %s", rp.RunID, rp.Kind)
	switch rp.Kind {
	case "run_completed":
		var rollbackPassed int
		_ = db.QueryRow(`SELECT COUNT(1) FROM run_stages WHERE run_id = ? AND role = 'rollback' AND status = 'passed'`, rp.RunID).Scan(&rollbackPassed)
		if rollbackPassed > 0 {
			outcome = "rolled_back"
			summary = fmt.Sprintf("Run %s rolled back successfully", rp.RunID)
		} else {
			outcome = "succeeded"
			summary = fmt.Sprintf("Run %s completed successfully", rp.RunID)
		}
	case "run_rejected":
		outcome = "rejected"
		summary = fmt.Sprintf("Run %s rejected at approval gate", rp.RunID)
	case "run_canceled":
		if cancelReason == "approval_rejected" {
			outcome = "rejected"
			summary = fmt.Sprintf("Run %s rejected at approval gate", rp.RunID)
		} else {
			outcome = "failed"
			if cancelReason != "" {
				summary = fmt.Sprintf("Run %s canceled: %s", rp.RunID, cancelReason)
			}
		}
	case "run_failed":
		outcome = "failed"
		if cancelReason != "" {
			summary = fmt.Sprintf("Run %s failed: %s", rp.RunID, cancelReason)
		}
	}
	_, _ = l.Record(rcseam.Receipt{
		HandoffID:  handoffID,
		DeliveryID: deliveryID,
		Responder: rcseam.Responder{
			BayID: bayID,
			RunID: rp.RunID,
		},
		Outcome: outcome,
		Summary: summary,
		PRURL:   prURL,
	})
}

func (l *ledger) Record(r rcseam.Receipt) (rcseam.Receipt, error) {
	db, err := l.store.DB()
	if err != nil {
		return rcseam.Receipt{}, err
	}
	if r.ReceiptVersion == "" {
		r.ReceiptVersion = "faktri.receipt/v1"
	}
	if r.ReceiptID == "" {
		var b [8]byte
		_, _ = rand.Read(b[:])
		r.ReceiptID = "rcpt_" + hex.EncodeToString(b[:])
	}
	if r.Responder.FactoryID == "" {
		r.Responder.FactoryID = "local-factory"
	}
	if r.Responder.CompletedAt == "" {
		r.Responder.CompletedAt = time.Now().UTC().Format(time.RFC3339)
	}
	if r.DeliveryID == "" {
		r.DeliveryID = "del_local"
	}

	// Sign with factory Ed25519 key if available.
	if rawKey, err := l.ks.Get("factory.ed25519.priv"); err == nil && len(rawKey) == ed25519.PrivateKeySize {
		priv := ed25519.PrivateKey(rawKey)
		pub := priv.Public().(ed25519.PublicKey)
		kh := sha256.Sum256(pub)
		unsigned := r
		unsigned.Signature = nil
		if canon, err := hoseam.CanonicalJSON(unsigned); err == nil {
			r.Signature = &rcseam.Signature{
				Algorithm: "ed25519",
				KeyID:     "key_" + hex.EncodeToString(kh[:8]),
				Value:     base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, canon)),
			}
		}
	}

	// Validate against embedded schemas/handoff-receipt.v1.schema.json (AC-4.1)!
	raw, _ := json.Marshal(r)
	var doc any
	_ = json.Unmarshal(raw, &doc)
	if findings := l.schemas.ValidateNamed("handoff-receipt.v1.schema.json", doc); len(findings) > 0 {
		var msgs []string
		for _, f := range findings {
			msgs = append(msgs, fmt.Sprintf("%s: %s", f.Path, f.Message))
		}
		return rcseam.Receipt{}, fmt.Errorf("receipt schema invalid: %s", strings.Join(msgs, "; "))
	}

	// P0.7: Deduplicate by (handoff_id, delivery_id) or (handoff_id, responder_bay_id, responder_run_id) so auto + manual receipts never double-count in Rollup.
	if r.DeliveryID != "" && r.DeliveryID != "del_local" {
		_, _ = db.Exec(`DELETE FROM handoff_receipts WHERE handoff_id = ? AND delivery_id = ?`, r.HandoffID, r.DeliveryID)
	}
	if r.Responder.RunID != "" && r.Responder.BayID != "" {
		_, _ = db.Exec(`DELETE FROM handoff_receipts WHERE handoff_id = ? AND responder_bay_id = ? AND responder_run_id = ?`,
			r.HandoffID, r.Responder.BayID, r.Responder.RunID)
	}
	_, err = db.Exec(`INSERT OR REPLACE INTO handoff_receipts
		(receipt_id, handoff_id, delivery_id, responder_factory_id, responder_bay_id, responder_run_id, outcome, receipt_json, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ReceiptID, r.HandoffID, r.DeliveryID, r.Responder.FactoryID, r.Responder.BayID,
		r.Responder.RunID, r.Outcome, string(raw), r.Responder.CompletedAt)
	if err == nil && l.ctx != nil {
		l.ctx.Emit(rcseam.EventReceipt, r)
	}
	return r, err
}

func (l *ledger) Rollup(handoffID string) (rcseam.Rollup, error) {
	db, err := l.store.DB()
	if err != nil {
		return rcseam.Rollup{}, err
	}
	rows, err := db.Query(`SELECT receipt_json FROM handoff_receipts WHERE handoff_id = ? ORDER BY rowid ASC`, handoffID)
	if err != nil {
		return rcseam.Rollup{}, err
	}
	var allReceipts []rcseam.Receipt
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var r rcseam.Receipt
			if json.Unmarshal([]byte(raw), &r) == nil {
				allReceipts = append(allReceipts, r)
			}
		}
	}
	_ = rows.Close()
	if err := rows.Err(); err != nil {
		return rcseam.Rollup{}, err
	}

	// Collapse counts by unique consumer (responder_factory_id, responder_bay_id), using the latest attempt per consumer.
	latestByConsumer := make(map[string]rcseam.Receipt)
	consumerOrder := make([]string, 0)
	for _, r := range allReceipts {
		fid := r.Responder.FactoryID
		if fid == "" {
			fid = "local-factory"
		}
		key := fid + "/" + r.Responder.BayID
		if _, seen := latestByConsumer[key]; !seen {
			consumerOrder = append(consumerOrder, key)
		}
		latestByConsumer[key] = r
	}

	ru := rcseam.Rollup{HandoffID: handoffID, Receipts: allReceipts}
	for _, key := range consumerOrder {
		r := latestByConsumer[key]
		switch r.Outcome {
		case "succeeded":
			ru.Succeeded++
		case "failed", "rejected", "schema_mismatch", "rolled_back":
			ru.Failed++
		}
	}

	dels, _ := l.handoffs.Deliveries(handoffID)
	distinctTargets := make(map[string]bool)
	for _, d := range dels {
		// Delivery.TargetBayID may already be "factory/bay" for remote deliveries or bare bay_id for local.
		t := d.TargetBayID
		if t == "" {
			continue
		}
		key := t
		if !strings.Contains(t, "/") {
			key = "local-factory/" + t
		}
		distinctTargets[key] = true
	}
	ru.Total = len(consumerOrder)
	if len(distinctTargets) > ru.Total {
		ru.Total = len(distinctTargets)
	}
	completed := ru.Succeeded + ru.Failed
	if ru.Total > completed {
		ru.Pending = ru.Total - completed
	}
	ru.Summary = fmt.Sprintf("%d of %d dependents green", ru.Succeeded, ru.Total)
	return ru, nil
}

func (l *ledger) Badge(bayID, releaseRef string) (string, rcseam.Rollup, error) {
	envs, err := l.handoffs.Ledger(bayID, 20)
	if err != nil {
		return "", rcseam.Rollup{}, err
	}
	var target *hoseam.Envelope
	for i := range envs {
		if releaseRef == "" || envs[i].Source.ReleaseTag == releaseRef || envs[i].HandoffID == releaseRef {
			target = &envs[i]
			break
		}
	}
	if target == nil {
		return fmt.Sprintf("%s · 0 of 0 dependents green", nonEmpty(releaseRef, "unreleased")), rcseam.Rollup{}, nil
	}
	ru, err := l.Rollup(target.HandoffID)
	if err != nil {
		return "", ru, err
	}
	ver := nonEmpty(target.Source.ReleaseTag, releaseRef)
	if ver == "" {
		if v, ok := target.Payload["api_version"].(string); ok {
			ver = "v" + v
		} else {
			ver = target.HandoffID
		}
	}
	return fmt.Sprintf("%s · %s", ver, ru.Summary), ru, nil
}

func nonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
