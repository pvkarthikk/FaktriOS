// Package redact defines the redact.scrubber capability seam (S11).
package redact

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the universal secret redactor inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "redact.scrubber"

// Scrubber scrubs known secrets, API tokens, and private keys before logging or sending.
type Scrubber interface {
	RegisterSecret(val string)
	Scrub(s string) string
	ScrubBytes(b []byte) []byte
	ContainsSecret(s string) bool
}
