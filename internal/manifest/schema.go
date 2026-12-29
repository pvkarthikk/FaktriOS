package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/schemas"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/language"
	"golang.org/x/text/message"
)

var (
	compileOnce   sync.Once
	faktriSchema  *jsonschema.Schema
	compileErr    error
)

// offlineLoader blocks all remote/filesystem $ref resolution (S15).
// Embedded schemas are registered upfront via AddResource.
type offlineLoader struct{}

func (offlineLoader) Load(url string) (any, error) {
	return nil, fmt.Errorf("external schema reference %q blocked: FaktriOS validates strictly offline (S15)", url)
}

func compiledFaktriSchema() (*jsonschema.Schema, error) {
	compileOnce.Do(func() {
		raw, err := schemas.FS.ReadFile(schemas.FaktriV1File)
		if err != nil {
			compileErr = fmt.Errorf("read embedded schema %s: %w", schemas.FaktriV1File, err)
			return
		}
		doc, err := decodeJSONValue(raw)
		if err != nil {
			compileErr = fmt.Errorf("parse embedded schema %s: %w", schemas.FaktriV1File, err)
			return
		}

		c := jsonschema.NewCompiler()
		c.UseLoader(offlineLoader{})
		if err := c.AddResource(schemas.FaktriV1ID, doc); err != nil {
			compileErr = fmt.Errorf("register embedded schema %s: %w", schemas.FaktriV1ID, err)
			return
		}
		s, err := c.Compile(schemas.FaktriV1ID)
		if err != nil {
			compileErr = fmt.Errorf("compile embedded schema %s: %w", schemas.FaktriV1ID, err)
			return
		}
		faktriSchema = s
	})
	return faktriSchema, compileErr
}

func decodeJSONValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

// ValidateSchema validates the parsed manifest document against the embedded
// Draft 2020-12 faktri.v1.schema.json with zero network access (S15).
func ValidateSchema(raw map[string]any) []Diagnostic {
	schema, err := compiledFaktriSchema()
	if err != nil {
		return []Diagnostic{{
			Rule:     "schema",
			Path:     "$",
			Message:  err.Error(),
			Severity: "error",
		}}
	}

	if err := schema.Validate(raw); err != nil {
		return formatSchemaError(err)
	}
	return nil
}

func formatSchemaError(err error) []Diagnostic {
	ve, ok := err.(*jsonschema.ValidationError)
	if !ok {
		return []Diagnostic{{
			Rule:     "schema",
			Path:     "$",
			Message:  err.Error(),
			Severity: "error",
		}}
	}

	printer := message.NewPrinter(language.English)
	var out []Diagnostic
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
			out = append(out, Diagnostic{
				Rule:     "schema",
				Path:     loc,
				Message:  msg,
				Severity: "error",
			})
			return
		}
		for _, cause := range e.Causes {
			walk(cause)
		}
	}
	walk(ve)
	if len(out) == 0 {
		out = append(out, Diagnostic{
			Rule:     "schema",
			Path:     "$",
			Message:  ve.Error(),
			Severity: "error",
		})
	}
	return out
}

// CheckOfflineRefs recursively scans inline JSON Schema objects inside a
// manifest and rejects remote http:// or https:// $ref pointers (S15).
func CheckOfflineRefs(rootPath string, v any) []Diagnostic {
	var diags []Diagnostic
	var walk func(path string, cur any)
	walk = func(path string, cur any) {
		switch x := cur.(type) {
		case map[string]any:
			if ref, ok := x["$ref"].(string); ok {
				lower := strings.ToLower(strings.TrimSpace(ref))
				if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
					diags = append(diags, Diagnostic{
						Rule:     "S15",
						Path:     path + ".$ref",
						Message:  fmt.Sprintf("remote schema $ref %q is forbidden; FaktriOS validates strictly offline", ref),
						Severity: "error",
					})
				} else if strings.HasPrefix(lower, "file://") {
					diags = append(diags, Diagnostic{
						Rule:     "S15",
						Path:     path + ".$ref",
						Message:  fmt.Sprintf("file:// schema $ref %q is forbidden", ref),
						Severity: "error",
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
	return diags
}
