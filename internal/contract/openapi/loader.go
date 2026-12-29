// Package openapi implements offline OpenAPI 3.0/3.1 contract loading and
// breaking-change diffing powered by github.com/getkin/kin-openapi (P2, S15).
package openapi

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/getkin/kin-openapi/openapi3"
)

// LoadFile parses an OpenAPI document strictly offline (external $refs blocked, S15).
func LoadFile(path string) (*openapi3.T, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read OpenAPI spec %q: %w", path, err)
	}
	return LoadBytes(path, data)
}

// LoadBytes parses OpenAPI YAML or JSON bytes strictly offline (S15).
func LoadBytes(name string, data []byte) (*openapi3.T, error) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false // S15: strictly offline, zero network/file escape

	doc, err := loader.LoadFromData(data)
	if err != nil {
		return nil, fmt.Errorf("parse OpenAPI spec %q: %w", name, err)
	}
	if doc == nil {
		return nil, fmt.Errorf("OpenAPI spec %q is empty", name)
	}
	return doc, nil
}

// LoadFromGitRef loads an OpenAPI spec from a Git ref (e.g. "origin/main") via `git show`.
func LoadFromGitRef(repoDir, ref, relPath string) (*openapi3.T, error) {
	posixPath := filepath.ToSlash(relPath)
	specArg := ref + ":" + posixPath
	cmd := exec.Command("git", "show", specArg)
	cmd.Dir = repoDir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("git show %s failed: %w (%s)", specArg, err, strings.TrimSpace(string(out)))
	}
	return LoadBytes(specArg, out)
}
