// Package webui defines the webui.host capability seam for the embedded SPA (B6, S18).
package webui

import (
	"net/http"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the embedded Web UI host service inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "webui.host"

// EventPanel broadcasts panel registrations to the Web UI shell.
var EventPanel = cordis.EventSpec{
	Name: "webui/panel",
	Mode: cordis.ModeEmit,
}

// Panel describes a top-level view registered into the Web UI navigation shell.
type Panel struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Path        string `json:"path"`
	Category    string `json:"category"`
	Description string `json:"description"`
}

// ActionCard is a daemon-issued approval/governance card rendered by the Web UI (S18).
// Managers and untrusted inputs cannot forge a DaemonIssued card.
type ActionCard struct {
	ID           string `json:"id"`
	Kind         string `json:"kind"` // "approval", "changeset", "evolve", "playbook"
	ApprovalID   string `json:"approval_id,omitempty"`
	BoundDigest  string `json:"bound_digest,omitempty"`
	BayID        string `json:"bay_id,omitempty"`
	Title        string `json:"title"`
	Summary      string `json:"summary"`
	DaemonIssued bool   `json:"daemon_issued"`
	Signature    string `json:"signature"`
	ExpiresAt    string `json:"expires_at,omitempty"`
}

// ServeOptions configures the HTTP(S) listener for `faktri ui`.
type ServeOptions struct {
	ListenAddr  string
	TLSCertPath string
	TLSKeyPath  string
}

// Host embeds the React SPA and enforces all S18 Web UI security controls.
type Host interface {
	RegisterPanel(panel Panel) cordis.Disposer
	Panels() []Panel
	Handler() http.Handler
	Serve(opts ServeOptions) (*http.Server, string, error)
	SanitizeHTML(raw string) string
	IssueActionCard(card ActionCard) ActionCard
	VerifyActionCard(card ActionCard) bool
}
