// Package keystore defines the keystore.store capability seam for OS-protected credentials (S6, N21).
package keystore

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the credential store inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "keystore.store"

// Store persists private keys, session tokens, and landing credentials encrypted off-DB.
type Store interface {
	Get(key string) ([]byte, error)
	Set(key string, val []byte) error
	Delete(key string) error
	Has(key string) bool
}

// BackendReporter is optionally implemented by keystore plugins to report their actual active backend.
type BackendReporter interface {
	BackendName() string
}
