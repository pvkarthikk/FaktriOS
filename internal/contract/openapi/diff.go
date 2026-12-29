package openapi

import (
	"fmt"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// Change records a single breaking or additive contract change.
type Change struct {
	Kind     string `json:"kind"`     // e.g. "path_removed", "request_required_added"
	Severity string `json:"severity"` // "breaking" or "additive"
	Location string `json:"location"` // e.g. "GET /v1/orders/{id}"
	Message  string `json:"message"`
}

// DiffReport summarizes compatibility between a base and candidate OpenAPI spec.
type DiffReport struct {
	Compatible bool     `json:"compatible"`
	Breaking   []Change `json:"breaking"`
	Additive   []Change `json:"additive"`
}

// Diff compares base against candidate using the Phase 1 OpenAPI diff subset (P2):
//   - Removed path or HTTP method
//   - Removed parameter; added required parameter; param type change; removed param enum value
//   - Request body: optional->required; removed media type; new required property; property type change; removed enum value
//   - 2xx response: removed status code; removed media type; removed property; required->optional regression; property type change; removed enum value
func Diff(base, candidate *openapi3.T) DiffReport {
	var rep DiffReport
	if base == nil || candidate == nil {
		return rep
	}

	basePaths := map[string]*openapi3.PathItem{}
	if base.Paths != nil {
		basePaths = base.Paths.Map()
	}
	candPaths := map[string]*openapi3.PathItem{}
	if candidate.Paths != nil {
		candPaths = candidate.Paths.Map()
	}

	for path, bItem := range basePaths {
		cItem, ok := candPaths[path]
		if !ok || cItem == nil {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "path_removed",
				Severity: "breaking",
				Location: path,
				Message:  fmt.Sprintf("path %s was removed", path),
			})
			continue
		}
		diffOperations(&rep, path, bItem, cItem)
	}

	for path, cItem := range candPaths {
		if _, ok := basePaths[path]; !ok && cItem != nil {
			rep.Additive = append(rep.Additive, Change{
				Kind:     "path_added",
				Severity: "additive",
				Location: path,
				Message:  fmt.Sprintf("path %s was added", path),
			})
		}
	}

	sortChanges(rep.Breaking)
	sortChanges(rep.Additive)
	rep.Compatible = len(rep.Breaking) == 0
	return rep
}

func diffOperations(rep *DiffReport, path string, baseItem, candItem *openapi3.PathItem) {
	bOps := baseItem.Operations()
	cOps := candItem.Operations()

	for method, bOp := range bOps {
		loc := method + " " + path
		cOp, ok := cOps[method]
		if !ok || cOp == nil {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "operation_removed",
				Severity: "breaking",
				Location: loc,
				Message:  fmt.Sprintf("operation %s was removed", loc),
			})
			continue
		}
		diffParameters(rep, loc, mergeParams(baseItem.Parameters, bOp.Parameters), mergeParams(candItem.Parameters, cOp.Parameters))
		diffRequestBody(rep, loc, bOp.RequestBody, cOp.RequestBody)
		diffResponses(rep, loc, bOp.Responses, cOp.Responses)
	}

	for method := range cOps {
		if _, ok := bOps[method]; !ok {
			loc := method + " " + path
			rep.Additive = append(rep.Additive, Change{
				Kind:     "operation_added",
				Severity: "additive",
				Location: loc,
				Message:  fmt.Sprintf("operation %s was added", loc),
			})
		}
	}
}

func mergeParams(pathParams, opParams openapi3.Parameters) map[string]*openapi3.Parameter {
	out := map[string]*openapi3.Parameter{}
	for _, ref := range pathParams {
		if ref != nil && ref.Value != nil {
			out[ref.Value.In+":"+ref.Value.Name] = ref.Value
		}
	}
	for _, ref := range opParams {
		if ref != nil && ref.Value != nil {
			out[ref.Value.In+":"+ref.Value.Name] = ref.Value
		}
	}
	return out
}

