// Package attest defines the attest.exporter capability seam for in-toto/SLSA & CloudEvents provenance (G9, AC-7.4, AC-7.13).
package attest

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
)

// ServiceKey names the attestation exporter registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "attest.exporter"

// Formatter produces and verifies one attestation format (e.g. in-toto-slsa-v1, cloudevents-1.0).
type Formatter interface {
	Format() string
	Export(env hoseam.Envelope) ([]byte, error)
	Verify(doc []byte) (valid bool, reason string, err error)
}

// Exporter manages pluggable attestation formats with reversible Cordis registration.
type Exporter interface {
	RegisterFormat(f Formatter) cordis.Disposer
	Formats() []string
	Export(format, handoffID string) ([]byte, error)
	Verify(format string, doc []byte) (valid bool, reason string, err error)
}
