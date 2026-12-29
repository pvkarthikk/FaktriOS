package openapi

import (
	"fmt"
	"sort"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/manifest"
)

// CheckConsumerCompatibility checks that a dependent bay's input_schema required
// fields and `map` (`$.payload.<field>`) expressions exist in the provider's
// outputs.<event>.schema.
func CheckConsumerCompatibility(provider *manifest.Manifest, dep manifest.Dependency, dependentID, event string) []Change {
	var breaking []Change
	out, ok := provider.Outputs[event]
	if !ok || out.Schema == nil {
		return nil
	}

	props, _ := out.Schema["properties"].(map[string]any)
	if props == nil {
		return nil
	}

	// Check input_schema required properties (inline object only; preset URIs skipped in Phase 1).
	if schemaMap, ok := dep.EffectiveInputSchema(event).(map[string]any); ok {
		if reqRaw, ok := schemaMap["required"].([]any); ok {
			for _, r := range reqRaw {
				field, ok := r.(string)
				if !ok || field == "" {
					continue
				}
				if _, exists := props[field]; !exists {
					breaking = append(breaking, Change{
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
					breaking = append(breaking, Change{
						Kind:     "consumer_type_mismatch",
						Severity: "breaking",
						Location: fmt.Sprintf("%s.deps.%s.%s", dependentID, dep.Alias, field),
						Message:  fmt.Sprintf("provider emits %q as %s, dependent expects %s", field, pType, cType),
					})
				}
			}
		}
	}

	// Check map expressions referencing $.payload.<field>.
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
			breaking = append(breaking, Change{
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
