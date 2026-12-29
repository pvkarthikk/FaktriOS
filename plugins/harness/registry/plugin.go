// Package harnessreg implements the harness.registry Cordis plugin.
package harnessreg

import (
	"sort"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
)

// Plugin provides harness.registry so harness plugins can register dynamically with LIFO cleanup.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "harness/registry" }
func (plugin) Inject() []cordis.Dependency { return nil }

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(hseam.ServiceKey, &registry{
		adapters: map[string]hseam.Adapter{},
	})
	return err
}

type registry struct {
	mu       sync.RWMutex
	adapters map[string]hseam.Adapter
}

func (r *registry) Register(a hseam.Adapter) cordis.Disposer {
	typ := a.Type()
	r.mu.Lock()
	r.adapters[typ] = a
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			delete(r.adapters, typ)
			r.mu.Unlock()
		})
	}
}

func (r *registry) Get(typ string) (hseam.Adapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[typ]
	return a, ok
}

func (r *registry) Types() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.adapters))
	for k := range r.adapters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
