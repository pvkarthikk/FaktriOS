// Package graphql implements the offline GraphQL SDL contract adapter plugging into contract.registry (G2, P1.19).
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
	gqlTypeRe  = regexp.MustCompile(`^\s*(type|input|interface)\s+([A-Za-z0-9_]+)[^{]*\{`)
	gqlFieldRe = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)(?:\(([^)]*)\))?\s*:\s*([A-Za-z0-9_\[\]!]+)(?:\s*=\s*([^#\s]+))?`)
	gqlArgRe   = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)\s*:\s*([A-Za-z0-9_\[\]!]+)(?:\s*=\s*(.+))?$`)
)

type gqlArg struct {
	Type       string
	HasDefault bool
}

type gqlField struct {
	Type       string
	HasDefault bool
	Args       map[string]gqlArg
}

type gqlTypeDef struct {
	Kind   string
	Fields map[string]gqlField
}

func parseArgs(raw string) map[string]gqlArg {
	out := map[string]gqlArg{}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return out
	}
	for _, part := range strings.Split(raw, ",") {
		p := strings.TrimSpace(part)
		if m := gqlArgRe.FindStringSubmatch(p); len(m) >= 3 {
			out[m[1]] = gqlArg{
				Type:       strings.TrimSpace(m[2]),
				HasDefault: len(m) >= 4 && strings.TrimSpace(m[3]) != "",
			}
		}
	}
	return out
}

func parseGQL(data []byte) (map[string]gqlTypeDef, error) {
	types := map[string]gqlTypeDef{}
	cur := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.SplitN(raw, "#", 2)[0]
		if m := gqlTypeRe.FindStringSubmatch(line); len(m) == 3 {
			cur = m[2]
			types[cur] = gqlTypeDef{Kind: m[1], Fields: map[string]gqlField{}}
			continue
		}
		if cur != "" {
			if strings.Contains(line, "}") {
				cur = ""
				continue
			}
			if f := gqlFieldRe.FindStringSubmatch(line); len(f) >= 4 {
				td := types[cur]
				td.Fields[f[1]] = gqlField{
					Type:       strings.TrimSpace(f[3]),
					HasDefault: len(f) >= 5 && strings.TrimSpace(f[4]) != "",
					Args:       parseArgs(f[2]),
				}
				types[cur] = td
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
	for tname, bt := range base {
		ct, ok := cand[tname]
		if !ok {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "type_removed", Severity: "breaking", Location: tname,
				Message: fmt.Sprintf("GraphQL %s %s removed", bt.Kind, tname),
			})
			continue
		}
		for fname, bf := range bt.Fields {
			cf, ok := ct.Fields[fname]
			if !ok {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "field_removed", Severity: "breaking", Location: tname + "." + fname,
					Message: fmt.Sprintf("GraphQL field %s.%s removed", tname, fname),
				})
				continue
			}
			if cf.Type != bf.Type {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "field_type_changed", Severity: "breaking", Location: tname + "." + fname,
					Message: fmt.Sprintf("GraphQL field %s.%s changed type %s -> %s", tname, fname, bf.Type, cf.Type),
				})
			}
			// P1.19: Detect argument removals, argument type changes, and new required arguments.
			for aname, ba := range bf.Args {
				ca, ok := cf.Args[aname]
				if !ok {
					rep.Compatible = false
					rep.Breaking = append(rep.Breaking, cseam.Change{
						Kind: "argument_removed", Severity: "breaking", Location: fmt.Sprintf("%s.%s(%s)", tname, fname, aname),
						Message: fmt.Sprintf("GraphQL argument %s.%s(%s) removed", tname, fname, aname),
					})
					continue
				}
				if ca.Type != ba.Type {
					rep.Compatible = false
					rep.Breaking = append(rep.Breaking, cseam.Change{
						Kind: "argument_type_changed", Severity: "breaking", Location: fmt.Sprintf("%s.%s(%s)", tname, fname, aname),
						Message: fmt.Sprintf("GraphQL argument %s.%s(%s) changed type %s -> %s", tname, fname, aname, ba.Type, ca.Type),
					})
				}
			}
			for aname, ca := range cf.Args {
				if _, existed := bf.Args[aname]; !existed {
					if strings.HasSuffix(ca.Type, "!") && !ca.HasDefault {
						rep.Compatible = false
						rep.Breaking = append(rep.Breaking, cseam.Change{
							Kind: "required_argument_added", Severity: "breaking", Location: fmt.Sprintf("%s.%s(%s)", tname, fname, aname),
							Message: fmt.Sprintf("new required GraphQL argument %s.%s(%s: %s) added", tname, fname, aname, ca.Type),
						})
					} else {
						rep.Additive = append(rep.Additive, cseam.Change{
							Kind: "argument_added", Severity: "additive", Location: fmt.Sprintf("%s.%s(%s)", tname, fname, aname),
							Message: fmt.Sprintf("optional GraphQL argument %s.%s(%s: %s) added", tname, fname, aname, ca.Type),
						})
					}
				}
			}
		}
		for fname, cf := range ct.Fields {
			if _, existed := bt.Fields[fname]; !existed {
				// P1.19: Adding a non-null field without a default to an input type is breaking!
				if ct.Kind == "input" && strings.HasSuffix(cf.Type, "!") && !cf.HasDefault {
					rep.Compatible = false
					rep.Breaking = append(rep.Breaking, cseam.Change{
						Kind: "required_input_field_added", Severity: "breaking", Location: tname + "." + fname,
						Message: fmt.Sprintf("new required input field %s.%s: %s added", tname, fname, cf.Type),
					})
				} else {
					rep.Additive = append(rep.Additive, cseam.Change{
						Kind: "field_added", Severity: "additive", Location: tname + "." + fname,
						Message: fmt.Sprintf("GraphQL field %s.%s added", tname, fname),
					})
				}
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
