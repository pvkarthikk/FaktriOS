// Package tstypes implements the offline TypeScript exported types contract adapter plugging into contract.registry (G2, AC-4.16).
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
)

type tsProp struct {
	Optional bool
	Type     string
}

func parseTS(data []byte) (map[string]map[string]tsProp, error) {
	exports := map[string]map[string]tsProp{}
	cur := ""
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.SplitN(raw, "//", 2)[0]
		if m := tsIfaceRe.FindStringSubmatch(line); len(m) == 2 {
			cur = m[1]
			exports[cur] = map[string]tsProp{}
			continue
		}
		if cur != "" {
			if strings.Contains(line, "}") {
				cur = ""
				continue
			}
			if p := tsPropRe.FindStringSubmatch(line); len(p) == 4 {
				exports[cur][p[1]] = tsProp{Optional: p[2] == "?", Type: strings.TrimSpace(p[3])}
			}
		}
	}
	if len(exports) == 0 {
		return nil, fmt.Errorf("no exported TypeScript interfaces or object types found")
	}
	return exports, nil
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
	for name, bProps := range base {
		cProps, ok := cand[name]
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
	for name := range cand {
		if _, existed := base[name]; !existed {
			rep.Additive = append(rep.Additive, cseam.Change{
				Kind: "export_added", Severity: "additive", Location: name,
				Message: fmt.Sprintf("exported TypeScript type %s added", name),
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
