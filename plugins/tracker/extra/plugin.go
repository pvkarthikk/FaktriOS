// Package trackerextra registers Jira and Linear issue tracker adapters onto tracker.registry (G11).
package trackerextra

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	trseam "github.com/pvkarthikk/FaktriOS/internal/seams/tracker"
)

// Plugin mounts jira and linear adapters onto tracker.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "tracker/extra" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(trseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[trseam.Registry](ctx, trseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(genericTracker{provider: "jira", sigHeader: "X-Jira-Signature"}))
	ctx.Effect(reg.Register(genericTracker{provider: "linear", sigHeader: "Linear-Signature"}))
	return nil
}

type genericTracker struct {
	provider  string
	sigHeader string
}

func (g genericTracker) Provider() string { return g.provider }

func (g genericTracker) VerifySignature(secret string, headers map[string]string, body []byte) error {
	if secret == "" {
		return fmt.Errorf("S21: %s webhook secret missing", g.provider)
	}
	sig := ""
	for k, v := range headers {
		if strings.EqualFold(k, g.sigHeader) {
			sig = strings.TrimPrefix(v, "sha256=")
			break
		}
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	want := hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(want)) {
		return fmt.Errorf("S21: %s signature mismatch", g.provider)
	}
	return nil
}

func (g genericTracker) ParseWebhook(body []byte) (trseam.Ticket, error) {
	var ev struct {
		BayID   string `json:"bay_id"`
		IssueID string `json:"issue_id"`
		Title   string `json:"title"`
		Body    string `json:"body"`
		Author  string `json:"author"`
		URL     string `json:"url"`
	}
	if err := json.Unmarshal(body, &ev); err != nil {
		return trseam.Ticket{}, err
	}
	if ev.BayID == "" || ev.IssueID == "" {
		return trseam.Ticket{}, fmt.Errorf("%s payload missing bay_id or issue_id", g.provider)
	}
	return trseam.Ticket{
		Provider: g.provider,
		IssueID:  ev.IssueID,
		BayID:    ev.BayID,
		Title:    ev.Title,
		Body:     ev.Body,
		Author:   ev.Author,
		URL:      ev.URL,
	}, nil
}

func (genericTracker) PostComment(_, _ string) error { return nil }
