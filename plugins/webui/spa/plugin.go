// Package webuispa implements the Sealed webui.host plugin embedding web/dist/
// and enforcing all S18 Web UI security controls (B6, S18, AC-8.1, AC-8.7).
package webuispa

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	csseam "github.com/pvkarthikk/FaktriOS/internal/seams/changeset"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	evseam "github.com/pvkarthikk/FaktriOS/internal/seams/evolve"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	tplseam "github.com/pvkarthikk/FaktriOS/internal/seams/template"
	uiseam "github.com/pvkarthikk/FaktriOS/internal/seams/webui"
	"github.com/pvkarthikk/FaktriOS/web"
)

// Plugin provides the Sealed webui.host service (B6, S18).
var Plugin cordis.SealedPlugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "webui/spa" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(ipcseam.ServiceKey),
		cordis.Require(authseam.ServiceKey),
		cordis.Optional(policyseam.ServiceKey),
		cordis.Optional(appseam.ServiceKey),
		cordis.Optional(csseam.ServiceKey),
		cordis.Optional(tplseam.ServiceKey),
		cordis.Optional(evseam.ServiceKey),
		cordis.Optional(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	pol, _ := cordis.Use[policyseam.Service](ctx, policyseam.ServiceKey)
	ap, _ := cordis.Use[appseam.Service](ctx, appseam.ServiceKey)
	cs, _ := cordis.Use[csseam.Coordinator](ctx, csseam.ServiceKey)
	tpl, _ := cordis.Use[tplseam.Catalog](ctx, tplseam.ServiceKey)
	ev, _ := cordis.Use[evseam.Engine](ctx, evseam.ServiceKey)
	aud, _ := cordis.Use[auditseam.Service](ctx, auditseam.ServiceKey)

	distFS, err := web.DistFS()
	if err != nil {
		return fmt.Errorf("load embedded web/dist: %w", err)
	}

	hmacKey := make([]byte, 32)
	_, _ = rand.Read(hmacKey)

	h := &host{
		ctx:        ctx,
		auth:       au,
		policy:     pol,
		approv:     ap,
		changeset:  cs,
		templates:  tpl,
		evolve:     ev,
		audit:      aud,
		distFS:     distFS,
		hmacKey:    hmacKey,
		csrfTokens: map[string]string{},
		panels:     defaultPanels(),
	}

	// Capture live run events for the Web UI activity feed.
	ctx.On(engseam.EventRun, func(_ *cordis.Context, payload any) {
		if rp, ok := payload.(engseam.RunEventPayload); ok {
			h.mu.Lock()
			h.events = append(h.events, uiEvent{
				Time:   time.Now().UTC().Format(time.RFC3339),
				Kind:   rp.Kind,
				Detail: h.SanitizeHTML(fmt.Sprintf("%s/%s (%s)", rp.BayID, rp.RunID, rp.Status)),
			})
			if len(h.events) > 50 {
				h.events = h.events[len(h.events)-50:]
			}
			h.mu.Unlock()
		}
	})

	// Reversible effect: cleanly shut down any HTTP servers started via Serve() on ctx.Dispose() (AC-8.11).
	ctx.Effect(func() {
		h.mu.Lock()
		srvs := append([]*http.Server(nil), h.servers...)
		h.servers = nil
		h.mu.Unlock()
		for _, srv := range srvs {
			shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = srv.Shutdown(shutCtx)
			cancel()
		}
	})

	_, err = ctx.Provide(uiseam.ServiceKey, h)
	return err
}

type uiEvent struct {
	Time   string `json:"time"`
	Kind   string `json:"kind"`
	Detail string `json:"detail"`
}

type host struct {
	ctx       *cordis.Context
	auth      authseam.Service
	policy    policyseam.Service
	approv    appseam.Service
	changeset csseam.Coordinator
	templates tplseam.Catalog
	evolve    evseam.Engine
	audit     auditseam.Service
	distFS    fs.FS
	hmacKey   []byte

	mu          sync.RWMutex
	panels      []uiseam.Panel
	csrfTokens  map[string]string // bearerToken -> csrfToken
	allowedHost string
	servers     []*http.Server
	events      []uiEvent
}

