// Package graphql implements the offline GraphQL SDL contract adapter plugging into contract.registry (G2, AC-4.16).
package graphql

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
)

// Plugin registers the "graphql" adapter on contract.registry with zero edits to core.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "contract/graphql" }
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

func (adapter) Kind() string { return "graphql" }

var (
	gqlTypeRe  = regexp.MustCompile(`^\s*(?:type|input|interface)\s+([A-Za-z0-9_]+)[^{]*\{`)
	gqlFieldRe = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)(?:\([^)]*\))?\s*:\s*([A-Za-z0-9_\[\]!]+)`)
)

func parseGQL(data []byte) (map[string]map[string]string, error) {
	types := map[string]map[string]string{}
	cur := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.SplitN(raw, "#", 2)[0]
		if m := gqlTypeRe.FindStringSubmatch(line); len(m) == 2 {
			cur = m[1]
			types[cur] = map[string]string{}
			continue
		}
		if cur != "" {
			if strings.Contains(line, "}") {
				cur = ""
				continue
			}
			if f := gqlFieldRe.FindStringSubmatch(line); len(f) == 3 {
				types[cur][f[1]] = f[2]
			}
		}
	}
	if len(types) == 0 {
		return nil, fmt.Errorf("no GraphQL type definitions found")
	}
	return types, nil
}

func (adapter) ValidateFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = parseGQL(b)
	return err
}

func diffGQLBytes(b1, b2 []byte) (cseam.DiffReport, error) {
	base, err := parseGQL(b1)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	cand, err := parseGQL(b2)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	rep := cseam.DiffReport{Compatible: true}
	for tname, bf := range base {
		cf, ok := cand[tname]
		if !ok {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "type_removed", Severity: "breaking", Location: tname,
				Message: fmt.Sprintf("GraphQL type %s removed", tname),
			})
			continue
		}
		for fname, btype := range bf {
			ctype, ok := cf[fname]
			if !ok {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "field_removed", Severity: "breaking", Location: tname + "." + fname,
					Message: fmt.Sprintf("GraphQL field %s.%s removed", tname, fname),
				})
				continue
			}
			if ctype != btype {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "field_type_changed", Severity: "breaking", Location: tname + "." + fname,
					Message: fmt.Sprintf("GraphQL field %s.%s changed type %s -> %s", tname, fname, btype, ctype),
				})
			}
		}
		for fname := range cf {
			if _, existed := bf[fname]; !existed {
				rep.Additive = append(rep.Additive, cseam.Change{
					Kind: "field_added", Severity: "additive", Location: tname + "." + fname,
					Message: fmt.Sprintf("GraphQL field %s.%s added", tname, fname),
				})
			}
		}
	}
	for tname := range cand {
		if _, existed := base[tname]; !existed {
			rep.Additive = append(rep.Additive, cseam.Change{
				Kind: "type_added", Severity: "additive", Location: tname,
				Message: fmt.Sprintf("GraphQL type %s added", tname),
			})
		}
	}
	return rep, nil
}

func (adapter) DiffFiles(basePath, candPath string) (cseam.DiffReport, error) {
	b1, err := os.ReadFile(basePath)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	b2, err := os.ReadFile(candPath)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	return diffGQLBytes(b1, b2)
}

func (adapter) DiffGitRef(repoDir, ref, relPath, candPath string) (cseam.DiffReport, error) {
	cmd := exec.Command("git", "show", fmt.Sprintf("%s:%s", ref, relPath))
	cmd.Dir = repoDir
	b1, err := cmd.Output()
	if err != nil {
		return cseam.DiffReport{}, err
	}
	b2, err := os.ReadFile(candPath)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	return diffGQLBytes(b1, b2)
}
