package manifest

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"gopkg.in/yaml.v3"
)

// LoadedManifest bundles a parsed manifest with its raw JSON-compatible document
// and filesystem location.
type LoadedManifest struct {
	Path     string
	Dir      string
	RawBytes []byte
	Raw      map[string]any
	Manifest Manifest
}

// LoadFile reads and parses a faktri.yml file using yaml.Node so that unquoted
// keys such as `on:` are always preserved as strings (P5) and non-string map
// keys are rejected explicitly.
func LoadFile(path string) (*LoadedManifest, error) {
	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve manifest path %q: %w", path, err)
	}
	data, err := os.ReadFile(absPath)
	if err != nil {
		return nil, fmt.Errorf("read manifest %q: %w", path, err)
	}
	return LoadBytes(absPath, data)
}

// LoadBytes parses YAML bytes into a LoadedManifest.
func LoadBytes(path string, data []byte) (*LoadedManifest, error) {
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

	var typed Manifest
	if err := json.Unmarshal(jsonBytes, &typed); err != nil {
		return nil, fmt.Errorf("decode manifest %q into struct: %w", path, err)
	}

	absDir := filepath.Dir(path)
	return &LoadedManifest{
		Path:     path,
		Dir:      absDir,
		RawBytes: data,
		Raw:      rawDecoded,
		Manifest: typed,
	}, nil
}

// nodeToAny converts a yaml.v3 Node into a JSON-compatible Go value.
// Mapping keys are strictly required to be strings (preserving YAML 1.2 words
// like `on` and `off` as string keys, never booleans).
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
		m := make(map[string]any, len(n.Content)/2)
		for i := 0; i < len(n.Content); i += 2 {
			kNode := n.Content[i]
			vNode := n.Content[i+1]
			if kNode.Kind != yaml.ScalarNode || kNode.Tag != "!!str" {
				return nil, fmt.Errorf("line %d:%d: mapping key %q must be a string (got tag %s)", kNode.Line, kNode.Column, kNode.Value, kNode.Tag)
			}
			key := kNode.Value
			if _, exists := m[key]; exists {
				return nil, fmt.Errorf("line %d:%d: duplicate mapping key %q", kNode.Line, kNode.Column, key)
			}
			val, err := nodeToAny(vNode)
			if err != nil {
				return nil, err
			}
			m[key] = val
		}
		return m, nil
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
		return scalarToAny(n)
	default:
		return nil, fmt.Errorf("line %d:%d: unsupported YAML node kind %d", n.Line, n.Column, n.Kind)
	}
}

func scalarToAny(n *yaml.Node) (any, error) {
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
}
