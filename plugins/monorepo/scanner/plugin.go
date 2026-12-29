// Package monoreposcanner implements F11 nested faktri.yml discovery and path-filter matching.
package monoreposcanner

import (
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the monorepo scanner inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "monorepo.scanner"

// Plugin provides monorepo.scanner for recursive bay discovery and path-filtered triggers (F11).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string                { return "monorepo/scanner" }
func (plugin) Inject() []cordis.Dependency { return nil }

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(ServiceKey, &Scanner{})
	return err
}

// Scanner finds nested faktri.yml manifests and evaluates trigger path filters.
type Scanner struct{}

// ScanRepo walks root recursively and returns every nested faktri.yml path (skipping .git, node_modules, .faktri).
func (*Scanner) ScanRepo(root string) ([]string, error) {
	var found []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" || name == ".faktri" || name == "dist" {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Name() == "faktri.yml" {
			found = append(found, p)
		}
		return nil
	})
	return found, err
}

// MatchesPathFilter returns true if at least one changedFile matches paths and is not excluded by pathsIgnore (F11).
func (*Scanner) MatchesPathFilter(paths, pathsIgnore, changedFiles []string) bool {
	if len(paths) == 0 && len(pathsIgnore) == 0 {
		return true
	}
	for _, f := range changedFiles {
		nf := filepath.ToSlash(strings.TrimSpace(f))
		ignored := false
		for _, ig := range pathsIgnore {
			if matchPath(ig, nf) {
				ignored = true
				break
			}
		}
		if ignored {
			continue
		}
		if len(paths) == 0 {
			return true
		}
		for _, p := range paths {
			if matchPath(p, nf) {
				return true
			}
		}
	}
	return false
}

func matchPath(pattern, file string) bool {
	pat := filepath.ToSlash(strings.TrimSpace(pattern))
	if strings.HasSuffix(pat, "/**") {
		prefix := strings.TrimSuffix(pat, "/**")
		return file == prefix || strings.HasPrefix(file, prefix+"/")
	}
	if ok, _ := filepath.Match(pat, file); ok {
		return true
	}
	return file == pat
}
