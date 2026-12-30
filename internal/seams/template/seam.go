// Package template defines the template.catalog capability seam (F19, N15, N16, N18, N19).
package template

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the composable bay template catalog inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "template.catalog"

// Info summarizes a built-in or pack-provided composable bay template.
type Info struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	Kind        string `json:"kind"` // "language", "framework", "app-type", "combo"
	Scope       string `json:"scope"`
	Description string `json:"description"`
	Lang        string `json:"lang,omitempty"`
	Framework   string `json:"framework,omitempty"`
	AppType     string `json:"app_type,omitempty"`
	PackID      string `json:"pack_id,omitempty"`
	RawJSON     []byte `json:"raw_json,omitempty"`
}

// Pack records an admin-pinned Git template pack verified by commit + SHA-256 (N15).
type Pack struct {
	ID        string `json:"id"`
	GitURL    string `json:"git_url"`
	CommitSHA string `json:"commit_sha"`
	SHA256    string `json:"sha256"`
	AddedBy   string `json:"added_by"`
	AddedAt   string `json:"added_at"`
	UpdatedAt string `json:"updated_at"`
}

// AddPackRequest registers an external template pack pinned to a commit and SHA-256 (N15).
type AddPackRequest struct {
	ID             string
	GitURL         string
	CommitSHA      string
	ExpectedSHA256 string
	ArchiveBytes   []byte
	TemplateJSONs  map[string][]byte
	ActorID        string
}

// DiffResult describes a 3-way diff between a bay's current manifest and a newer template version (N19).
type DiffResult struct {
	BayID         string   `json:"bay_id"`
	TemplateID    string   `json:"template_id"`
	FromVersion   string   `json:"from_version"`
	ToVersion     string   `json:"to_version"`
	UserPreserved []string `json:"user_preserved"`
	AddedKeys     []string `json:"added_keys"`
	UpdatedKeys   []string `json:"updated_keys"`
	UnifiedDiff   string   `json:"unified_diff"`
}

// Catalog manages the curated 8 v1 combos, admin-pinned Git packs, safe layer merging, and 3-way upgrades.
type Catalog interface {
	List() ([]Info, error)
	Show(id string) (*Info, error)
	ValidateTemplateJSON(raw []byte) error
	RenderManifest(templateID, bayID, repoPath string, extraLayers ...map[string]any) (map[string]any, error)
	AddPack(req AddPackRequest) (Pack, error)
	UpdatePack(req AddPackRequest) (Pack, string, error)
	ListPacks() ([]Pack, error)
	Diff(bayID, templateID string, userManifest map[string]any, fromVersion string) (DiffResult, error)
	Upgrade(bayID, templateID string, userManifest map[string]any, fromVersion string) (map[string]any, DiffResult, error)
}
