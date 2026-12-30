// Package protobuf implements the offline protobuf contract adapter plugging into contract.registry (G2, AC-4.16).
package protobuf

import (
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
)

// Plugin registers the "protobuf" adapter on contract.registry with zero edits to core.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "contract/protobuf" }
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

func (adapter) Kind() string { return "protobuf" }

var (
	msgRe   = regexp.MustCompile(`^\s*message\s+([A-Za-z0-9_]+)\s*\{`)
	fieldRe = regexp.MustCompile(`^\s*(optional|repeated|required)?\s*([A-Za-z0-9_.]+)\s+([A-Za-z0-9_]+)\s*=\s*(\d+)\s*;`)
)

type protoField struct {
	Cardinality string
	Type        string
	Name        string
	Num         string
}

func parseProto(data []byte) (map[string]map[string]protoField, error) {
	msgs := map[string]map[string]protoField{}
	cur := ""
	depth := 0
	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.SplitN(rawLine, "//", 2)[0]
		if m := msgRe.FindStringSubmatch(line); len(m) == 2 {
			cur = m[1]
			msgs[cur] = map[string]protoField{}
			depth = 1
			continue
		}
		if cur != "" {
			if strings.Contains(line, "}") {
				depth--
				if depth <= 0 {
					cur = ""
				}
				continue
			}
			if f := fieldRe.FindStringSubmatch(line); len(f) == 5 {
				card := strings.TrimSpace(f[1])
				if card == "" {
					card = "singular"
				}
				msgs[cur][f[3]] = protoField{Cardinality: card, Type: f[2], Name: f[3], Num: f[4]}
			}
		}
	}
	if len(msgs) == 0 {
		return nil, fmt.Errorf("no protobuf message definitions found")
	}
	return msgs, nil
}

func (adapter) ValidateFile(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	_, err = parseProto(b)
	return err
}

func diffProtoBytes(baseB, candB []byte) (cseam.DiffReport, error) {
	base, err := parseProto(baseB)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	cand, err := parseProto(candB)
	if err != nil {
		return cseam.DiffReport{}, err
	}
	rep := cseam.DiffReport{Compatible: true}
	for msg, bFields := range base {
		cFields, ok := cand[msg]
		if !ok {
			rep.Compatible = false
			rep.Breaking = append(rep.Breaking, cseam.Change{
				Kind: "message_removed", Severity: "breaking", Location: msg,
				Message: fmt.Sprintf("protobuf message %s removed", msg),
			})
			continue
		}
		for fname, bf := range bFields {
			cf, ok := cFields[fname]
			if !ok {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "field_removed", Severity: "breaking", Location: msg + "." + fname,
					Message: fmt.Sprintf("field %s.%s (#%s) removed", msg, fname, bf.Num),
				})
				continue
			}
			if cf.Cardinality != bf.Cardinality {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "field_cardinality_changed", Severity: "breaking", Location: msg + "." + fname,
					Message: fmt.Sprintf("field %s.%s changed cardinality from %s to %s", msg, fname, bf.Cardinality, cf.Cardinality),
				})
			}
			if cf.Num != bf.Num || cf.Type != bf.Type {
				rep.Compatible = false
				rep.Breaking = append(rep.Breaking, cseam.Change{
					Kind: "field_changed", Severity: "breaking", Location: msg + "." + fname,
					Message: fmt.Sprintf("field %s.%s changed from %s=%s to %s=%s", msg, fname, bf.Type, bf.Num, cf.Type, cf.Num),
				})
			}
		}
		for fname := range cFields {
			if _, existed := bFields[fname]; !existed {
				rep.Additive = append(rep.Additive, cseam.Change{
					Kind: "field_added", Severity: "additive", Location: msg + "." + fname,
					Message: fmt.Sprintf("field %s.%s added", msg, fname),
				})
			}
		}
	}
	for msg := range cand {
		if _, existed := base[msg]; !existed {
			rep.Additive = append(rep.Additive, cseam.Change{
				Kind: "message_added", Severity: "additive", Location: msg,
				Message: fmt.Sprintf("protobuf message %s added", msg),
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
	return diffProtoBytes(b1, b2)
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
	return diffProtoBytes(b1, b2)
}
