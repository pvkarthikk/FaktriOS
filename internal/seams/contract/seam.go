// Package contract defines the contract.registry capability seam for pluggable
// offline contract adapters (openapi in P1; protobuf/graphql/ts-types in P4).
package contract

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

// ServiceKey names the contract adapter registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "contract.registry"

// Change records a single breaking or additive contract change.
type Change struct {
	Kind     string `json:"kind"`
	Severity string `json:"severity"` // "breaking" or "additive"
	Location string `json:"location"`
	Message  string `json:"message"`
}

// DiffReport summarizes compatibility between a base and candidate contract spec.
type DiffReport struct {
	Compatible bool     `json:"compatible"`
	Breaking   []Change `json:"breaking"`
	Additive   []Change `json:"additive"`
}

// Adapter is implemented by plugins/contract/<kind> (strictly offline, S15).
type Adapter interface {
	Kind() string
	ValidateFile(path string) error
	DiffFiles(basePath, candPath string) (DiffReport, error)
	DiffGitRef(repoDir, ref, relPath, candPath string) (DiffReport, error)
}

// Registry manages registered contract adapters and provider-to-consumer checks.
type Registry interface {
	Register(adapter Adapter) cordis.Disposer
	Get(kind string) (Adapter, bool)
	Kinds() []string
	CheckConsumer(provider *manifest.Manifest, dep manifest.Dependency, dependentID, event string) []Change
}