func diffParameters(rep *DiffReport, opLoc string, baseParams, candParams map[string]*openapi3.Parameter) {
	for key, bp := range baseParams {
		cp, ok := candParams[key]
		pLoc := fmt.Sprintf("%s param(%s)", opLoc, key)
		if !ok {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "param_removed",
				Severity: "breaking",
				Location: pLoc,
				Message:  fmt.Sprintf("parameter %s was removed", bp.Name),
			})
			continue
		}
		if !bp.Required && cp.Required {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "param_became_required",
				Severity: "breaking",
				Location: pLoc,
				Message:  fmt.Sprintf("parameter %s changed from optional to required", bp.Name),
			})
		}
		diffSchema(rep, pLoc, bp.Schema, cp.Schema, true, map[string]bool{})
	}
	for key, cp := range candParams {
		if _, ok := baseParams[key]; ok {
			continue
		}
		pLoc := fmt.Sprintf("%s param(%s)", opLoc, key)
		if cp.Required {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "param_required_added",
				Severity: "breaking",
				Location: pLoc,
				Message:  fmt.Sprintf("required parameter %s was added", cp.Name),
			})
		} else {
			rep.Additive = append(rep.Additive, Change{
				Kind:     "param_optional_added",
				Severity: "additive",
				Location: pLoc,
				Message:  fmt.Sprintf("optional parameter %s was added", cp.Name),
			})
		}
	}
}

func diffRequestBody(rep *DiffReport, opLoc string, baseRef, candRef *openapi3.RequestBodyRef) {
	if baseRef == nil || baseRef.Value == nil {
		if candRef != nil && candRef.Value != nil && candRef.Value.Required {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "request_body_required_added",
				Severity: "breaking",
				Location: opLoc + " requestBody",
				Message:  "required request body was added",
			})
		}
		return
	}
	if candRef == nil || candRef.Value == nil {
		rep.Breaking = append(rep.Breaking, Change{
			Kind:     "request_body_removed",
			Severity: "breaking",
			Location: opLoc + " requestBody",
			Message:  "request body was removed",
		})
		return
	}
	b := baseRef.Value
	c := candRef.Value
	if !b.Required && c.Required {
		rep.Breaking = append(rep.Breaking, Change{
			Kind:     "request_body_became_required",
			Severity: "breaking",
			Location: opLoc + " requestBody",
			Message:  "request body changed from optional to required",
		})
	}
	for mt, bMedia := range b.Content {
		cMedia, ok := c.Content[mt]
		mLoc := fmt.Sprintf("%s requestBody(%s)", opLoc, mt)
		if !ok || cMedia == nil {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "request_media_removed",
				Severity: "breaking",
				Location: mLoc,
				Message:  fmt.Sprintf("request media type %s was removed", mt),
			})
			continue
		}
		diffSchema(rep, mLoc, bMedia.Schema, cMedia.Schema, true, map[string]bool{})
	}
}

func diffResponses(rep *DiffReport, opLoc string, baseResps, candResps *openapi3.Responses) {
	if baseResps == nil {
		return
	}
	bMap := baseResps.Map()
	cMap := map[string]*openapi3.ResponseRef{}
	if candResps != nil {
		cMap = candResps.Map()
	}

	for code, bRef := range bMap {
		if !strings.HasPrefix(code, "2") || bRef == nil || bRef.Value == nil {
			continue
		}
		rLoc := fmt.Sprintf("%s response(%s)", opLoc, code)
		cRef, ok := cMap[code]
		if !ok || cRef == nil || cRef.Value == nil {
			rep.Breaking = append(rep.Breaking, Change{
				Kind:     "response_status_removed",
				Severity: "breaking",
				Location: rLoc,
				Message:  fmt.Sprintf("2xx response status %s was removed", code),
			})
			continue
		}
		for mt, bMedia := range bRef.Value.Content {
			cMedia, ok := cRef.Value.Content[mt]
			mLoc := fmt.Sprintf("%s(%s)", rLoc, mt)
			if !ok || cMedia == nil {
				rep.Breaking = append(rep.Breaking, Change{
					Kind:     "response_media_removed",
					Severity: "breaking",
					Location: mLoc,
					Message:  fmt.Sprintf("response media type %s was removed", mt),
				})
				continue
			}
			diffSchema(rep, mLoc, bMedia.Schema, cMedia.Schema, false, map[string]bool{})
		}
	}
}

