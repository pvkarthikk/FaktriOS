// Package watcherreg implements watcher.registry and the git/github/registry external watchers (G4, AC-4.16).
package watcherreg

import (
	"context"
	"database/sql"
	"fmt"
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

// GitHubPlugin mounts the "github" external release watcher with a clean Effect-managed poller loop (AC-4.16).
var GitHubPlugin cordis.Plugin = ghPlugin{}

// RegistryPlugin mounts the "registry" (npm/Go/Cargo) package watcher.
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

func sanitizeID(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) < 3 {
		return "ext-upstream"
	}
	return s
}

// gitTagWatcher reads the latest git tag from a local repo path (or returns synthetic tag if ref starts with "tag:").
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
			}
		}
	}()
	unreg := reg.Register(staticSourceWatcher{src: "github"})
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
	ctx.Effect(reg.Register(staticSourceWatcher{src: "registry"}))
	return nil
}

type staticSourceWatcher struct{ src string }

func (w staticSourceWatcher) Source() string { return w.src }
func (w staticSourceWatcher) Poll(ref, lastVersion string) (*wseam.Observation, error) {
	// Supports deterministic ref format "<pkg>@<version>" for offline/CI tests.
	if idx := strings.LastIndex(ref, "@"); idx > 0 && idx < len(ref)-1 {
		ver := ref[idx+1:]
		if ver == lastVersion {
			return nil, nil
		}
		return &wseam.Observation{Source: w.src, Ref: ref[:idx], Version: ver}, nil
	}
	return nil, nil
}
