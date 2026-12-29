// Package ratelimitguard implements the Sealed ratelimit.guard Cordis plugin (S19, AC-7.10, AC-7.13).
// Attaches with Prepend: true on BOTH api/request and federation/inbound.
package ratelimitguard

import (
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	ipcseam "github.com/pvkarthikk/FaktriOS/internal/seams/ipc"
	rlseam "github.com/pvkarthikk/FaktriOS/internal/seams/ratelimit"
)

// Plugin is Sealed and prepends rate-limit, size-cap (413), and cascade-depth guards onto API & federation events.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "ratelimit/guard" }
func (plugin) Sealed() bool { return true }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(auditseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	g := &guard{
		audit:           aud,
		maxPerWindow:    120,
		window:          time.Minute,
		maxBytes:        1 << 20, // 1 MiB
		maxCascadeDepth: 5,
		buckets:         map[string][]time.Time{},
	}
	if _, err := ctx.Provide(rlseam.ServiceKey, g); err != nil {
		return err
	}

	// Prepend onto local API waterfall.
	if _, err := ctx.Waterfall(ipcseam.EventAPIRequest, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		rc := payload.(*ipcseam.RequestContext)
		if rc.Request != nil && rc.Request.ContentLength > int64(g.maxBytes) {
			rc.Handled = true
			http.Error(rc.Response, "S19: payload too large (413)", http.StatusRequestEntityTooLarge)
			return rc, nil
		}
		if !g.Allow("api:local") {
			rc.Handled = true
			http.Error(rc.Response, "S19: rate limit exceeded (429)", http.StatusTooManyRequests)
			return rc, nil
		}
		return next(rc)
	}, cordis.ListenerOptions{Prepend: true}); err != nil {
		return err
	}

	// Prepend onto federation inbound waterfall (AC-7.13).
	_, err := ctx.Waterfall(fedseam.EventInbound, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		ic := payload.(*fedseam.InboundContext)
		if err := g.CheckSize(ic.BodyBytes); err != nil {
			ic.StatusCode = http.StatusRequestEntityTooLarge
			ic.ErrorMessage = err.Error()
			return ic, err
		}
		if err := g.CheckDepth(ic.CascadeDepth); err != nil {
			ic.StatusCode = http.StatusUnprocessableEntity
			ic.ErrorMessage = err.Error()
			return ic, err
		}
		bucket := "fed:" + ic.PeerID
		if !g.Allow(bucket) {
			ic.StatusCode = http.StatusTooManyRequests
			ic.ErrorMessage = "S19: federation rate limit exceeded (429)"
			_, _ = g.audit.Append("svc_federation", "service", "ratelimit_429", ic.PeerID, nil)
			return ic, fmt.Errorf("%s", ic.ErrorMessage)
		}
		return next(ic)
	}, cordis.ListenerOptions{Prepend: true})
	return err
}

type guard struct {
	audit           auditseam.Service
	mu              sync.Mutex
	maxPerWindow    int
	window          time.Duration
	maxBytes        int
	maxCascadeDepth int
	buckets         map[string][]time.Time
}

func (g *guard) Configure(maxPerWindow, maxBytes, maxCascadeDepth int) {
	g.mu.Lock()
	if maxPerWindow > 0 {
		g.maxPerWindow = maxPerWindow
	}
	if maxBytes > 0 {
		g.maxBytes = maxBytes
	}
	if maxCascadeDepth > 0 {
		g.maxCascadeDepth = maxCascadeDepth
	}
	g.mu.Unlock()
}

func (g *guard) Reset() {
	g.mu.Lock()
	g.buckets = map[string][]time.Time{}
	g.mu.Unlock()
}

func (g *guard) Allow(bucket string) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	now := time.Now()
	cutoff := now.Add(-g.window)
	prev := g.buckets[bucket]
	kept := prev[:0]
	for _, ts := range prev {
		if ts.After(cutoff) {
			kept = append(kept, ts)
		}
	}
	if len(kept) >= g.maxPerWindow {
		g.buckets[bucket] = kept
		return false
	}
	g.buckets[bucket] = append(kept, now)
	return true
}

func (g *guard) CheckSize(bytes int) error {
	g.mu.Lock()
	maxB := g.maxBytes
	g.mu.Unlock()
	if bytes > maxB {
		return fmt.Errorf("S19: payload %d bytes exceeds limit %d (413)", bytes, maxB)
	}
	return nil
}

func (g *guard) CheckDepth(depth int) error {
	g.mu.Lock()
	maxD := g.maxCascadeDepth
	g.mu.Unlock()
	if depth > maxD {
		return fmt.Errorf("S19: cascade_depth %d exceeds max_cascade_depth %d", depth, maxD)
	}
	return nil
}
