// Package loader implements the manifest.loader plugin using strict yaml.Node
// decoding so unquoted `on:` keys stay string "on" (P5).
package loader

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	m "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	"gopkg.in/yaml.v3"
)

// Plugin provides manifest.loader.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "manifest/loader" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(m.LoaderKey, service{})
	return err
}

type service struct{}

func (service) LoadFile(path string) (*m.LoadedManifest, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve manifest path %q: %w", path, err)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest %q: %w", path, err)
	}
	return (service{}).LoadBytes(absPath, data)
}

func (service) LoadBytes(path string, data []byte) (*m.LoadedManifest, error) {
	var root yaml.Node
	if err := yaml.Unmarshal(data, &root); err != nil {
		return nil, fmt.Errorf("parse YAML %q: %w", path, err)
	}
	if root.Kind == 0 || len(root.Content) == 0 {
		return nil, fmt.Errorf("manifest %q is empty", path)
	}
	val, err := nodeToAny(root.Content[0])
	if err != nil {
		return nil, fmt.Errorf("manifest %q: %w", path, err)
	}
	rawMap, ok := val.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("manifest %q root must be a YAML mapping", path)
	}
	jsonBytes, err := json.Marshal(rawMap)
	if err != nil {
		return nil, fmt.Errorf("marshal manifest %q to JSON: %w", path, err)
	}

	var rawDecoded map[string]any
	dec := json.NewDecoder(bytes.NewReader(jsonBytes))
	dec.UseNumber()
	if err := dec.Decode(&rawDecoded); err != nil {
		return nil, fmt.Errorf("decode manifest %q JSON: %w", path, err)
	}

	var typed m.Manifest
	if err := json.Unmarshal(jsonBytes, &typed); err != nil {
		return nil, fmt.Errorf("decode manifest %q into struct: %w", path, err)
	}
	if typed.Bay.Workspace != nil && typed.Bay.Workspace.Sandbox != nil && typed.Bay.Workspace.Sandbox.Network == "" {
		typed.Bay.Workspace.Sandbox.Network = "none"
	}

	return &m.LoadedManifest{
		Path:     path,
		Dir:      filepath.Dir(path),
		RawBytes: data,
		Raw:      rawDecoded,
		Manifest: typed,
	}, nil
}

func nodeToAny(n *yaml.Node) (any, error) {
	if n == nil {
		return nil, nil
	}
	switch n.Kind {
	case yaml.AliasNode:
		return nodeToAny(n.Alias)
	case yaml.DocumentNode:
		if len(n.Content) == 0 {
			return nil, nil
		}
		return nodeToAny(n.Content[0])
	case yaml.MappingNode:
		out := make(map[string]any, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			kNode := n.Content[i]
			vNode := n.Content[i+1]
			if kNode.Kind != yaml.ScalarNode || kNode.Tag != "!!str" {
				return nil, fmt.Errorf("line %d:%d: mapping key %q must be a string (got tag %s)", kNode.Line, kNode.Column, kNode.Value, kNode.Tag)
			}
			key := kNode.Value
			if _, exists := out[key]; exists {
				return nil, fmt.Errorf("line %d:%d: duplicate mapping key %q", kNode.Line, kNode.Column, key)
			}
			val, err := nodeToAny(vNode)
			if err != nil {
				return nil, err
			}
			out[key] = val
		}
		return out, nil
	case yaml.SequenceNode:
		s := make([]any, 0, len(n.Content))
		for _, item := range n.Content {
			val, err := nodeToAny(item)
			if err != nil {
				return nil, err
			}
			s = append(s, val)
		}
		return s, nil
	case yaml.ScalarNode:
		switch n.Tag {
		case "!!null":
			return nil, nil
		case "!!bool":
			b, err := strconv.ParseBool(n.Value)
			if err != nil {
				var decoded bool
				if uErr := n.Decode(&decoded); uErr != nil {
					return nil, fmt.Errorf("line %d:%d: invalid boolean %q: %w", n.Line, n.Column, n.Value, err)
				}
				return decoded, nil
			}
			return b, nil
		case "!!int":
			var v int64
			if err := n.Decode(&v); err == nil {
				return v, nil
			}
			var u uint64
			if err := n.Decode(&u); err == nil {
				return u, nil
			}
			return nil, fmt.Errorf("line %d:%d: invalid integer %q", n.Line, n.Column, n.Value)
		case "!!float":
			var f float64
			if err := n.Decode(&f); err != nil {
				return nil, fmt.Errorf("line %d:%d: invalid float %q: %w", n.Line, n.Column, n.Value, err)
			}
			return f, nil
		case "!!str", "!!timestamp":
			return n.Value, nil
		default:
			var v any
			if err := n.Decode(&v); err != nil {
				return nil, fmt.Errorf("line %d:%d: cannot decode scalar %q (%s): %w", n.Line, n.Column, n.Value, n.Tag, err)
			}
			return v, nil
		}
	default:
		return nil, fmt.Errorf("line %d:%d: unsupported YAML node kind %d", n.Line, n.Column, n.Kind)
	}
}
