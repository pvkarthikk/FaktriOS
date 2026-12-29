// Package interview defines the interview.engine capability seam for guided setup & daemon-only repo detection (B13, N17).
package interview

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the guided setup interview engine inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "interview.engine"

// RepoDetection summarizes facts discovered strictly by the daemon (never by manager FS access, N17).
type RepoDetection struct {
	Dir            string   `json:"dir"`
	Languages      []string `json:"languages"`
	SuggestedStack string   `json:"suggested_stack"` // "node-api", "go-service", "rust-cli"
	HasOpenAPI     bool     `json:"has_openapi"`
	OpenAPIPath    string   `json:"openapi_path,omitempty"`
	FilesFound     []string `json:"files_found"`
}

// Session represents a persisted guided bay creation interview.
type Session struct {
	ID          string            `json:"id"`
	BayID       string            `json:"bay_id"`
	RepoDir     string            `json:"repo_dir"`
	Template    string            `json:"template"`
	Detection   RepoDetection     `json:"detection"`
	Answers     map[string]string `json:"answers"`
	ManifestYML string            `json:"manifest_yml,omitempty"`
	CreatedAt   string            `json:"created_at"`
}

// Engine runs daemon-only repo detection and starter-template guided setup interviews.
type Engine interface {
	DetectRepo(dir string) (RepoDetection, error)
	Starters() []string
	Start(bayID, repoDir, starter string) (Session, error)
	Answer(sessionID, key, value string) (Session, error)
	RenderManifest(sessionID string) (manifestYAML string, diff string, err error)
}
