// Package graph builds, cycle-checks, renders, and plans cascades across
// FaktriOS bay manifests.
package graph

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// ExpandGlob expands a file glob pattern supporting `*`, `?`, and `**` across
// Linux, macOS, and Windows paths, returning sorted, deduplicated file paths.
func ExpandGlob(pattern string) ([]string, error) {
	if pattern == "" {
		return nil, fmt.Errorf("manifest glob pattern is empty")
	}

	norm := filepath.ToSlash(pattern)
	if !strings.Contains(norm, "**") {
		matches, err := filepath.Glob(pattern)
		if err != nil {
			return nil, fmt.Errorf("invalid glob %q: %w", pattern, err)
		}
		sort.Strings(matches)
		return matches, nil
	}

	// Determine the static root directory before the first glob metacharacter.
	parts := strings.Split(norm, "/")
	rootParts := make([]string, 0, len(parts))
	for _, p := range parts {
		if strings.ContainsAny(p, "*?[]") {
			break
		}
		rootParts = append(rootParts, p)
	}
	root := "."
	if len(rootParts) > 0 {
		root = strings.Join(rootParts, "/")
		if root == "" {
			root = "/"
		}
	}

	re, err := globToRegexp(norm)
	if err != nil {
		return nil, fmt.Errorf("compile glob %q: %w", pattern, err)
	}

	seen := map[string]bool{}
	var matches []string
	walkRoot := filepath.FromSlash(root)
	err = filepath.WalkDir(walkRoot, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			name := d.Name()
			if name == ".git" || name == "node_modules" {
				return filepath.SkipDir
			}
			return nil
		}
		candidate := filepath.ToSlash(path)
		if re.MatchString(candidate) && !seen[path] {
			seen[path] = true
			matches = append(matches, path)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(matches)
	return matches, nil
}

func globToRegexp(pattern string) (*regexp.Regexp, error) {
	// Clean leading "./" for consistent matching against WalkDir paths.
	pattern = strings.TrimPrefix(pattern, "./")
	var b strings.Builder
	b.WriteString(`^(?:\./)?`)
	for i := 0; i < len(pattern); i++ {
		c := pattern[i]
		switch c {
		case '*':
			if i+1 < len(pattern) && pattern[i+1] == '*' {
				i++
				if i+1 < len(pattern) && pattern[i+1] == '/' {
					i++
					b.WriteString(`(?:.*/)?`)
				} else {
					b.WriteString(`.*`)
				}
			} else {
				b.WriteString(`[^/]*`)
			}
		case '?':
			b.WriteString(`[^/]`)
		default:
			b.WriteString(regexp.QuoteMeta(string(c)))
		}
	}
	b.WriteByte('$')
	return regexp.Compile(b.String())
}
