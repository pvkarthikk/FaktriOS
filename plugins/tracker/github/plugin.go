// Package trackergithub implements tracker.registry and the real GitHub Issues adapter (G11, S21, K8).
package trackergithub

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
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
		cordis.Optional(ksseam.ServiceKey),
		cordis.Optional(policyseam.ServiceKey),
		cordis.Optional(mseam.LoaderKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	ks, _ := cordis.Use[ksseam.Store](ctx, ksseam.ServiceKey)
	pol, _ := cordis.Use[policyseam.Service](ctx, policyseam.ServiceKey)

	reg := &registry{
		ctx:      ctx,
		store:    st,
		engine:   eng,
		audit:    aud,
		adapters: map[string]trseam.Adapter{},
	}
	if _, err := ctx.Provide(trseam.ServiceKey, reg); err != nil {
		return err
	}
	ctx.Effect(reg.Register(&githubAdapter{ctx: ctx, ks: ks, policy: pol}))
	// P1.20: Automatic tracker write-back when a linked run reaches a terminal state.
	_, err := ctx.On(engseam.EventRun, func(_ *cordis.Context, payload any) {
		rp, ok := payload.(engseam.RunEventPayload)
		if !ok {
			return
		}
		if rp.Kind != "run_completed" && rp.Kind != "run_failed" && rp.Kind != "run_canceled" && rp.Kind != "run_rejected" {
			return
		}
		reg.autoWriteBackForRun(rp)
	})
	return err
}

type registry struct {
	ctx      *cordis.Context
	store    storeseam.Store
	engine   engseam.Scheduler
	audit    auditseam.Service
	mu       sync.RWMutex
	adapters map[string]trseam.Adapter
}

