// Package registry implements the contract.registry Cordis plugin.
package registry

import (
	"fmt"
	"sort"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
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
	baseLoc := fmt.Sprintf("%s.deps.%s", dependentID, dep.Alias)

	if schemaMap, ok := dep.EffectiveInputSchema(event).(map[string]any); ok && len(schemaMap) > 0 {
		checkSchemaCompat(&breaking, provider.Bay.ID, dependentID, event, baseLoc, out.Schema, schemaMap)
	}

	for target, expr := range dep.EffectiveMap(event) {
		trimmed := strings.TrimSpace(expr)
		if !strings.HasPrefix(trimmed, "$.payload.") && !strings.HasPrefix(trimmed, "$.") {
			continue
		}
		if hoseam.IsEnvelopeMetadataPath(trimmed) {
			continue
		}
		path := strings.TrimPrefix(trimmed, "$.payload.")
		path = strings.TrimPrefix(path, "$.")
		if path == "" {
			continue
		}
		if !schemaHasNestedPath(out.Schema, path) {
			breaking = append(breaking, cseam.Change{
				Kind:     "consumer_map_missing_field",
				Severity: "breaking",
				Location: fmt.Sprintf("%s.map.%s", baseLoc, target),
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

func checkSchemaCompat(out *[]cseam.Change, providerID, dependentID, event, loc string, pSchema, cSchema map[string]any) {
	if pSchema == nil || cSchema == nil {
		return
	}
	pType, _ := pSchema["type"].(string)
	cType, _ := cSchema["type"].(string)
	if cType != "" && pType != "" && cType != pType {
		// Note: JSON Schema integer is a subtype of number.
		if !(cType == "number" && pType == "integer") {
			*out = append(*out, cseam.Change{
				Kind:     "consumer_type_mismatch",
				Severity: "breaking",
				Location: loc,
				Message:  fmt.Sprintf("provider %s emits %s, dependent %s expects %s", providerID, pType, dependentID, cType),
			})
			return
		}
	}

	// Widened enum check: if consumer constrains values via enum, provider must be a subset!
	if cEnum, hasCEnum := cSchema["enum"].([]any); hasCEnum {
		allowed := map[string]bool{}
		for _, v := range cEnum {
			allowed[fmt.Sprintf("%T:%v", v, v)] = true
		}
		if pConst, hasConst := pSchema["const"]; hasConst {
			if !allowed[fmt.Sprintf("%T:%v", pConst, pConst)] {
				*out = append(*out, cseam.Change{
					Kind:     "consumer_enum_widened",
					Severity: "breaking",
					Location: loc,
					Message:  fmt.Sprintf("provider %s const %v is not allowed by consumer %s enum", providerID, pConst, dependentID),
				})
			}
		} else if pEnum, hasPEnum := pSchema["enum"].([]any); hasPEnum {
			for _, pv := range pEnum {
				if !allowed[fmt.Sprintf("%T:%v", pv, pv)] {
					*out = append(*out, cseam.Change{
						Kind:     "consumer_enum_widened",
						Severity: "breaking",
						Location: loc,
						Message:  fmt.Sprintf("provider %s enum value %v widens consumer %s enum", providerID, pv, dependentID),
					})
				}
			}
		} else {
			*out = append(*out, cseam.Change{
				Kind:     "consumer_enum_widened",
				Severity: "breaking",
				Location: loc,
				Message:  fmt.Sprintf("provider %s does not constrain field to consumer %s enum values", providerID, dependentID),
			})
		}
	}

	pProps, _ := pSchema["properties"].(map[string]any)
	cProps, _ := cSchema["properties"].(map[string]any)

	// Required field checks: missing OR present in properties but optional in provider.
	pReq := map[string]bool{}
	hasPReq := false
	if reqRaw, ok := pSchema["required"].([]any); ok {
		hasPReq = true
		for _, rv := range reqRaw {
			if f, ok := rv.(string); ok {
				pReq[f] = true
			}
		}
	}
	if reqRaw, ok := cSchema["required"].([]any); ok {
		for _, rv := range reqRaw {
			field, ok := rv.(string)
			if !ok || field == "" {
				continue
			}
			if _, exists := pProps[field]; !exists {
				*out = append(*out, cseam.Change{
					Kind:     "consumer_missing_field",
					Severity: "breaking",
					Location: loc + "." + field,
					Message:  fmt.Sprintf("dependent %s requires %q, which is missing from %s outputs.%s.schema", dependentID, field, providerID, event),
				})
				continue
			}
			if hasPReq && !pReq[field] {
				*out = append(*out, cseam.Change{
					Kind:     "consumer_required_field_optional",
					Severity: "breaking",
					Location: loc + "." + field,
					Message:  fmt.Sprintf("dependent %s requires %q, but %s outputs.%s.schema does not mark it required", dependentID, field, providerID, event),
				})
			}
		}
	}

	// Closed schema check: additionalProperties: false rejects any provider property unknown to consumer.
	if ap, ok := cSchema["additionalProperties"].(bool); ok && !ap && pProps != nil {
		for pField := range pProps {
			if _, known := cProps[pField]; !known {
				*out = append(*out, cseam.Change{
					Kind:     "consumer_closed_schema_extra_property",
					Severity: "breaking",
					Location: loc + "." + pField,
					Message:  fmt.Sprintf("provider %s emits %q, rejected by closed consumer schema (additionalProperties: false) on %s", providerID, pField, dependentID),
				})
			}
		}
	}

	// Recurse into overlapping object properties.
	for field, cDefRaw := range cProps {
		pDefRaw, exists := pProps[field]
		if !exists {
			continue
		}
		cDef, _ := cDefRaw.(map[string]any)
		pDef, _ := pDefRaw.(map[string]any)
		checkSchemaCompat(out, providerID, dependentID, event, loc+"."+field, pDef, cDef)
	}

	// Recurse into array items.
	if cItems, ok := cSchema["items"].(map[string]any); ok {
		if pItems, ok := pSchema["items"].(map[string]any); ok {
			checkSchemaCompat(out, providerID, dependentID, event, loc+"[]", pItems, cItems)
		}
	}
}

func schemaHasNestedPath(schema map[string]any, dotted string) bool {
	cur := schema
	segs := strings.Split(dotted, ".")
	for i, seg := range segs {
		seg = strings.TrimSpace(seg)
		if idx := strings.IndexByte(seg, '['); idx >= 0 {
			seg = seg[:idx]
		}
		if seg == "" {
			continue
		}
		props, ok := cur["properties"].(map[string]any)
		if !ok {
			return false
		}
		nextRaw, exists := props[seg]
		if !exists {
			return false
		}
		if i == len(segs)-1 {
			return true
		}
		nextMap, ok := nextRaw.(map[string]any)
		if !ok {
			return false
		}
		// Unwrap array items if traversing through an array property.
		if items, ok := nextMap["items"].(map[string]any); ok && nextMap["properties"] == nil {
			nextMap = items
		}
		cur = nextMap
	}
	return false
}