func defaultPanels() []uiseam.Panel {
	return []uiseam.Panel{
		{ID: "dashboard", Title: "Factory Overview", Path: "/", Category: "core", Description: "Live factory status, assembly lines, and health checks."},
		{ID: "bays", Title: "Bays", Path: "/bays", Category: "core", Description: "Registered bays, trust pins, and privilege baselines."},
		{ID: "runs", Title: "Runs", Path: "/runs", Category: "core", Description: "Active and historical bay executions and repair loops."},
		{ID: "queue", Title: "Assembly Lines", Path: "/queue", Category: "core", Description: "Serial queue and parallel git worktree assembly lines."},
		{ID: "handoffs", Title: "Handoffs & Receipts", Path: "/handoffs", Category: "core", Description: "Signed typed contracts, receipts, and release badges."},
		{ID: "approvals", Title: "Approvals", Path: "/approvals", Category: "governance", Description: "Daemon-only Action Cards bound by cryptographic digest."},
		{ID: "changesets", Title: "Change Sets", Path: "/changesets", Category: "governance", Description: "Linked cross-bay PRs merged strictly in dependency order."},
		{ID: "chat", Title: "Managers Chat", Path: "/chat", Category: "managers", Description: "Factory Manager and Bay Manager threads with taint isolation."},
		{ID: "federation", Title: "Federation", Path: "/federation", Category: "federation", Description: "Paired remote factories, Ed25519 keys, and attestations."},
		{ID: "templates", Title: "Templates", Path: "/templates", Category: "catalog", Description: "8 curated v1 combos and admin-pinned Git template packs."},
		{ID: "memory-evolve", Title: "Memory & Evolution", Path: "/memory-evolve", Category: "intelligence", Description: "3-tier bay memory with taint tracking and daemon-graded trials."},
		{ID: "audit", Title: "Audit & Settings", Path: "/audit", Category: "governance", Description: "Tamper-evident hash chain, anchors, and S18 controls."},
	}
}

func (h *host) RegisterPanel(panel uiseam.Panel) cordis.Disposer {
	h.mu.Lock()
	h.panels = append(h.panels, panel)
	h.mu.Unlock()
	h.ctx.Emit(uiseam.EventPanel, panel)
	return func() {
		h.mu.Lock()
		defer h.mu.Unlock()
		for i, p := range h.panels {
			if p.ID == panel.ID {
				h.panels = append(h.panels[:i], h.panels[i+1:]...)
				break
			}
		}
	}
}

func (h *host) Panels() []uiseam.Panel {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]uiseam.Panel, len(h.panels))
	copy(out, h.panels)
	return out
}

// SanitizeHTML escapes all HTML/script metacharacters so untrusted strings cannot execute in the browser (S18).
func (h *host) SanitizeHTML(raw string) string {
	escaped := html.EscapeString(raw)
	escaped = strings.ReplaceAll(escaped, "javascript:", "")
	return escaped
}

func (h *host) signCard(card uiseam.ActionCard) string {
	mac := hmac.New(sha256.New, h.hmacKey)
	mac.Write([]byte(card.ID + "|" + card.Kind + "|" + card.ApprovalID + "|" + card.BoundDigest + "|" + card.BayID))
	return hex.EncodeToString(mac.Sum(nil))
}

func (h *host) IssueActionCard(card uiseam.ActionCard) uiseam.ActionCard {
	card.Title = h.SanitizeHTML(card.Title)
	card.Summary = h.SanitizeHTML(card.Summary)
	card.DaemonIssued = true
	card.Signature = h.signCard(card)
	return card
}

func (h *host) VerifyActionCard(card uiseam.ActionCard) bool {
	if !card.DaemonIssued || card.Signature == "" {
		return false
	}
	expected := h.signCard(card)
	return subtle.ConstantTimeCompare([]byte(card.Signature), []byte(expected)) == 1
}

const strictCSP = "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; object-src 'none'; frame-ancestors 'none'; base-uri 'self'"

func setSecurityHeaders(w http.ResponseWriter) {
	w.Header().Set("Content-Security-Policy", strictCSP)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "no-referrer")
}

func isLoopbackHost(host string) bool {
	h := host
	if strings.Contains(h, ":") {
		if parsed, _, err := net.SplitHostPort(h); err == nil {
			h = parsed
		}
	}
	h = strings.Trim(h, "[]")
	if h == "" || h == "localhost" || h == "127.0.0.1" || h == "::1" {
		return true
	}
	if ip := net.ParseIP(h); ip != nil && ip.IsLoopback() {
		return true
	}
	return false
}

