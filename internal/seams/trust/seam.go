// Package trust defines the trust.pin capability seam for trusted-branch manifest pinning (S13).
package trust

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the trusted manifest pinning service inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "trust.pin"

// Status describes a bay's current manifest trust state.
type Status struct {
	BayID         string `json:"bay_id"`
	TrustedBranch string `json:"trusted_branch"`
	PinnedSHA256  string `json:"pinned_sha256"`
	CurrentSHA256 string `json:"current_sha256"`
	State         string `json:"state"` // "trusted", "untrusted", "drifted"
	TrustedBy     string `json:"trusted_by,omitempty"`
	TrustedAt     string `json:"trusted_at,omitempty"`
}

// DiffResult shows the textual diff between pinned and current trusted_branch faktri.yml.
type DiffResult struct {
	Status  Status `json:"status"`
	Diff    string `json:"diff"`
	Changed bool   `json:"changed"`
}

// Service pins and verifies faktri.yml loaded exclusively from bay.repo.trusted_branch (S13).
type Service interface {
	Pin(actorID, bayID string) (Status, error)
	Status(bayID string) (Status, error)
	Diff(bayID string) (DiffResult, error)
	ReadTrustedManifest(bayID string) ([]byte, string, error)
}
