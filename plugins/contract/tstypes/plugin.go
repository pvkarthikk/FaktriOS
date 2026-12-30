// Package tstypes implements the offline TypeScript exported types/functions contract adapter (G2, P1.19).
package tstypes

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
)

// Plugin registers the "ts-types" adapter on contract.registry with zero edits to core.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "contract/ts-types" }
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

func (adapter) Kind() string { return "ts-types" }

var (
	tsIfaceRe = regexp.MustCompile(`^\s*export\s+(?:interface|type)\s+([A-Za-z0-9_]+)[^{]*\{`)
	tsPropRe  = regexp.MustCompile(`^\s*([A-Za-z0-9_]+)(\?)?\s*:\s*([^;]+);?`)
	tsFuncRe  = regexp.MustCompile(`^\s*export\s+(?:declare\s+)?(?:async\s+)?function\s+([A-Za-z0-9_]+)\s*\(([^)]*)\)(?:\s*:\s*([^;{]+))?`)
	tsConstRe = regexp.MustCompile(`^\s*export\s+(?:declare\s+)?const\s+([A-Za-z0-9_]+)\s*:\s*([^;=]+)`)
)

type tsProp struct {
	Optional bool
	Type     string
}

type tsFunc struct {
	Params string
	Return string
}

type tsModule struct {
	Types  map[string]map[string]tsProp
	Funcs  map[string]tsFunc
	Consts map[string]string
}

func parseTS(data []byte) (tsModule, error) {
	mod := tsModule{
		Types:  map[string]map[string]tsProp{},
		Funcs:  map[string]tsFunc{},
		Consts: map[string]string{},
	}
	cur := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.SplitN(raw, "//", 2)[0]
		if cur != "" {
			if strings.Contains(line, "}") {
				cur = ""
				continue
			}
			if p := tsPropRe.FindStringSubmatch(line); len(p) == 4 {
				mod.Types[cur][p[1]] = tsProp{Optional: p[2] == "?", Type: strings.TrimSpace(p[3])}
			}
			continue
		}
		if m := tsIfaceRe.FindStringSubmatch(line); len(m) == 2 {
			cur = m[1]
			mod.Types[cur] = map[string]tsProp{}
			continue
		}
		if fn := tsFuncRe.FindStringSubmatch(line); len(fn) >= 3 {
			ret := ""
			if len(fn) >= 4 {
				ret = strings.TrimSpace(fn[3])
			}
			mod.Funcs[fn[1]] = tsFunc{
				Params: strings.Join(strings.Fields(fn[2]), " "),
				Return: ret,
			}
			continue
		}
		if c := tsConstRe.FindStringSubmatch(line); len(c) == 3 {
			mod.Consts[c[1]] = strings.TrimSpace(c[2])
		}
	}
	if len(mod.Types) == 0 && len(mod.Funcs) == 0 && len(mod.Consts) == 0 {
		return mod, fmt.Errorf("no exported TypeScript interfaces, types, functions, or constants found")
	}
	return mod, nil
}

func (adapter) ValidateFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = parseTS(b)
	return err
}

func diffTSBytes(b1, b2 []byte) (cseam.DiffReport, error) {
	base, err := parseTS(b1)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	cand, err := parseTS(b2)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	rep := cseam.DiffReport{Compatible: true}
	for name, bProps := range base.Types {
		cProps, ok := cand.Types[name]
		if !ok {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "export_removed", Severity: "breaking", Location: name,
				Message: fmt.Sprintf("exported TypeScript type %s removed", name),
			})
			continue
		}
		for pname, bp := range bProps {
			cp, ok := cProps[pname]
			if !ok {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "property_removed", Severity: "breaking", Location: name + "." + pname,
					Message: fmt.Sprintf("property %s.%s removed", name, pname),
				})
				continue
			}
			if cp.Type != bp.Type || (bp.Optional && !cp.Optional) {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "property_changed", Severity: "breaking", Location: name + "." + pname,
					Message: fmt.Sprintf("property %s.%s changed type/optionality", name, pname),
				})
			}
		}
		for pname, cp := range cProps {
			if _, existed := bProps[pname]; !existed {
				if !cp.Optional {
					rep.Compatible = false
					rep.Breaking = append(rep.Breaking, cseam.Change{
						Kind: "required_property_added", Severity: "breaking", Location: name + "." + pname,
						Message: fmt.Sprintf("new required property %s.%s added", name, pname),
					})
				} else {
					rep.Additive = append(rep.Additive, cseam.Change{
						Kind: "optional_property_added", Severity: "additive", Location: name + "." + pname,
						Message: fmt.Sprintf("optional property %s.%s added", name, pname),
					})
				}
			}
		}
	}
	for name := range cand.Types {
		if _, existed := base.Types[name]; !existed {
			rep.Additive = append(rep.Additive, cseam.Change{
				Kind: "export_added", Severity: "additive", Location: name,
				Message: fmt.Sprintf("exported TypeScript type %s added", name),
			})
		}
	}
	// P1.19: Detect exported function removals and signature changes.
	for name, bf := range base.Funcs {
		cf, ok := cand.Funcs[name]
		if !ok {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "export_function_removed", Severity: "breaking", Location: name,
				Message: fmt.Sprintf("exported TypeScript function %s removed", name),
			})
			continue
		}
		if cf.Params != bf.Params || cf.Return != bf.Return {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "export_function_changed", Severity: "breaking", Location: name,
				Message: fmt.Sprintf("exported TypeScript function %s changed signature (%s): %s -> (%s): %s", name, bf.Params, bf.Return, cf.Params, cf.Return),
			})
		}
	}
	for name := range cand.Funcs {
		if _, existed := base.Funcs[name]; !existed {
			rep.Additive = append(rep.Additive, cseam.Change{
				Kind: "export_function_added", Severity: "additive", Location: name,
				Message: fmt.Sprintf("exported TypeScript function %s added", name),
			})
		}
	}
	for name, bt := range base.Consts {
		ct, ok := cand.Consts[name]
		if !ok {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "export_removed", Severity: "breaking", Location: name,
				Message: fmt.Sprintf("exported TypeScript const %s removed", name),
			})
			continue
		}
		if ct != bt {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "property_changed", Severity: "breaking", Location: name,
				Message: fmt.Sprintf("exported TypeScript const %s changed type %s -> %s", name, bt, ct),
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
	return diffTSBytes(b1, b2)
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
	return diffTSBytes(b1, b2)
}
