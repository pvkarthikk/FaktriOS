// Package validator implements the manifest.validator plugin dispatching the
// manifest/validate waterfall event across schema, security, and tier plugins.
package validator

import (
	"fmt"
	"sort"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	m "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
)

// Plugin provides manifest.validator.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "manifest/validator" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(schemaseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	sr, err := cordis.MustUse[schemaseam.Registry](ctx, schemaseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(m.ValidatorKey, &service{ctx: ctx, schemas: sr})
	return err
}

type service struct {
	ctx     *cordis.Context
	schemas schemaseam.Registry
}

func (s *service) Validate(lm *m.LoadedManifest, opts m.ValidateOptions) []m.Diagnostic {
	req := &m.ValidateRequest{
		Manifest: lm,
		Options:  opts,
	}

	res, err := s.ctx.DispatchWaterfall(m.EventValidate, req, func(payload any) (any, error) {
		r := payload.(*m.ValidateRequest)
		for _, f := range s.schemas.ValidateFaktriV1(r.Manifest.Raw) {
			r.Diagnostics = append(r.Diagnostics, m.Diagnostic{
				Rule:     f.Rule,
				Path:     f.Path,
				Message:  f.Message,
				Severity: "error",
			})
		}
		if r.Manifest.Manifest.Inputs != nil {
			for _, f := range s.schemas.CheckOfflineRefs("$.inputs", r.Manifest.Manifest.Inputs) {
				r.Diagnostics = append(r.Diagnostics, m.Diagnostic{Rule: f.Rule, Path: f.Path, Message: f.Message, Severity: "error"})
			}
		}
		for name, out := range r.Manifest.Manifest.Outputs {
			if out.Schema != nil {
				for _, f := range s.schemas.CheckOfflineRefs("$.outputs."+name+".schema", out.Schema) {
					r.Diagnostics = append(r.Diagnostics, m.Diagnostic{Rule: f.Rule, Path: f.Path, Message: f.Message, Severity: "error"})
				}
			}
		}
		for i, dep := range r.Manifest.Manifest.Deps {
			if dep.InputSchema != nil {
				for _, f := range s.schemas.CheckOfflineRefs(fmt.Sprintf("$.deps[%d].input_schema", i), dep.InputSchema) {
					r.Diagnostics = append(r.Diagnostics, m.Diagnostic{Rule: f.Rule, Path: f.Path, Message: f.Message, Severity: "error"})
				}
			}
			for evName, ev := range dep.Events {
				if ev.InputSchema != nil {
					for _, f := range s.schemas.CheckOfflineRefs(fmt.Sprintf("$.deps[%d].events.%s.input_schema", i, evName), ev.InputSchema) {
						r.Diagnostics = append(r.Diagnostics, m.Diagnostic{Rule: f.Rule, Path: f.Path, Message: f.Message, Severity: "error"})
					}
				}
			}
		}
		return r, nil
	})
	if err != nil {
		req.Diagnostics = append(req.Diagnostics, m.Diagnostic{
			Rule:     "validator",
			Path:     "$",
			Message:  err.Error(),
			Severity: "error",
		})
	} else if final, ok := res.(*m.ValidateRequest); ok {
		req = final
	}

	sort.Slice(req.Diagnostics, func(i, j int) bool {
		a, b := req.Diagnostics[i], req.Diagnostics[j]
		if a.Severity != b.Severity {
			return a.Severity < b.Severity
		}
		if a.Rule != b.Rule {
			return a.Rule < b.Rule
		}
		if a.Path != b.Path {
			return a.Path < b.Path
		}
		return a.Message < b.Message
	})
	return req.Diagnostics
}