func (h *host) checkHostAndOrigin(r *http.Request) bool {
	h.mu.RLock()
	allowed := h.allowedHost
	h.mu.RUnlock()

	hostAllowed := func(host string) bool {
		if host == "" {
			return true
		}
		if isLoopbackHost(host) {
			return true
		}
		if allowed != "" && strings.EqualFold(host, allowed) {
			return true
		}
		return false
	}

	if r.Host != "" && !hostAllowed(r.Host) {
		return false
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !hostAllowed(u.Host) {
			return false
		}
	}
	return true
}

func extractBearer(r *http.Request) string {
	authz := r.Header.Get("Authorization")
	if strings.HasPrefix(authz, "Bearer ") {
		return strings.TrimSpace(strings.TrimPrefix(authz, "Bearer "))
	}
	if c, err := r.Cookie("faktri_session"); err == nil {
		return c.Value
	}
	return ""
}

func (h *host) Handler() http.Handler {
	fileServer := http.FileServer(http.FS(h.distFS))
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		setSecurityHeaders(w)

		// S18: Host and Origin check on every request (403 on foreign Host/Origin).
		if !h.checkHostAndOrigin(r) {
			http.Error(w, "S18: foreign Host or Origin rejected", http.StatusForbidden)
			return
		}

		if strings.HasPrefix(r.URL.Path, "/api/ui/") {
			h.handleAPI(w, r)
			return
		}

		// SPA static asset serving with index.html fallback for client-side view routes.
		reqPath := strings.TrimPrefix(r.URL.Path, "/")
		if reqPath == "" {
			reqPath = "index.html"
		}
		if _, err := fs.Stat(h.distFS, reqPath); err != nil {
			// Fallback to SPA index.html for any of the 12 client-side routes.
			raw, err := fs.ReadFile(h.distFS, "index.html")
			if err != nil {
				http.Error(w, "embedded web UI missing", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write(raw)
			return
		}
		fileServer.ServeHTTP(w, r)
	})
}

func (h *host) handleAPI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path == "/api/ui/login" {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		var req struct {
			Username string `json:"username"`
			Password string `json:"password"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)
			return
		}
		token, sess, err := h.auth.Login(req.Username)
		if err != nil {
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}
		csrfBytes := make([]byte, 16)
		_, _ = rand.Read(csrfBytes)
		csrfToken := hex.EncodeToString(csrfBytes)
		h.mu.Lock()
		h.csrfTokens[token] = csrfToken
		h.mu.Unlock()

		http.SetCookie(w, &http.Cookie{
			Name:     "faktri_session",
			Value:    token,
			Path:     "/",
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"token":      token,
			"csrf_token": csrfToken,
			"user_id":    sess.PrincipalID,
		})
		return
	}

	// S18: Mandatory authentication for all non-login API routes (401 Unauthorized).
	token := extractBearer(r)
	if token == "" {
		http.Error(w, "S18: authentication required", http.StatusUnauthorized)
		return
	}
	sess, err := h.auth.VerifyToken(token)
	if err != nil {
		http.Error(w, "S18: invalid or expired session", http.StatusUnauthorized)
		return
	}

	// S18: CSRF verification on all state-mutating endpoints (403 Forbidden).
	if r.Method != http.MethodGet && r.Method != http.MethodHead && r.Method != http.MethodOptions {
		gotCSRF := r.Header.Get("X-Faktri-CSRF")
		h.mu.RLock()
		wantCSRF := h.csrfTokens[token]
		h.mu.RUnlock()
		if wantCSRF == "" || subtle.ConstantTimeCompare([]byte(gotCSRF), []byte(wantCSRF)) != 1 {
			http.Error(w, "S18: missing or invalid CSRF token", http.StatusForbidden)
			return
		}
	}

	switch r.URL.Path {
	case "/api/ui/snapshot":
		h.handleSnapshot(w)
	case "/api/ui/render-preview":
		var req struct {
			Text string `json:"text"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"sanitized": h.SanitizeHTML(req.Text),
		})
	case "/api/ui/action-card":
		h.handleActionCard(w, r, &sess)
	default:
		http.NotFound(w, r)
	}
}

