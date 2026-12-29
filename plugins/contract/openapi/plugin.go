// Package openapi implements the offline OpenAPI 3.0/3.1 contract adapter
// plugin using github.com/getkin/kin-openapi (P2, S15).
package openapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
)

// Plugin injects contract.registry and registers the "openapi" adapter with a
// reversible Effect disposer.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "contract/openapi" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(cseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	reg, err := cordis.MustUse[cseam.Registry](ctx, cseam.ServiceKey)
	if err != nil {
		return err
	}
	ctx.Effect(reg.Register(adapter{}))
	return nil
}

type adapter struct{}

func (adapter) Kind() string { return "openapi" }

func (adapter) ValidateFile(path string) error {
	_, err := loadFile(path)
	return err
}

func (adapter) DiffFiles(basePath, candPath string) (cseam.DiffReport, error) {
	base, err := loadFile(basePath)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	cand, err := loadFile(candPath)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	return diffDocs(base, cand), nil
}

func (adapter) DiffGitRef(repoDir, ref, relPath, candPath string) (cseam.DiffReport, error) {
	cand, err := loadFile(candPath)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	specArg := ref + ":" + filepath.ToSlash(relPath)
	cmd := exec.Command("git", "show", specArg)
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return cseam.DiffReport{}, fmt.Errorf("git show %s failed: %w (%s)", specArg, err, strings.TrimSpace(string(out)))
	}
	base, err := loadBytes(specArg, out)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	return diffDocs(base, cand), nil
}

func loadFile(path string) (*openapi3.T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read OpenAPI spec %q: %w", path, err)
	}
	return loadBytes(path, data)
}

func loadBytes(name string, data []byte) (*openapi3.T, error) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false // S15: strictly offline
	doc, err := loader.LoadFromData(data)
	if err != nil {
		return nil, fmt.Errorf("parse OpenAPI spec %q: %w", name, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("OpenAPI spec %q is empty", name)
	}
	return doc, nil
}

func diffDocs(base, candidate *openapi3.T) cseam.DiffReport {
	var rep cseam.DiffReport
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
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "path_removed", Severity: "breaking", Location: path, Message: fmt.Sprintf("path %s was removed", path)})
			continue
		}
		diffOperations(&rep, path, bItem, cItem)
	}
	for path, cItem := range candPaths {
		if _, ok := basePaths[path]; !ok && cItem != nil {
			rep.Additive = append(rep.Additive, cseam.Change{Kind: "path_added", Severity: "additive", Location: path, Message: fmt.Sprintf("path %s was added", path)})
		}
	}
	sortChanges(rep.Breaking)
	sortChanges(rep.Additive)
	rep.Compatible = len(rep.Breaking) == 0
	return rep
}

func diffOperations(rep *cseam.DiffReport, path string, baseItem, candItem *openapi3.PathItem) {
	bOps := baseItem.Operations()
	cOps := candItem.Operations()
	for method, bOp := range bOps {
		loc := method + " " + path
		cOp, ok := cOps[method]
		if !ok || cOp == nil {
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "operation_removed", Severity: "breaking", Location: loc, Message: fmt.Sprintf("operation %s was removed", loc)})
			continue
		}
		diffParameters(rep, loc, mergeParams(baseItem.Parameters, bOp.Parameters), mergeParams(candItem.Parameters, cOp.Parameters))
		diffRequestBody(rep, loc, bOp.RequestBody, cOp.RequestBody)
		diffResponses(rep, loc, bOp.Responses, cOp.Responses)
	}
	for method := range cOps {
		if _, ok := bOps[method]; !ok {
			loc := method + " " + path
			rep.Additive = append(rep.Additive, cseam.Change{Kind: "operation_added", Severity: "additive", Location: loc, Message: fmt.Sprintf("operation %s was added", loc)})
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

func diffParameters(rep *cseam.DiffReport, opLoc string, baseParams, candParams map[string]*openapi3.Parameter) {
	for key, bp := range baseParams {
		cp, ok := candParams[key]
		pLoc := fmt.Sprintf("%s param(%s)", opLoc, key)
		if !ok {
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "param_removed", Severity: "breaking", Location: pLoc, Message: fmt.Sprintf("parameter %s was removed", bp.Name)})
			continue
		}
		if !bp.Required && cp.Required {
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "param_became_required", Severity: "breaking", Location: pLoc, Message: fmt.Sprintf("parameter %s changed from optional to required", bp.Name)})
		}
		diffSchema(rep, pLoc, bp.Schema, cp.Schema, true, map[string]bool{})
	}
	for key, cp := range candParams {
		if _, ok := baseParams[key]; ok {
			continue
		}
		pLoc := fmt.Sprintf("%s param(%s)", opLoc, key)
		if cp.Required {
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "param_required_added", Severity: "breaking", Location: pLoc, Message: fmt.Sprintf("required parameter %s was added", cp.Name)})
		} else {
			rep.Additive = append(rep.Additive, cseam.Change{Kind: "param_optional_added", Severity: "additive", Location: pLoc, Message: fmt.Sprintf("optional parameter %s was added", cp.Name)})
		}
	}
}

