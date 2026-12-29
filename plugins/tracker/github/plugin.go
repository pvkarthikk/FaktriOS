// Package trackergithub implements tracker.registry and the GitHub Issues adapter (G11, S21).
package trackergithub

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	trseam "github.com/pvkarthikk/FaktriOS/internal/seams/tracker"
)

// Plugin provides tracker.registry and registers the GitHub Issues adapter.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "tracker/github" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(engseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	reg := &registry{
		store:    st,
		engine:   eng,
		audit:    aud,
		adapters: map[string]trseam.Adapter{},
	}
	if _, err := ctx.Provide(trseam.ServiceKey, reg); err != nil {
		return err
	}
	ctx.Effect(reg.Register(&githubAdapter{}))
	return nil
}

type registry struct {
	store    storeseam.Store
	engine   engseam.Scheduler
	audit    auditseam.Service
	mu       sync.RWMutex
	adapters map[string]trseam.Adapter
}

func (r *registry) Register(a trseam.Adapter) cordis.Disposer {
	p := a.Provider()
	r.mu.Lock()
	r.adapters[p] = a
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.adapters, p)
			r.mu.Unlock()
		})
	}
}

func (r *registry) Providers() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.adapters))
	for k := range r.adapters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *registry) HandleWebhook(provider, secret string, headers map[string]string, body []byte) (trseam.Link, error) {
	r.mu.RLock()
	a, ok := r.adapters[provider]
	r.mu.RUnlock()
	if !ok {
		return trseam.Link{}, fmt.Errorf("unknown tracker provider %q", provider)
	}
	// S21: Reject unsigned or bad-signature webhooks before parsing!
	if err := a.VerifySignature(secret, headers, body); err != nil {
		_, _ = r.audit.Append("svc_tracker", "service", "tracker_webhook_rejected_s21", provider, map[string]any{"error": err.Error()})
		return trseam.Link{}, exitcode.Wrap(exitcode.Auth, err)
	}
	ticket, err := a.ParseWebhook(body)
	if err != nil {
		return trseam.Link{}, err
	}
	// S21: Isolate untrusted issue text strictly into structured inputs.json (never prompt-interpolated).
	run, err := r.engine.Enqueue(engseam.EnqueueRequest{
		BayID:       ticket.BayID,
		TriggerType: "tracker",
		InitiatorID: "svc_tracker",
		Inputs: map[string]any{
			"tracker_provider": ticket.Provider,
			"issue_id":         ticket.IssueID,
			"issue_title":      ticket.Title,
			"issue_body":       ticket.Body,
			"issue_author":     ticket.Author,
			"issue_url":        ticket.URL,
			"untrusted":        true,
		},
	})
	if err != nil {
		return trseam.Link{}, err
	}
	db, err := r.store.DB()
	if err != nil {
		return trseam.Link{}, err
	}
	var idb [6]byte
	_, _ = rand.Read(idb[:])
	link := trseam.Link{
		ID:        "trk_" + hex.EncodeToString(idb[:]),
		Provider:  provider,
		IssueID:   ticket.IssueID,
		BayID:     ticket.BayID,
		RunID:     run.ID,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	_, err = db.Exec(`INSERT INTO tracker_links (id, provider, issue_id, bay_id, run_id, comments_json, created_at) VALUES (?, ?, ?, ?, ?, '[]', ?)`,
		link.ID, link.Provider, link.IssueID, link.BayID, link.RunID, link.CreatedAt)
	return link, err
}

func (r *registry) WriteBack(linkID, prURL, receiptSummary string) (trseam.Link, error) {
	link, err := r.GetLink(linkID)
	if err != nil || link == nil {
		return trseam.Link{}, fmt.Errorf("tracker link %q not found", linkID)
	}
	comment := fmt.Sprintf("FaktriOS run %s: PR=%s | Receipt=%s", link.RunID, prURL, receiptSummary)
	r.mu.RLock()
	a := r.adapters[link.Provider]
	r.mu.RUnlock()
	if a != nil {
		_ = a.PostComment(link.IssueID, comment)
	}
	link.CommentsSent = append(link.CommentsSent, comment)
	b, _ := json.Marshal(link.CommentsSent)
	if db, err := r.store.DB(); err == nil {
		_, _ = db.Exec(`UPDATE tracker_links SET comments_json = ? WHERE id = ?`, string(b), link.ID)
	}
	return *link, nil
}

func (r *registry) GetLink(linkID string) (*trseam.Link, error) {
	db, err := r.store.DB()
	if err != nil {
		return nil, err
	}
	var l trseam.Link
	var cJSON string
	err = db.QueryRow(`SELECT id, provider, issue_id, bay_id, run_id, comments_json, created_at FROM tracker_links WHERE id = ?`, linkID).
		Scan(&l.ID, &l.Provider, &l.IssueID, &l.BayID, &l.RunID, &cJSON, &l.CreatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(cJSON), &l.CommentsSent)
	return &l, nil
}

type githubAdapter struct {
	mu       sync.Mutex
	comments []string
}

func (*githubAdapter) Provider() string { return "github" }

func (*githubAdapter) VerifySignature(secret string, headers map[string]string, body []byte) error {
	if secret == "" {
		return fmt.Errorf("S21: webhook secret not configured")
	}
	sig := ""
	for k, v := range headers {
		if strings.EqualFold(k, "X-Hub-Signature-256") {
			sig = v
			break
		}
	}
	if !strings.HasPrefix(sig, "sha256=") {
		return fmt.Errorf("S21: missing or malformed X-Hub-Signature-256 header")
	}
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write(body)
	expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
	if !hmac.Equal([]byte(sig), []byte(expected)) {
		return fmt.Errorf("S21: GitHub webhook HMAC signature mismatch")
	}
	return nil
}

func (*githubAdapter) ParseWebhook(body []byte) (trseam.Ticket, error) {
	var ev struct {
		BayID string `json:"bay_id"`
		Issue struct {
			Number  int    `json:"number"`
			Title   string `json:"title"`
			Body    string `json:"body"`
			HTMLURL string `json:"html_url"`
			User    struct {
				Login string `json:"login"`
			} `json:"user"`
		} `json:"issue"`
	}
	if err := json.Unmarshal(body, &ev); err != nil {
		return trseam.Ticket{}, err
	}
	if ev.BayID == "" {
		return trseam.Ticket{}, fmt.Errorf("bay_id missing in webhook payload")
	}
	return trseam.Ticket{
		Provider: "github",
		IssueID:  fmt.Sprintf("#%d", ev.Issue.Number),
		BayID:    ev.BayID,
		Title:    ev.Issue.Title,
		Body:     ev.Issue.Body,
		Author:   ev.Issue.User.Login,
		URL:      ev.Issue.HTMLURL,
	}, nil
}

func (g *githubAdapter) PostComment(issueID, comment string) error {
	g.mu.Lock()
	g.comments = append(g.comments, issueID+": "+comment)
	g.mu.Unlock()
	return nil
}
