// Package discoverparsers implements discover.scanner plus npm, gomod, and cargo dependency parsers (G12).
package discoverparsers

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	discseam "github.com/pvkarthikk/FaktriOS/internal/seams/discover"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
)

// Plugin provides discover.scanner and mounts npm, gomod, and cargo parsers (G12).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "discover/parsers" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{cordis.Require(policyseam.ServiceKey)}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	s := &scanner{
		policy:  pol,
		parsers: map[string]discseam.Parser{},
	}
	if _, err := ctx.Provide(discseam.ServiceKey, s); err != nil {
		return err
	}
	ctx.Effect(s.RegisterParser(npmParser{}))
	ctx.Effect(s.RegisterParser(goModParser{}))
	ctx.Effect(s.RegisterParser(cargoParser{}))
	return nil
}

type scanner struct {
	policy  policyseam.Service
	mu      sync.RWMutex
	parsers map[string]discseam.Parser
}

func (s *scanner) RegisterParser(p discseam.Parser) cordis.Disposer {
	k := p.Ecosystem()
	s.mu.Lock()
	s.parsers[k] = p
	s.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			s.mu.Lock()
			delete(s.parsers, k)
			s.mu.Unlock()
		})
	}
}

func (s *scanner) Ecosystems() []string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]string, 0, len(s.parsers))
	for k := range s.parsers {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (s *scanner) ScanDir(consumerBay, dir string, knownBays []string) ([]discseam.Proposal, error) {
	s.mu.RLock()
	ps := make([]discseam.Parser, 0, len(s.parsers))
	for _, p := range s.parsers {
		ps = append(ps, p)
	}
	s.mu.RUnlock()

	var all []discseam.Proposal
	for _, p := range ps {
		items, err := p.ParseDir(dir)
		if err != nil {
			continue
		}
		for _, it := range items {
			it.ConsumerBay = consumerBay
			it.External = true
			for _, kb := range knownBays {
				if kb == consumerBay {
					continue
				}
				if strings.Contains(strings.ToLower(it.PackageName), strings.ToLower(kb)) {
					it.ProviderBay = kb
					it.External = false
					break
				}
			}
			all = append(all, it)
		}
	}
	sort.Slice(all, func(i, j int) bool {
		if all[i].Ecosystem != all[j].Ecosystem {
			return all[i].Ecosystem < all[j].Ecosystem
		}
		return all[i].PackageName < all[j].PackageName
	})
	return all, nil
}

func (s *scanner) ScanAllRegistered() ([]discseam.Proposal, error) {
	bays, err := s.policy.ListBays()
	if err != nil {
		return nil, err
	}
	known := make([]string, 0, len(bays))
	for _, b := range bays {
		known = append(known, b.ID)
	}
	var all []discseam.Proposal
	for _, b := range bays {
		if b.RepoPath == "" {
			continue
		}
		props, _ := s.ScanDir(b.ID, b.RepoPath, known)
		all = append(all, props...)
	}
	return all, nil
}

type npmParser struct{}

func (npmParser) Ecosystem() string { return "npm" }
func (npmParser) ParseDir(dir string) ([]discseam.Proposal, error) {
	b, err := os.ReadFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return nil, err
	}
	var pkg struct {
		Dependencies    map[string]string `json:"dependencies"`
		DevDependencies map[string]string `json:"devDependencies"`
	}
	if err := json.Unmarshal(b, &pkg); err != nil {
		return nil, err
	}
	var out []discseam.Proposal
	for k, v := range pkg.Dependencies {
		out = append(out, discseam.Proposal{PackageName: k, VersionSpec: v, SourceFile: "package.json", Ecosystem: "npm"})
	}
	for k, v := range pkg.DevDependencies {
		out = append(out, discseam.Proposal{PackageName: k, VersionSpec: v, SourceFile: "package.json", Ecosystem: "npm"})
	}
	return out, nil
}

type goModParser struct{}

func (goModParser) Ecosystem() string { return "gomod" }
func (goModParser) ParseDir(dir string) ([]discseam.Proposal, error) {
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return nil, err
	}
	reqRe := regexp.MustCompile(`^\s*(?:require\s+)?([a-zA-Z0-9._\-/]+)\s+(v[0-9][^\s]*)`)
	var out []discseam.Proposal
	for _, line := range strings.Split(string(b), "\n") {
		if strings.Contains(line, "// indirect") {
			continue
		}
		if m := reqRe.FindStringSubmatch(line); len(m) == 3 && !strings.HasPrefix(m[1], "go") {
			out = append(out, discseam.Proposal{PackageName: m[1], VersionSpec: m[2], SourceFile: "go.mod", Ecosystem: "gomod"})
		}
	}
	return out, nil
}

type cargoParser struct{}

func (cargoParser) Ecosystem() string { return "cargo" }
func (cargoParser) ParseDir(dir string) ([]discseam.Proposal, error) {
	b, err := os.ReadFile(filepath.Join(dir, "Cargo.toml"))
	if err != nil {
		return nil, err
	}
	inDeps := false
	depRe := regexp.MustCompile(`^\s*([a-zA-Z0-9_\-]+)\s*=\s*"([^"]+)"`)
	var out []discseam.Proposal
	for _, line := range strings.Split(string(b), "\n") {
		trim := strings.TrimSpace(line)
		if strings.HasPrefix(trim, "[") {
			inDeps = trim == "[dependencies]"
			continue
		}
		if inDeps {
			if m := depRe.FindStringSubmatch(trim); len(m) == 3 {
				out = append(out, discseam.Proposal{PackageName: m[1], VersionSpec: m[2], SourceFile: "Cargo.toml", Ecosystem: "cargo"})
			}
		}
	}
	return out, nil
}