func diffRequestBody(rep *cseam.DiffReport, opLoc string, baseRef, candRef *openapi3.RequestBodyRef) {
	if baseRef == nil || baseRef.Value == nil {
		if candRef != nil && candRef.Value != nil && candRef.Value.Required {
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "request_body_required_added", Severity: "breaking", Location: opLoc + " requestBody", Message: "required request body was added"})
		}
		return
	}
	if candRef == nil || candRef.Value == nil {
		rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "request_body_removed", Severity: "breaking", Location: opLoc + " requestBody", Message: "request body was removed"})
		return
	}
	b, c := baseRef.Value, candRef.Value
	if !b.Required && c.Required {
		rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "request_body_became_required", Severity: "breaking", Location: opLoc + " requestBody", Message: "request body changed from optional to required"})
	}
	for mt, bMedia := range b.Content {
		cMedia, ok := c.Content[mt]
		mLoc := fmt.Sprintf("%s requestBody(%s)", opLoc, mt)
		if !ok || cMedia == nil {
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "request_media_removed", Severity: "breaking", Location: mLoc, Message: fmt.Sprintf("request media type %s was removed", mt)})
			continue
		}
		diffSchema(rep, mLoc, bMedia.Schema, cMedia.Schema, true, map[string]bool{})
	}
}

func diffResponses(rep *cseam.DiffReport, opLoc string, baseResps, candResps *openapi3.Responses) {
	if baseResps == nil {
		return
	}
	cMap := map[string]*openapi3.ResponseRef{}
	if candResps != nil {
		cMap = candResps.Map()
	}
	for code, bRef := range baseResps.Map() {
		if !strings.HasPrefix(code, "2") || bRef == nil || bRef.Value == nil {
			continue
		}
		rLoc := fmt.Sprintf("%s response(%s)", opLoc, code)
		cRef, ok := cMap[code]
		if !ok || cRef == nil || cRef.Value == nil {
			rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "response_status_removed", Severity: "breaking", Location: rLoc, Message: fmt.Sprintf("2xx response status %s was removed", code)})
			continue
		}
		for mt, bMedia := range bRef.Value.Content {
			cMedia, ok := cRef.Value.Content[mt]
			mLoc := fmt.Sprintf("%s(%s)", rLoc, mt)
			if !ok || cMedia == nil {
				rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "response_media_removed", Severity: "breaking", Location: mLoc, Message: fmt.Sprintf("response media type %s was removed", mt)})
				continue
			}
			diffSchema(rep, mLoc, bMedia.Schema, cMedia.Schema, false, map[string]bool{})
		}
	}
}

func diffSchema(rep *cseam.DiffReport, loc string, baseRef, candRef *openapi3.SchemaRef, isRequest bool, visiting map[string]bool) {
	if baseRef == nil || baseRef.Value == nil || candRef == nil || candRef.Value == nil {
		return
	}
	key := loc + "|" + baseRef.Ref + "|" + candRef.Ref
	if visiting[key] {
		return
	}
	visiting[key] = true
	defer delete(visiting, key)

	bs, cs := baseRef.Value, candRef.Value
	bType, cType := schemaType(bs), schemaType(cs)
	if bType != "" && cType != "" && bType != cType {
		rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "type_changed", Severity: "breaking", Location: loc, Message: fmt.Sprintf("type changed from %s to %s", bType, cType)})
		return
	}
	if len(bs.Enum) > 0 && len(cs.Enum) > 0 {
		candEnum := map[string]bool{}
		for _, v := range cs.Enum {
			candEnum[fmt.Sprint(v)] = true
		}
		for _, v := range bs.Enum {
			sv := fmt.Sprint(v)
			if !candEnum[sv] {
				rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "enum_value_removed", Severity: "breaking", Location: loc, Message: fmt.Sprintf("enum value %q was removed", sv)})
			}
		}
	}
	if bs.Items != nil && cs.Items != nil {
		diffSchema(rep, loc+"[]", bs.Items, cs.Items, isRequest, visiting)
	}
	bReq, cReq := toSet(bs.Required), toSet(cs.Required)
	if isRequest {
		for r := range cReq {
			if !bReq[r] {
				rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "request_required_added", Severity: "breaking", Location: loc + "." + r, Message: fmt.Sprintf("required request property %q was added", r)})
			}
		}
	} else {
		for r := range bReq {
			if !cReq[r] {
				rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "response_required_removed", Severity: "breaking", Location: loc + "." + r, Message: fmt.Sprintf("response property %q changed from required to optional", r)})
			}
		}
	}
	for prop, bProp := range bs.Properties {
		cProp, ok := cs.Properties[prop]
		if !ok {
			if !isRequest {
				rep.Breaking = append(rep.Breaking, cseam.Change{Kind: "response_property_removed", Severity: "breaking", Location: loc + "." + prop, Message: fmt.Sprintf("response property %q was removed", prop)})
			}
			continue
		}
		diffSchema(rep, loc+"."+prop, bProp, cProp, isRequest, visiting)
	}
	for prop := range cs.Properties {
		if _, ok := bs.Properties[prop]; !ok && (!isRequest || !cReq[prop]) {
			rep.Additive = append(rep.Additive, cseam.Change{Kind: "property_added", Severity: "additive", Location: loc + "." + prop, Message: fmt.Sprintf("optional property %q was added", prop)})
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

func sortChanges(changes []cseam.Change) {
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
