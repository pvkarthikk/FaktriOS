// Package watcherreg implements watcher.registry and real git/github/registry external watchers (G4, K10, AC-4.16).
package watcherreg

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	wseam "github.com/pvkarthikk/FaktriOS/internal/seams/watcher"
)

// Plugin provides watcher.registry and mounts the default git watcher.
var Plugin cordis.Plugin = plugin{}

// GitHubPlugin mounts the "github" external release watcher with a clean Effect-managed poller loop (AC-4.16, K10).
var GitHubPlugin cordis.Plugin = ghPlugin{}

// RegistryPlugin mounts the "registry" (npm/PyPI/crates.io/Go) package watcher (K10).
var RegistryPlugin cordis.Plugin = regPlugin{}

type plugin struct{}

func (plugin) Name() string { return "watcher/registry" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(hoseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	reg := &registry{
		store:    st,
		handoffs: hb,
		watchers: map[string]wseam.Watcher{},
	}
	if _, err := ctx.Provide(wseam.ServiceKey, reg); err != nil {
		return err
	}
	ctx.Effect(reg.Register(gitTagWatcher{}))
	return nil
}

type registry struct {
	store    storeseam.Store
	handoffs hoseam.Bus
	mu       sync.RWMutex
	watchers map[string]wseam.Watcher
}

func (r *registry) Register(w wseam.Watcher) cordis.Disposer {
	src := w.Source()
	r.mu.Lock()
	r.watchers[src] = w
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.watchers, src)
			r.mu.Unlock()
		})
	}
}

func (r *registry) Sources() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.watchers))
	for k := range r.watchers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *registry) PollOnce(source, ref, targetBay string) (string, bool, error) {
	r.mu.RLock()
	w, ok := r.watchers[source]
	r.mu.RUnlock()
	if !ok {
		return "", false, fmt.Errorf("unknown watcher source %q", source)
	}
	db, err := r.store.DB()
	if err != nil {
		return "", false, err
	}
	var lastVer string
	err = db.QueryRow(`SELECT last_version FROM external_watch_state WHERE source = ? AND ref = ? AND target_bay_id = ?`,
		source, ref, targetBay).Scan(&lastVer)
	if err != nil && err != sql.ErrNoRows {
		return "", false, err
	}

	obs, err := w.Poll(ref, lastVer)
	if err != nil || obs == nil || obs.Version == "" || obs.Version == lastVer {
		return "", false, err
	}

	// G4: Synthesize a tainted external handoff envelope!
	payload := obs.Payload
	if payload == nil {
		payload = map[string]any{}
	}
	payload["version"] = obs.Version
	payload["external_source"] = source
	payload["external_ref"] = ref

	env, _, err := r.handoffs.Emit(hoseam.EmitRequest{
		BayID:       sanitizeID(targetBay),
		Event:       "release",
		ReleaseTag:  obs.Version,
		External:    true,
		Tainted:     true,
		TriggerType: "external-watch",
		Payload:     payload,
	})
	if err != nil {
		return "", false, err
	}
	_, _ = db.Exec(`INSERT INTO external_watch_state (source, ref, target_bay_id, last_version, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(source, ref, target_bay_id) DO UPDATE SET last_version=excluded.last_version, updated_at=excluded.updated_at`,
		source, ref, targetBay, obs.Version, time.Now().UTC().Format(time.RFC3339))
	return env.HandoffID, true, nil
}

func (r *registry) pollTrackedSource(source string) {
	db, err := r.store.DB()
	if err != nil {
		return
	}
	rows, err := db.Query(`SELECT ref, target_bay_id FROM external_watch_state WHERE source = ?`, source)
	if err != nil {
		return
	}
	type target struct{ ref, bay string }
	var targets []target
	for rows.Next() {
		var t target
		if rows.Scan(&t.ref, &t.bay) == nil {
			targets = append(targets, t)
		}
	}
	_ = rows.Close()
	for _, t := range targets {
		_, _, _ = r.PollOnce(source, t.ref, t.bay)
	}
}

func sanitizeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 {
		return "ext-upstream"
	}
	return s
}

