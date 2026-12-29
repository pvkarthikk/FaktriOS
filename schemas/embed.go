// Package schemas embeds FaktriOS's authoritative Draft 2020-12 JSON Schemas
// for fully offline validation (S15).
package schemas

import "embed"

// FS holds all embedded JSON Schema files.
//
//go:embed *.json
var FS embed.FS

// Authoritative schema filenames and canonical $id URLs.
const (
	FaktriV1File = "faktri.v1.schema.json"
	FaktriV1ID   = "https://faktrios.dev/schemas/faktri.v1.schema.json"

	HandoffEnvelopeV1File = "handoff-envelope.v1.schema.json"
	HandoffEnvelopeV1ID   = "https://faktrios.dev/schemas/handoff-envelope.v1.schema.json"

	HandoffReceiptV1File = "handoff-receipt.v1.schema.json"
	HandoffReceiptV1ID   = "https://faktrios.dev/schemas/handoff-receipt.v1.schema.json"

	TemplateV1File = "template.v1.schema.json"
	TemplateV1ID   = "https://faktrios.dev/schemas/template.v1.schema.json"

	EvolutionProposalV1File = "evolution-proposal.v1.schema.json"
	EvolutionProposalV1ID   = "https://faktrios.dev/schemas/evolution-proposal.v1.schema.json"
)
