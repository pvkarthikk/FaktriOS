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
	_, err := ctx.Provide(rcseam.ServiceKey, &ledger{store: st, schemas: sch, ks: ks, handoffs: hb})
	return err
}

type ledger struct {
	store    storeseam.Store
	schemas  schemaseam.Registry
	ks       ksseam.Store
	handoffs hoseam.Bus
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

	_, err = db.Exec(`INSERT OR REPLACE INTO handoff_receipts
		(receipt_id, handoff_id, delivery_id, responder_factory_id, responder_bay_id, responder_run_id, outcome, receipt_json, completed_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		r.ReceiptID, r.HandoffID, r.DeliveryID, r.Responder.FactoryID, r.Responder.BayID,
		r.Responder.RunID, r.Outcome, string(raw), r.Responder.CompletedAt)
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
	defer rows.Close()

	ru := rcseam.Rollup{HandoffID: handoffID}
	for rows.Next() {
		var raw string
		if rows.Scan(&raw) == nil {
			var r rcseam.Receipt
			if json.Unmarshal([]byte(raw), &r) == nil {
				ru.Receipts = append(ru.Receipts, r)
				if r.Outcome == "succeeded" {
					ru.Succeeded++
				} else if r.Outcome == "failed" || r.Outcome == "rejected" || r.Outcome == "schema_mismatch" {
					ru.Failed++
				}
			}
		}
	}
	dels, _ := l.handoffs.Deliveries(handoffID)
	ru.Total = len(ru.Receipts)
	if len(dels) > ru.Total {
		ru.Total = len(dels)
		ru.Pending = ru.Total - len(ru.Receipts)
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