func diffSchema(rep *DiffReport, loc string, baseRef, candRef *openapi3.SchemaRef, isRequest bool, visiting map[string]bool) {
	if baseRef == nil || baseRef.Value == nil || candRef == nil || candRef.Value == nil {
		return
	}
	visitKey := loc + "|" + baseRef.Ref + "|" + candRef.Ref
	if visiting[visitKey] {
		return
	}
	visiting[visitKey] = true
	defer delete(visiting, visitKey)

	bs := baseRef.Value
	cs := candRef.Value

	bType := schemaType(bs)
	cType := schemaType(cs)
	if bType != "" && cType != "" && bType != cType {
		rep.Breaking = append(rep.Breaking, Change{
			Kind:     "type_changed",
			Severity: "breaking",
			Location: loc,
			Message:  fmt.Sprintf("type changed from %s to %s", bType, cType),
		})
		return
	}

	// Enum removals are always breaking.
	if len(bs.Enum) > 0 && len(cs.Enum) > 0 {
		candEnum := map[string]bool{}
		for _, v := range cs.Enum {
			candEnum[fmt.Sprint(v)] = true
		}
		for _, v := range bs.Enum {
			sv := fmt.Sprint(v)
			if !candEnum[sv] {
				rep.Breaking = append(rep.Breaking, Change{
					Kind:     "enum_value_removed",
					Severity: "breaking",
					Location: loc,
					Message:  fmt.Sprintf("enum value %q was removed", sv),
				})
			}
		}
	}

	// Array items.
	if bs.Items != nil && cs.Items != nil {
		diffSchema(rep, loc+"[]", bs.Items, cs.Items, isRequest, visiting)
	}

	// Object required set and properties.
	bReq := toSet(bs.Required)
	cReq := toSet(cs.Required)
	if isRequest {
		for r := range cReq {
			if !bReq[r] {
				rep.Breaking = append(rep.Breaking, Change{
					Kind:     "request_required_added",
					Severity: "breaking",
					Location: loc + "." + r,
					Message:  fmt.Sprintf("required request property %q was added", r),
				})
			}
		}
	} else {
		for r := range bReq {
			if !cReq[r] {
				rep.Breaking = append(rep.Breaking, Change{
					Kind:     "response_required_removed",
					Severity: "breaking",
					Location: loc + "." + r,
					Message:  fmt.Sprintf("response property %q changed from required to optional", r),
				})
			}
		}
	}

	for prop, bProp := range bs.Properties {
		cProp, ok := cs.Properties[prop]
		if !ok {
			if !isRequest {
				rep.Breaking = append(rep.Breaking, Change{
					Kind:     "response_property_removed",
					Severity: "breaking",
					Location: loc + "." + prop,
					Message:  fmt.Sprintf("response property %q was removed", prop),
				})
			}
			continue
		}
		diffSchema(rep, loc+"."+prop, bProp, cProp, isRequest, visiting)
	}

	for prop := range cs.Properties {
		if _, ok := bs.Properties[prop]; !ok {
			if !isRequest || !cReq[prop] {
				rep.Additive = append(rep.Additive, Change{
					Kind:     "property_added",
					Severity: "additive",
					Location: loc + "." + prop,
					Message:  fmt.Sprintf("optional property %q was added", prop),
				})
			}
		}
	}
}

func schemaType(s *openapi3.Schema) string {
	if s == nil || s.Type == nil || len(*s.Type) == 0 {
		return ""
	}
	types := append([]string(nil), (*s.Type)...)
	sort.Strings(types)
	return strings.Join(types, "|")
}

func toSet(items []string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, s := range items {
		m[s] = true
	}
	return m
}

func sortChanges(changes []Change) {
	sort.Slice(changes, func(i, j int) bool {
		if changes[i].Location != changes[j].Location {
			return changes[i].Location < changes[j].Location
		}
		if changes[i].Kind != changes[j].Kind {
			return changes[i].Kind < changes[j].Kind
		}
		return changes[i].Message < changes[j].Message
	})
}
