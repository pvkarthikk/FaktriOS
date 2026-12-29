// Package watcher defines the watcher.registry capability seam for one-sided external adoption (G4).
package watcher

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the external upstream watcher registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "watcher.registry"

// Observation represents a newly observed upstream tag/release/package version.
type Observation struct {
	Source  string         `json:"source"` // "git", "github", "registry"
	Ref     string         `json:"ref"`
	Version string         `json:"version"`
	Payload map[string]any `json:"payload"`
}

// Watcher polls one external source type and returns newly discovered versions.
type Watcher interface {
	Source() string
	Poll(ref, lastVersion string) (*Observation, error)
}

// Registry manages external watchers and synthesizes tainted handoff envelopes (G4).
type Registry interface {
	Register(w Watcher) cordis.Disposer
	Sources() []string
	PollOnce(source, ref, targetBay string) (emittedHandoffID string, changed bool, err error)
}
