// Package registry implements the contract.registry Cordis plugin.
package registry

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

// Plugin provides contract.registry.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "contract/registry" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(cseam.ServiceKey, &reg{adapters: map[string]cseam.Adapter{}})
	return err
}

type reg struct {
	mu       sync.RWMutex
	adapters map[string]cseam.Adapter
}

func (r *reg) Register(adapter cseam.Adapter) cordis.Disposer {
	kind := adapter.Kind()
	r.mu.Lock()
	r.adapters[kind] = adapter
	r.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			r.mu.Lock()
			if cur, ok := r.adapters[kind]; ok && cur == adapter {
				delete(r.adapters, kind)
			}
			r.mu.Unlock()
		})
	}
}

func (r *reg) Get(kind string) (cseam.Adapter, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	a, ok := r.adapters[kind]
	return a, ok
}

func (r *reg) Kinds() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, 0, len(r.adapters))
	for k := range r.adapters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (r *reg) CheckConsumer(provider *mseam.Manifest, dep mseam.Dependency, dependentID, event string) []cseam.Change {
	var breaking []cseam.Change
	out, ok := provider.Outputs[event]
	if !ok || out.Schema == nil {
		return nil
	}
	props, _ := out.Schema["properties"].(map[string]any)
	if props == nil {
		return nil
	}

	if schemaMap, ok := dep.EffectiveInputSchema(event).(map[string]any); ok {
		if reqRaw, ok := schemaMap["required"].([]any); ok {
			for _, rv := range reqRaw {
				field, ok := rv.(string)
				if !ok || field == "" {
					continue
				}
				if _, exists := props[field]; !exists {
					breaking = append(breaking, cseam.Change{
						Kind:     "consumer_missing_field",
						Severity: "breaking",
						Location: fmt.Sprintf("%s.deps.%s.%s", dependentID, dep.Alias, field),
						Message:  fmt.Sprintf("dependent %s requires %q, which is missing from %s outputs.%s.schema", dependentID, field, provider.Bay.ID, event),
					})
				}
			}
		}
		if cProps, ok := schemaMap["properties"].(map[string]any); ok {
			for field, cDefRaw := range cProps {
				pDefRaw, exists := props[field]
				if !exists {
					continue
				}
				cDef, _ := cDefRaw.(map[string]any)
				pDef, _ := pDefRaw.(map[string]any)
				cType, _ := cDef["type"].(string)
				pType, _ := pDef["type"].(string)
				if cType != "" && pType != "" && cType != pType {
					breaking = append(breaking, cseam.Change{
						Kind:     "consumer_type_mismatch",
						Severity: "breaking",
						Location: fmt.Sprintf("%s.deps.%s.%s", dependentID, dep.Alias, field),
						Message:  fmt.Sprintf("provider emits %q as %s, dependent expects %s", field, pType, cType),
					})
				}
			}
		}
	}

	for target, expr := range dep.EffectiveMap(event) {
		trimmed := strings.TrimSpace(expr)
		if !strings.HasPrefix(trimmed, "$.payload.") {
			continue
		}
		field := strings.TrimPrefix(trimmed, "$.payload.")
		if idx := strings.IndexByte(field, '.'); idx >= 0 {
			field = field[:idx]
		}
		if field == "" {
			continue
		}
		if _, exists := props[field]; !exists {
			breaking = append(breaking, cseam.Change{
				Kind:     "consumer_map_missing_field",
				Severity: "breaking",
				Location: fmt.Sprintf("%s.deps.%s.map.%s", dependentID, dep.Alias, target),
				Message:  fmt.Sprintf("dependent map references %q, which is missing from %s outputs.%s.schema", trimmed, provider.Bay.ID, event),
			})
		}
	}

	sort.Slice(breaking, func(i, j int) bool {
		if breaking[i].Location != breaking[j].Location {
			return breaking[i].Location < breaking[j].Location
		}
		return breaking[i].Kind < breaking[j].Kind
	})
	return breaking
}
