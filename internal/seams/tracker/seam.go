// Package tracker defines the tracker.registry capability seam for issue intake & PR/receipt write-back (G11, S21).
package tracker

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the issue tracker adapter registry inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "tracker.registry"

// Ticket represents an untrusted issue payload isolated as structured data (S21).
type Ticket struct {
	Provider string `json:"provider"` // "github", "jira", "linear"
	IssueID  string `json:"issue_id"`
	BayID    string `json:"bay_id"`
	Title    string `json:"title"`
	Body     string `json:"body"`
	Author   string `json:"author"`
	URL      string `json:"url"`
}

// Link persists the binding between an external issue and a FaktriOS run.
type Link struct {
	ID           string   `json:"id"`
	Provider     string   `json:"provider"`
	IssueID      string   `json:"issue_id"`
	BayID        string   `json:"bay_id"`
	RunID        string   `json:"run_id"`
	IssueURL     string   `json:"issue_url,omitempty"`
	CommentsSent []string `json:"comments_sent,omitempty"`
	CreatedAt    string   `json:"created_at"`
}

// Adapter verifies webhook signatures and parses/writes back to one issue tracker.
type Adapter interface {
	Provider() string
	VerifySignature(secret string, headers map[string]string, body []byte) error
	ParseWebhook(body []byte) (Ticket, error)
	PostComment(issueID, comment string) error
}

// URLPoster is optionally implemented by adapters that use the stored issue URL to post write-back comments.
type URLPoster interface {
	PostCommentForLink(link Link, comment string) error
}

// Registry manages tracker adapters, verified webhook intake, and PR/receipt write-back.
type Registry interface {
	Register(a Adapter) cordis.Disposer
	Providers() []string
	HandleWebhook(provider, secret string, headers map[string]string, body []byte) (Link, error)
	WriteBack(linkID, prURL, receiptSummary string) (Link, error)
	GetLink(linkID string) (*Link, error)
}
