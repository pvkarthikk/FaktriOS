// Package discover defines the discover.scanner capability seam for proposing deps[] from lock/manifest files (G12).
package discover

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the dependency discovery scanner inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "discover.scanner"

// Proposal suggests a single deps[] entry without modifying faktri.yml automatically.
type Proposal struct {
	ConsumerBay string `json:"consumer_bay"`
	ProviderBay string `json:"provider_bay,omitempty"`
	PackageName string `json:"package_name"`
	VersionSpec string `json:"version_spec"`
	SourceFile  string `json:"source_file"` // package.json, go.mod, Cargo.toml
	Ecosystem   string `json:"ecosystem"`   // npm, gomod, cargo
	External    bool   `json:"external"`
}

// Parser extracts package dependencies from one ecosystem manifest inside dir.
type Parser interface {
	Ecosystem() string
	ParseDir(dir string) ([]Proposal, error)
}

// Scanner aggregates registered parsers and matches packages against registered bays.
type Scanner interface {
	RegisterParser(p Parser) cordis.Disposer
	Ecosystems() []string
	ScanDir(consumerBay, dir string, knownBays []string) ([]Proposal, error)
	ScanAllRegistered() ([]Proposal, error)
}
