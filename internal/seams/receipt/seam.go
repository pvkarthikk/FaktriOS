// Package receipt defines the receipt.ledger capability seam for faktri.receipt/v1 & badges (F6, G14).
package receipt

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the receipt ledger and badge generator inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "receipt.ledger"

// EventReceipt fires whenever a receipt is validated, signed, and stored.
var EventReceipt = cordis.EventSpec{
	Name: "receipt/recorded",
	Mode: cordis.ModeEmit,
}

// Receipt matches schemas/handoff-receipt.v1.schema.json strictly.
type Receipt struct {
	ReceiptVersion string     `json:"receipt_version"`
	ReceiptID      string     `json:"receipt_id"`
	HandoffID      string     `json:"handoff_id"`
	DeliveryID     string     `json:"delivery_id"`
	Responder      Responder  `json:"responder"`
	Outcome        string     `json:"outcome"` // succeeded, failed, rejected, schema_mismatch, filtered_out, rolled_back
	Summary        string     `json:"summary,omitempty"`
	Traceparent    string     `json:"traceparent,omitempty"`
	PRURL          string     `json:"pr_url,omitempty"`
	ErrorCode      string     `json:"error_code,omitempty"`
	Signature      *Signature `json:"signature,omitempty"`
}

type Responder struct {
	FactoryID   string `json:"factory_id"`
	BayID       string `json:"bay_id"`
	RunID       string `json:"run_id,omitempty"`
	CompletedAt string `json:"completed_at"`
}

type Signature struct {
	Algorithm string `json:"algorithm"`
	KeyID     string `json:"key_id"`
	Value     string `json:"value"`
}

// Rollup aggregates dependent receipts for a handoff release.
type Rollup struct {
	HandoffID string    `json:"handoff_id"`
	Total     int       `json:"total"`
	Succeeded int       `json:"succeeded"`
	Failed    int       `json:"failed"`
	Pending   int       `json:"pending"`
	Summary   string    `json:"summary"` // e.g. "2 of 2 dependents green"
	Receipts  []Receipt `json:"receipts"`
}

// Ledger records, verifies, rolls up receipts, and formats shareable badges (G14).
type Ledger interface {
	Record(r Receipt) (Receipt, error)
	Rollup(handoffID string) (Rollup, error)
	Badge(bayID, releaseRef string) (string, Rollup, error)
}
