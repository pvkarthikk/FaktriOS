// Package schemas implements the schema.registry plugin backed by embedded
// Draft 2020-12 JSON Schemas with zero network access (S15).
package schemas

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	schemaseam "github.com/pvkarthikk/FaktriOS/internal/seams/schema"
	embedded "github.com/pvkarthikk/FaktriOS/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

// Plugin provides schema.registry strictly offline.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "core/schemas" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(schemaseam.ServiceKey, &registry{})
	return err
}

type offlineLoader struct{}

func (offlineLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("external schema reference %q blocked: FaktriOS validates strictly offline (S15)", url)
}

type registry struct {
	once         sync.Once
	faktriSchema *jsonschema.Schema
	compileErr   error
	mu           sync.Mutex
	named        map[string]*jsonschema.Schema
}

func (r *registry) compiledNamed(name string) (*jsonschema.Schema, error) {
	r.mu.Lock()
	if r.named != nil {
		if s, ok := r.named[name]; ok {
			r.mu.Unlock()
			return s, nil
		}
	}
	r.mu.Unlock()

	raw, err := embedded.FS.ReadFile(name)
	if err != nil {
		return nil, fmt.Errorf("read embedded schema %s: %w", name, err)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("parse embedded schema %s: %w", name, err)
	}
	id := "https://faktrios.dev/schemas/" + name
	c := jsonschema.NewCompiler()
	c.UseLoader(offlineLoader{})
	if err := c.AddResource(id, doc); err != nil {
		return nil, err
	}
	s, err := c.Compile(id)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if r.named == nil {
		r.named = map[string]*jsonschema.Schema{}
	}
	r.named[name] = s
	r.mu.Unlock()
	return s, nil
}

func (r *registry) ValidateNamed(name string, doc any) []schemaseam.Finding {
	s, err := r.compiledNamed(name)
	if err != nil {
		return []schemaseam.Finding{{Rule: "schema", Path: "$", Message: err.Error()}}
	}
	if err := s.Validate(doc); err != nil {
		return formatSchemaError(err)
	}
	return nil
}

func (r *registry) ValidateSchema(schemaDoc map[string]any, doc any) []schemaseam.Finding {
	if len(schemaDoc) == 0 {
		return nil
	}
	// S15: Block remote or file:// $refs before compiling arbitrary inline schemas.
	if refs := r.CheckOfflineRefs("$", schemaDoc); len(refs) > 0 {
		return refs
	}
	norm := func(v any) (any, error) {
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var out any
		if err := dec.Decode(&out); err != nil {
			return nil, err
		}
		return out, nil
	}
	sNorm, err := norm(schemaDoc)
	if err != nil {
		return []schemaseam.Finding{{Rule: "schema", Path: "$", Message: err.Error()}}
	}
	dNorm, err := norm(doc)
	if err != nil {
		return []schemaseam.Finding{{Rule: "schema", Path: "$", Message: err.Error()}}
	}
	const inlineID = "https://faktrios.dev/schemas/inline.schema.json"
	c := jsonschema.NewCompiler()
	c.UseLoader(offlineLoader{})
	if err := c.AddResource(inlineID, sNorm); err != nil {
		return []schemaseam.Finding{{Rule: "schema", Path: "$", Message: err.Error()}}
	}
	s, err := c.Compile(inlineID)
	if err != nil {
		return []schemaseam.Finding{{Rule: "schema", Path: "$", Message: err.Error()}}
	}
	if err := s.Validate(dNorm); err != nil {
		return formatSchemaError(err)
	}
	return nil
}

func (r *registry) compiled() (*jsonschema.Schema, error) {
	r.once.Do(func() {
		raw, err := embedded.FS.ReadFile(embedded.FaktriV1File)
		if err != nil {
			r.compileErr = fmt.Errorf("read embedded schema %s: %w", embedded.FaktriV1File, err)
			return
		}
		dec := json.NewDecoder(bytes.NewReader(raw))
		dec.UseNumber()
		var doc any
		if err := dec.Decode(&doc); err != nil {
			r.compileErr = fmt.Errorf("parse embedded schema %s: %w", embedded.FaktriV1File, err)
			return
		}
		c := jsonschema.NewCompiler()
		c.UseLoader(offlineLoader{})
		if err := c.AddResource(embedded.FaktriV1ID, doc); err != nil {
			r.compileErr = fmt.Errorf("register embedded schema %s: %w", embedded.FaktriV1ID, err)
			return
		}
		s, err := c.Compile(embedded.FaktriV1ID)
		if err != nil {
			r.compileErr = fmt.Errorf("compile embedded schema %s: %w", embedded.FaktriV1ID, err)
			return
		}
		r.faktriSchema = s
	})
	return r.faktriSchema, r.compileErr
}

func (r *registry) ReadSchema(name string) ([]byte, error) {
	return embedded.FS.ReadFile(name)
}

func (r *registry) ValidateFaktriV1(raw map[string]any) []schemaseam.Finding {
	s, err := r.compiled()
	if err != nil {
		return []schemaseam.Finding{{Rule: "schema", Path: "$", Message: err.Error()}}
	}
	if err := s.Validate(raw); err != nil {
		return formatSchemaError(err)
	}
	return nil
}

func formatSchemaError(err error) []schemaseam.Finding {
	ve, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return []schemaseam.Finding{{Rule: "schema", Path: "$", Message: err.Error()}}
	}
	printer := message.NewPrinter(language.English)
	var out []schemaseam.Finding
	var walk func(e *jsonschema.ValidationError)
	walk = func(e *jsonschema.ValidationError) {
		if len(e.Causes) == 0 {
			loc := "$"
			if len(e.InstanceLocation) > 0 {
				loc = "$." + strings.Join(e.InstanceLocation, ".")
			}
			msg := e.ErrorKind.LocalizedString(printer)
			if strings.TrimSpace(msg) == "" {
				msg = e.Error()
			}
			out = append(out, schemaseam.Finding{Rule: "schema", Path: loc, Message: msg})
			return
		}
		for _, cause := range e.Causes {
			walk(cause)
		}
	}
	walk(ve)
	if len(out) == 0 {
		out = append(out, schemaseam.Finding{Rule: "schema", Path: "$", Message: ve.Error()})
	}
	return out
}

func (r *registry) CheckOfflineRefs(rootPath string, v any) []schemaseam.Finding {
	var out []schemaseam.Finding
	var walk func(path string, cur any)
	walk = func(path string, cur any) {
		switch x := cur.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				lower := strings.ToLower(strings.TrimSpace(ref))
				if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
					out = append(out, schemaseam.Finding{
						Rule:    "S15",
						Path:    path + ".$ref",
						Message: fmt.Sprintf("remote schema $ref %q is forbidden; FaktriOS validates strictly offline", ref),
					})
				} else if strings.HasPrefix(lower, "file://") {
					out = append(out, schemaseam.Finding{
						Rule:    "S15",
						Path:    path + ".$ref",
						Message: fmt.Sprintf("file:// schema $ref %q is forbidden", ref),
					})
				}
			}
			for k, val := range x {
				walk(path+"."+k, val)
			}
		case []any:
			for i, item := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), item)
			}
		}
	}
	walk(rootPath, v)
	return out
}