func (r *registry) autoWriteBackForRun(rp engseam.RunEventPayload) {
	db, err := r.store.DB()
	if err != nil {
		return
	}
	rows, err := db.Query(`SELECT id, comments_json FROM tracker_links WHERE run_id = ?`, rp.RunID)
	if err != nil {
		return
	}
	type linkRow struct{ id, comments string }
	var pending []linkRow
	for rows.Next() {
		var lr linkRow
		if rows.Scan(&lr.id, &lr.comments) == nil {
			pending = append(pending, lr)
		}
	}
	_ = rows.Close()
	if len(pending) == 0 {
		return
	}
	prURL := ""
	if run, err := r.engine.RunDetail(rp.RunID); err == nil && run != nil {
		prURL = run.PRURL
	}
	summary := fmt.Sprintf("status=%s", rp.Status)
	for _, lr := range pending {
		var existing []string
		_ = json.Unmarshal([]byte(lr.comments), &existing)
		if len(existing) > 0 {
			continue
		}
		_, _ = r.WriteBack(lr.id, prURL, summary)
	}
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

func (r *registry) resolveBayForWebhook(body []byte) string {
	var ev struct {
		Repository struct {
			FullName string `json:"full_name"`
			HTMLURL  string `json:"html_url"`
		} `json:"repository"`
		Issue struct {
			Labels []struct {
				Name string `json:"name"`
			} `json:"labels"`
		} `json:"issue"`
	}
	if json.Unmarshal(body, &ev) != nil || ev.Repository.FullName == "" {
		return ""
	}
	pol, hasPol := cordis.Use[policyseam.Service](r.ctx, policyseam.ServiceKey)
	ldr, hasLdr := cordis.Use[mseam.Loader](r.ctx, mseam.LoaderKey)
	if !hasPol || !hasLdr {
		return ""
	}
	bays, err := pol.ListBays()
	if err != nil {
		return ""
	}
	repoLower := strings.ToLower(ev.Repository.FullName)
	for _, b := range bays {
		if b.Status != "active" {
			continue
		}
		lm, err := ldr.LoadBytes(b.ManifestPath, []byte(b.ManifestYAML))
		if err != nil {
			continue
		}
		repoMatches := strings.Contains(strings.ToLower(lm.Manifest.Bay.Repo.URL), repoLower)
		for _, trig := range lm.Manifest.Triggers {
			if trig.Enabled != nil && !*trig.Enabled {
				continue
			}
			if trig.Type == "github-issue" || trig.Type == "tracker" || trig.Type == "github_issue" {
				if repoMatches {
					return b.ID
				}
			}
		}
		if repoMatches && len(lm.Manifest.Triggers) == 0 {
			return b.ID
		}
	}
	return ""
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
		// P1.20: Fall back to manifest-driven routing for standard GitHub webhooks without synthetic bay_id.
		if provider == "github" && strings.Contains(err.Error(), "bay_id missing") {
			routedBay := r.resolveBayForWebhook(body)
			if routedBay == "" {
				return trseam.Link{}, fmt.Errorf("no active bay matches GitHub issue webhook repository")
			}
			var ghEv struct {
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
			if jErr := json.Unmarshal(body, &ghEv); jErr != nil {
				return trseam.Link{}, jErr
			}
			ticket = trseam.Ticket{
				Provider: "github",
				IssueID:  fmt.Sprintf("#%d", ghEv.Issue.Number),
				BayID:    routedBay,
				Title:    ghEv.Issue.Title,
				Body:     ghEv.Issue.Body,
				Author:   ghEv.Issue.User.Login,
				URL:      ghEv.Issue.HTMLURL,
			}
		} else {
			return trseam.Link{}, err
		}
	}
	// Persist tracker_link BEFORE enqueuing so synchronous EventRun auto write-back finds the link row!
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
		IssueURL:  ticket.URL,
		CreatedAt: time.Now().UTC().Format(time.RFC3339),
	}
	_, err = db.Exec(`INSERT INTO tracker_links (id, provider, issue_id, bay_id, run_id, issue_url, comments_json, created_at) VALUES (?, ?, ?, ?, '', ?, '[]', ?)`,
		link.ID, link.Provider, link.IssueID, link.BayID, link.IssueURL, link.CreatedAt)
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
	link.RunID = run.ID
	if run.ID != "" {
		_, _ = db.Exec(`UPDATE tracker_links SET run_id = ? WHERE id = ?`, run.ID, link.ID)
		if run.Status == "completed" || run.Status == "failed" || run.Status == "canceled" {
			r.autoWriteBackForRun(engseam.RunEventPayload{RunID: run.ID, BayID: run.BayID, Status: run.Status, Kind: "run_" + run.Status})
		}
	}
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
	if a == nil {
		return trseam.Link{}, fmt.Errorf("tracker provider %q not registered", link.Provider)
	}
	// K8: Really deliver the comment and propagate delivery errors!
	if up, ok := a.(trseam.URLPoster); ok {
		if err := up.PostCommentForLink(*link, comment); err != nil {
			return trseam.Link{}, err
		}
	} else {
		if err := a.PostComment(link.IssueID, comment); err != nil {
			return trseam.Link{}, err
		}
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
	err = db.QueryRow(`SELECT id, provider, issue_id, bay_id, run_id, issue_url, comments_json, created_at FROM tracker_links WHERE id = ?`, linkID).
		Scan(&l.ID, &l.Provider, &l.IssueID, &l.BayID, &l.RunID, &l.IssueURL, &cJSON, &l.CreatedAt)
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
	ctx    *cordis.Context
	ks     ksseam.Store
	policy policyseam.Service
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

var ghIssueURLRe = regexp.MustCompile(`github\.com/([^/]+/[^/]+)/issues/(\d+)`)

func (g *githubAdapter) resolveToken() string {
	if g.ks != nil {
		if raw, err := g.ks.Get("tracker.github.token"); err == nil && len(raw) > 0 {
			return strings.TrimSpace(string(raw))
		}
	}
	if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		return tok
	}
	return strings.TrimSpace(os.Getenv("GITHUB_TOKEN"))
}

func (g *githubAdapter) PostComment(issueID, comment string) error {
	return g.PostCommentForLink(trseam.Link{IssueID: issueID}, comment)
}

func (g *githubAdapter) PostCommentForLink(link trseam.Link, comment string) error {
	ownerRepo := strings.TrimSpace(os.Getenv("FAKTRI_GITHUB_REPO"))
	issueNum := strings.TrimPrefix(strings.TrimSpace(link.IssueID), "#")
	if m := ghIssueURLRe.FindStringSubmatch(link.IssueURL); len(m) == 3 {
		if ownerRepo == "" {
			ownerRepo = m[1]
		}
		if issueNum == "" {
			issueNum = m[2]
		}
	}
	if ownerRepo == "" || issueNum == "" {
		return fmt.Errorf("K8: cannot resolve GitHub owner/repo and issue number from url=%q id=%q (or set FAKTRI_GITHUB_REPO)", link.IssueURL, link.IssueID)
	}
	token := g.resolveToken()
	apiBase := strings.TrimRight(strings.TrimSpace(os.Getenv("FAKTRI_GITHUB_API_URL")), "/")
	if apiBase == "" {
		apiBase = "https://api.github.com"
		if token == "" {
			return fmt.Errorf("K8: GitHub token missing; set tracker.github.token in keystore or GH_TOKEN/GITHUB_TOKEN")
		}
	}
	endpoint := fmt.Sprintf("%s/repos/%s/issues/%s/comments", apiBase, ownerRepo, issueNum)
	bodyBytes, _ := json.Marshal(map[string]string{"body": comment})
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "FaktriOS/1.3")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return fmt.Errorf("K8: GitHub comment POST failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 300 {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return fmt.Errorf("K8: GitHub comment POST HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