// gitTagWatcher reads the latest git tag from a local repo path or remote git URL (via git ls-remote).
type gitTagWatcher struct{}

func (gitTagWatcher) Source() string { return "git" }
func (gitTagWatcher) Poll(ref, lastVersion string) (*wseam.Observation, error) {
	if strings.HasPrefix(ref, "tag:") {
		ver := strings.TrimPrefix(ref, "tag:")
		if ver == lastVersion {
			return nil, nil
		}
		return &wseam.Observation{Source: "git", Ref: ref, Version: ver}, nil
	}
	cmd := exec.Command("git", "-C", ref, "tag", "--sort=-v:refname")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) == 0 || lines[0] == "" || lines[0] == lastVersion {
		return nil, nil
	}
	return &wseam.Observation{Source: "git", Ref: ref, Version: lines[0]}, nil
}

type ghPlugin struct{}

func (ghPlugin) Name() string { return "watcher/github" }
func (ghPlugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(wseam.ServiceKey)}
}

func (ghPlugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[wseam.Registry](ctx, wseam.ServiceKey)
	if err != nil {
		return err
	}
	pollCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(30 * time.Minute)
		defer t.Stop()
		for {
			select {
			case <-pollCtx.Done():
				return
			case <-t.C:
				if r, ok := reg.(*registry); ok {
					r.pollTrackedSource("github")
				}
			}
		}
	}()
	unreg := reg.Register(githubReleaseWatcher{})
	ctx.Effect(func() {
		unreg()
		cancel()
		<-done
	})
	return nil
}

type regPlugin struct{}

func (regPlugin) Name() string { return "watcher/registry-pkg" }
func (regPlugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(wseam.ServiceKey)}
}

func (regPlugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[wseam.Registry](ctx, wseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(packageRegistryWatcher{}))
	return nil
}

func httpGetJSON(endpoint string, headers map[string]string, dst any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "FaktriOS/1.3")
	req.Header.Set("Accept", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if resp.StatusCode >= 300 {
		return fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, endpoint, strings.TrimSpace(string(raw)))
	}
	return json.Unmarshal(raw, dst)
}

// githubReleaseWatcher calls the real GitHub Releases API (GET /repos/{owner}/{repo}/releases/latest) (K10).
type githubReleaseWatcher struct{}

func (githubReleaseWatcher) Source() string { return "github" }
func (githubReleaseWatcher) Poll(ref, lastVersion string) (*wseam.Observation, error) {
	ownerRepo := strings.Trim(strings.TrimSpace(ref), "/")
	if !strings.Contains(ownerRepo, "/") {
		return nil, fmt.Errorf("K10: github watcher ref %q must be owner/repo", ref)
	}
	apiBase := strings.TrimRight(strings.TrimSpace(os.Getenv("FAKTRI_GITHUB_API_URL")), "/")
	if apiBase == "" {
		apiBase = "https://api.github.com"
	}
	headers := map[string]string{"Accept": "application/vnd.github+json"}
	if tok := strings.TrimSpace(os.Getenv("GH_TOKEN")); tok != "" {
		headers["Authorization"] = "Bearer " + tok
	} else if tok := strings.TrimSpace(os.Getenv("GITHUB_TOKEN")); tok != "" {
		headers["Authorization"] = "Bearer " + tok
	}
	var rel struct {
		TagName     string `json:"tag_name"`
		HTMLURL     string `json:"html_url"`
		Body        string `json:"body"`
		PublishedAt string `json:"published_at"`
	}
	if err := httpGetJSON(fmt.Sprintf("%s/repos/%s/releases/latest", apiBase, ownerRepo), headers, &rel); err != nil {
		return nil, fmt.Errorf("K10: GitHub release poll failed: %w", err)
	}
	if rel.TagName == "" || rel.TagName == lastVersion {
		return nil, nil
	}
	return &wseam.Observation{
		Source:  "github",
		Ref:     ownerRepo,
		Version: rel.TagName,
		Payload: map[string]any{
			"html_url":     rel.HTMLURL,
			"published_at": rel.PublishedAt,
			"notes":        rel.Body,
		},
	}, nil
}