func (h *host) handleSnapshot(w http.ResponseWriter) {
	var bays []map[string]any
	if h.policy != nil {
		if list, err := h.policy.ListBays(); err == nil {
			for _, b := range list {
				bays = append(bays, map[string]any{
					"id":             h.SanitizeHTML(b.ID),
					"name":           h.SanitizeHTML(b.Name),
					"status":         b.Status,
					"trusted_branch": h.SanitizeHTML(b.TrustedBranch),
				})
			}
		}
	}
	var cards []uiseam.ActionCard
	if h.approv != nil {
		if list, err := h.approv.List("", "pending"); err == nil {
			for _, a := range list {
				cards = append(cards, h.IssueActionCard(uiseam.ActionCard{
					ID:          "card_" + a.ID,
					Kind:        a.Kind,
					ApprovalID:  a.ID,
					BoundDigest: a.BoundDigest,
					BayID:       a.BayID,
					Title:       fmt.Sprintf("%s gate on %s", a.Kind, a.BayID),
					Summary:     fmt.Sprintf("Digest %s", a.BoundDigest),
					ExpiresAt:   a.ExpiresAt,
				}))
			}
		}
	}
	var changesets any = []any{}
	if h.changeset != nil {
		if list, err := h.changeset.List(); err == nil {
			changesets = list
		}
	}
	var templates any = []any{}
	if h.templates != nil {
		if list, err := h.templates.List(); err == nil {
			templates = list
		}
	}
	var proposals any = []any{}
	if h.evolve != nil {
		if list, err := h.evolve.List(""); err == nil {
			proposals = list
		}
	}
	auditCount := 0
	if h.audit != nil {
		if res, err := h.audit.Verify(); err == nil {
			auditCount = res.EventsChecked
		}
	}
	h.mu.RLock()
	evs := append([]uiEvent(nil), h.events...)
	h.mu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{
		"profile":     "full",
		"panels":      h.Panels(),
		"bays":        bays,
		"approvals":   cards,
		"changesets":  changesets,
		"templates":   templates,
		"proposals":   proposals,
		"audit_count": auditCount,
		"events":      evs,
	})
}

func (h *host) handleActionCard(w http.ResponseWriter, r *http.Request, sess *authseam.Session) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Card         *uiseam.ActionCard `json:"card,omitempty"`
		ApprovalID   string             `json:"approval_id"`
		BoundDigest  string             `json:"bound_digest"`
		Approve      bool               `json:"approve"`
		Note         string             `json:"note"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, "invalid json", http.StatusBadRequest)
		return
	}
	// S18: Reject forged / non-daemon Action Cards!
	if req.Card != nil && !h.VerifyActionCard(*req.Card) {
		http.Error(w, "S18: non-daemon or forged Action Card rejected", http.StatusForbidden)
		return
	}
	if h.approv == nil {
		http.Error(w, "approval service unavailable", http.StatusServiceUnavailable)
		return
	}
	res, err := h.approv.Decide(req.ApprovalID, req.BoundDigest, sess.PrincipalID, req.Approve, req.Note)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(res)
}

// Serve binds the embedded Web UI HTTP(S) listener, refusing non-loopback addresses without TLS 1.3 (S18, AC-8.7).
func (h *host) Serve(opts uiseam.ServeOptions) (*http.Server, string, error) {
	addr := opts.ListenAddr
	if addr == "" {
		addr = "127.0.0.1:0"
	}
	bindHost, _, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, "", fmt.Errorf("invalid listen address %q: %w", addr, err)
	}
	useTLS := opts.TLSCertPath != "" || opts.TLSKeyPath != ""
	if !isLoopbackHost(bindHost) {
		if opts.TLSCertPath == "" || opts.TLSKeyPath == "" {
			return nil, "", exitcode.Wrap(exitcode.Auth, fmt.Errorf("S18: refusing to bind Web UI on non-loopback address %q without TLS 1.3 (--tls-cert and --tls-key required)", addr))
		}
		useTLS = true
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return nil, "", err
	}
	actualAddr := ln.Addr().String()
	h.mu.Lock()
	h.allowedHost = actualAddr
	h.mu.Unlock()

	srv := &http.Server{
		Handler:           h.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	scheme := "http"
	if useTLS {
		cert, err := tls.LoadX509KeyPair(opts.TLSCertPath, opts.TLSKeyPath)
		if err != nil {
			_ = ln.Close()
			return nil, "", fmt.Errorf("load Web UI TLS certificate: %w", err)
		}
		srv.TLSConfig = &tls.Config{
			MinVersion:   tls.VersionTLS13,
			Certificates: []tls.Certificate{cert},
		}
		ln = tls.NewListener(ln, srv.TLSConfig)
		scheme = "https"
	}

	h.mu.Lock()
	h.servers = append(h.servers, srv)
	h.mu.Unlock()

	go func() {
		_ = srv.Serve(ln)
	}()
	return srv, fmt.Sprintf("%s://%s", scheme, actualAddr), nil
}
