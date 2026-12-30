// Package trackerextra registers real Jira and Linear issue tracker adapters onto tracker.registry (G11, K8).
package trackerextra

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	trseam "github.com/pvkarthikk/FaktriOS/internal/seams/tracker"
)

// Plugin mounts jira and linear adapters onto tracker.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "tracker/extra" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(trseam.ServiceKey),
		cordis.Optional(ksseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[trseam.Registry](ctx, trseam.ServiceKey)
	if err != nil {
		return err
	}
	ks, _ := cordis.Use[ksseam.Store](ctx, ksseam.ServiceKey)
	ctx.Effect(reg.Register(genericTracker{provider: "jira", sigHeader: "X-Jira-Signature", ks: ks}))
	ctx.Effect(reg.Register(genericTracker{provider: "linear", sigHeader: "Linear-Signature", ks: ks}))
	return nil
}

type genericTracker struct {
	provider  string
	sigHeader string
	ks        ksseam.Store
}

func (g genericTracker) Provider() string { return g.provider }

func (g genericTracker) getKey(slot, envVar string) string {
	if g.ks != nil {
		if raw, err := g.ks.Get(slot); err == nil && len(raw) > 0 {
			return strings.TrimSpace(string(raw))
		}
	}
	return strings.TrimSpace(os.Getenv(envVar))
}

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

func (g genericTracker) PostComment(issueID, comment string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 15 * time.Second}

	if g.provider == "jira" {
		base := strings.TrimRight(g.getKey("tracker.jira.url", "FAKTRI_JIRA_URL"), "/")
		email := g.getKey("tracker.jira.email", "JIRA_EMAIL")
		token := g.getKey("tracker.jira.token", "JIRA_API_TOKEN")
		if base == "" || token == "" {
			return fmt.Errorf("K8: Jira write-back requires FAKTRI_JIRA_URL and JIRA_API_TOKEN (or tracker.jira.* keystore keys)")
		}
		endpoint := fmt.Sprintf("%s/rest/api/3/issue/%s/comment", base, issueID)
		payload, _ := json.Marshal(map[string]any{
			"body": map[string]any{
				"type":    "doc",
				"version": 1,
				"content": []any{
					map[string]any{
						"type": "paragraph",
						"content": []any{
							map[string]any{"type": "text", "text": comment},
						},
					},
				},
			},
		})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		if email != "" {
			auth := base64.StdEncoding.EncodeToString([]byte(email + ":" + token))
			req.Header.Set("Authorization", "Basic "+auth)
		} else {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := client.Do(req)
		if err != nil {
			return fmt.Errorf("K8: Jira comment POST failed: %w", err)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode >= 300 {
			raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
			return fmt.Errorf("K8: Jira comment POST HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
		}
		return nil
	}

	// Linear GraphQL commentCreate mutation
	endpoint := strings.TrimRight(g.getKey("tracker.linear.url", "FAKTRI_LINEAR_API_URL"), "/")
	if endpoint == "" {
		endpoint = "https://api.linear.app/graphql"
	}
	token := g.getKey("tracker.linear.token", "LINEAR_API_KEY")
	if token == "" {
		return fmt.Errorf("K8: Linear write-back requires LINEAR_API_KEY (or tracker.linear.token keystore key)")
	}
	payload, _ := json.Marshal(map[string]any{
		"query": `mutation($input: CommentCreateInput!) { commentCreate(input: $input) { success } }`,
		"variables": map[string]any{
			"input": map[string]any{"issueId": issueID, "body": comment},
		},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", token)
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("K8: Linear comment POST failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("K8: Linear comment POST HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var gqlResp struct {
		Errors []struct {
			Message string `json:"message"`
		} `json:"errors"`
	}
	if json.Unmarshal(raw, &gqlResp) == nil && len(gqlResp.Errors) > 0 {
		return fmt.Errorf("K8: Linear GraphQL error: %s", gqlResp.Errors[0].Message)
	}
	return nil
}
