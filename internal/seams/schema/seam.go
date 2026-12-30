// Package schema defines the schema.registry capability seam (offline Draft 2020-12).
package schema

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the offline JSON Schema registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "schema.registry"

// Finding captures a single schema validation or offline-$ref error.
type Finding struct {
	Rule    string
	Path    string
	Message string
}

// Registry validates documents strictly offline against embedded schemas (S15).
type Registry interface {
	ValidateFaktriV1(raw map[string]any) []Finding
	ValidateNamed(name string, doc any) []Finding
	ValidateSchema(schemaDoc map[string]any, doc any) []Finding
	CheckOfflineRefs(rootPath string, v any) []Finding
	ReadSchema(name string) ([]byte, error)
}