// packageRegistryWatcher polls real npm, PyPI, crates.io, and Go module proxy endpoints (K10).
// Ref format: "npm:<pkg>", "pypi:<pkg>", "crates:<pkg>", "go:<module>", or bare "<pkg>" (defaults to npm).
type packageRegistryWatcher struct{}

func (packageRegistryWatcher) Source() string { return "registry" }
func (packageRegistryWatcher) Poll(ref, lastVersion string) (*wseam.Observation, error) {
	ref = strings.TrimSpace(ref)
	eco := "npm"
	pkg := ref
	if idx := strings.Index(ref, ":"); idx > 0 {
		eco = strings.ToLower(ref[:idx])
		pkg = strings.TrimSpace(ref[idx+1:])
	}
	if pkg == "" {
		return nil, fmt.Errorf("K10: empty package name in ref %q", ref)
	}

	var version string
	var meta map[string]any
	switch eco {
	case "npm":
		base := strings.TrimRight(strings.TrimSpace(os.Getenv("FAKTRI_NPM_REGISTRY_URL")), "/")
		if base == "" {
			base = "https://registry.npmjs.org"
		}
		var doc struct {
			Version     string `json:"version"`
			Description string `json:"description"`
		}
		if err := httpGetJSON(fmt.Sprintf("%s/%s/latest", base, pkg), nil, &doc); err != nil {
			return nil, fmt.Errorf("K10: npm poll %q failed: %w", pkg, err)
		}
		version = doc.Version
		meta = map[string]any{"ecosystem": "npm", "description": doc.Description}

	case "pypi":
		base := strings.TrimRight(strings.TrimSpace(os.Getenv("FAKTRI_PYPI_URL")), "/")
		if base == "" {
			base = "https://pypi.org"
		}
		var doc struct {
			Info struct {
				Version string `json:"version"`
				Summary string `json:"summary"`
			} `json:"info"`
		}
		if err := httpGetJSON(fmt.Sprintf("%s/pypi/%s/json", base, pkg), nil, &doc); err != nil {
			return nil, fmt.Errorf("K10: pypi poll %q failed: %w", pkg, err)
		}
		version = doc.Info.Version
		meta = map[string]any{"ecosystem": "pypi", "summary": doc.Info.Summary}

	case "crates", "cargo":
		base := strings.TrimRight(strings.TrimSpace(os.Getenv("FAKTRI_CRATES_URL")), "/")
		if base == "" {
			base = "https://crates.io"
		}
		var doc struct {
			Crate struct {
				MaxStableVersion string `json:"max_stable_version"`
				NewestVersion    string `json:"newest_version"`
			} `json:"crate"`
		}
		if err := httpGetJSON(fmt.Sprintf("%s/api/v1/crates/%s", base, pkg), nil, &doc); err != nil {
			return nil, fmt.Errorf("K10: crates.io poll %q failed: %w", pkg, err)
		}
		version = doc.Crate.MaxStableVersion
		if version == "" {
			version = doc.Crate.NewestVersion
		}
		meta = map[string]any{"ecosystem": "crates"}

	case "go", "gomod":
		base := strings.TrimRight(strings.TrimSpace(os.Getenv("FAKTRI_GOPROXY_URL")), "/")
		if base == "" {
			base = "https://proxy.golang.org"
		}
		var doc struct {
			Version string `json:"Version"`
			Time    string `json:"Time"`
		}
		if err := httpGetJSON(fmt.Sprintf("%s/%s/@latest", base, pkg), nil, &doc); err != nil {
			return nil, fmt.Errorf("K10: Go proxy poll %q failed: %w", pkg, err)
		}
		version = doc.Version
		meta = map[string]any{"ecosystem": "go", "time": doc.Time}

	default:
		return nil, fmt.Errorf("K10: unsupported registry ecosystem %q (use npm:, pypi:, crates:, or go:)", eco)
	}

	if version == "" || version == lastVersion {
		return nil, nil
	}
	return &wseam.Observation{
		Source:  "registry",
		Ref:     ref,
		Version: version,
		Payload: meta,
	}, nil
}
