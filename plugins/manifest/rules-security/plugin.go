// Package rulessecurity implements the Sealed security rules plugin hooking
// manifest/validate with Prepend: true (Q4, S2, S4, S11, S14, S15).
package rulessecurity

import (
	"fmt"
	"regexp"
	"sort"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	m "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

var (
	s2InterpRe     = regexp.MustCompile(`\$\{\s*(inputs|deps|trigger)\b[^}]*\}`)
	sha256DigestRe = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	pluginSHA256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Plugin is a SealedPlugin enforcing mandatory security invariants.
var Plugin cordis.SealedPlugin = plugin{}

type plugin struct{}

func (plugin) Name() string             { return "manifest/rules-security" }
func (plugin) Inject() []cordis.Dependency { return nil }
func (plugin) Sealed() bool             { return true }

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Waterfall(m.EventValidate, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		req := payload.(*m.ValidateRequest)
		applyRules(req)
		return next(req)
	}, cordis.ListenerOptions{Prepend: true})
	return err
}

func applyRules(req *m.ValidateRequest) {
	lm := req.Manifest
	addErr := func(rule, path, msg string) {
		req.Diagnostics = append(req.Diagnostics, m.Diagnostic{Rule: rule, Path: path, Message: msg, Severity: "error"})
	}

	// Q4: reject removed policy.max_concurrent_runs.
	if policyMap, ok := lm.Raw["policy"].(map[string]any); ok {
		if _, exists := policyMap["max_concurrent_runs"]; exists {
			addErr("Q4", "$.policy.max_concurrent_runs", "policy.max_concurrent_runs was removed; configure bay.assembly_lines.max_lines instead")
		}
	}

	// S2: forbidden dynamic interpolation in command/prompt.
	for i, st := range lm.Manifest.Flow {
		if hit := s2InterpRe.FindString(st.Command); hit != "" {
			addErr("S2", fmt.Sprintf("$.flow[%d].command", i), fmt.Sprintf("forbidden interpolation %q in command; read .faktri/run-context/inputs.json instead", hit))
		}
		if hit := s2InterpRe.FindString(st.Prompt); hit != "" {
			addErr("S2", fmt.Sprintf("$.flow[%d].prompt", i), fmt.Sprintf("forbidden interpolation %q in prompt; read .faktri/run-context/inputs.json instead", hit))
		}
	}

	// S4: verify allow_failure: false, acyclic flow, transitive verify ancestor.
	req.Diagnostics = append(req.Diagnostics, checkFlowRules(&lm.Manifest)...)

	// S14: digest-pinned images, plugin_sha256, harness allowlist.
	req.Diagnostics = append(req.Diagnostics, checkPinningRules(&lm.Manifest)...)

	// S15: path containment & symlink escape checks.
	req.Diagnostics = append(req.Diagnostics, checkPathContainment(lm)...)

	// S11 warning in strict mode.
	if req.Options.Strict {
		if lm.Manifest.Policy == nil || (lm.Manifest.Policy.RedactSecrets != nil && !*lm.Manifest.Policy.RedactSecrets) {
			req.Diagnostics = append(req.Diagnostics, m.Diagnostic{
				Rule:     "S11",
				Path:     "$.policy.redact_secrets",
				Message:  "strict mode requires policy.redact_secrets: true",
				Severity: "warning",
			})
		}
	}
}

func checkFlowRules(man *m.Manifest) []m.Diagnostic {
	var diags []m.Diagnostic
	byID := make(map[string]m.Stage, len(man.Flow))
	for i, st := range man.Flow {
		if st.ID != "" {
			if _, dup := byID[st.ID]; dup {
				diags = append(diags, m.Diagnostic{Rule: "flow", Path: fmt.Sprintf("$.flow[%d].id", i), Message: fmt.Sprintf("duplicate stage id %q", st.ID), Severity: "error"})
			}
			byID[st.ID] = st
		}
		if st.Role == "verify" && st.AllowFailure != nil && *st.AllowFailure {
			diags = append(diags, m.Diagnostic{Rule: "S4", Path: fmt.Sprintf("$.flow[%d].allow_failure", i), Message: fmt.Sprintf("verify stage %q cannot set allow_failure: true", st.ID), Severity: "error"})
		}
	}
	for i, st := range man.Flow {
		for _, depID := range st.Needs {
			if _, ok := byID[depID]; !ok {
				diags = append(diags, m.Diagnostic{Rule: "flow", Path: fmt.Sprintf("$.flow[%d].needs", i), Message: fmt.Sprintf("stage %q depends on unknown stage %q", st.ID, depID), Severity: "error"})
			}
		}
	}

	state := map[string]int{}
	hasCycle := false
	var visit func(id string)
	visit = func(id string) {
		state[id] = 1
		for _, dep := range byID[id].Needs {
			if _, ok := byID[dep]; !ok {
				continue
			}
			if state[dep] == 1 {
				hasCycle = true
				return
			}
			if state[dep] == 0 {
				visit(dep)
				if hasCycle {
					return
				}
			}
		}
		state[id] = 2
	}
	for _, st := range man.Flow {
		if st.ID != "" && state[st.ID] == 0 {
			visit(st.ID)
			if hasCycle {
				diags = append(diags, m.Diagnostic{Rule: "flow", Path: "$.flow", Message: "stage dependency cycle detected in flow", Severity: "error"})
				break
			}
		}
	}

	if !hasCycle {
		hasVerify := func(startID string) bool {
			seen := map[string]bool{}
			var dfs func(id string) bool
			dfs = func(id string) bool {
				st, ok := byID[id]
				if !ok {
					return false
				}
				for _, dep := range st.Needs {
					if seen[dep] {
						continue
					}
					seen[dep] = true
					if d, ok := byID[dep]; ok && d.Role == "verify" {
						return true
					}
					if dfs(dep) {
						return true
					}
				}
				return false
			}
			return dfs(startID)
		}
		for i, st := range man.Flow {
			if st.Role == "land" || st.Role == "release" || st.Role == "deploy" {
				if !hasVerify(st.ID) {
					diags = append(diags, m.Diagnostic{Rule: "S4", Path: fmt.Sprintf("$.flow[%d].needs", i), Message: fmt.Sprintf("%s stage %q must transitively depend on a role: verify stage", st.Role, st.ID), Severity: "error"})
				}
			}
		}
	}
	return diags
}

func checkPinningRules(man *m.Manifest) []m.Diagnostic {
	var diags []m.Diagnostic
	if man.Bay.Workspace != nil && man.Bay.Workspace.Sandbox != nil {
		sb := man.Bay.Workspace.Sandbox
		if (sb.Isolation == "container" || sb.Image != "") && !sha256DigestRe.MatchString(sb.Image) {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: "$.bay.workspace.sandbox.image", Message: fmt.Sprintf("sandbox image %q must be digest-pinned (@sha256:<64-hex>)", sb.Image), Severity: "error"})
		}
	}
	for i, st := range man.Flow {
		if st.SandboxImage != "" && !sha256DigestRe.MatchString(st.SandboxImage) {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: fmt.Sprintf("$.flow[%d].sandbox_image", i), Message: fmt.Sprintf("stage sandbox_image %q must be digest-pinned (@sha256:<64-hex>)", st.SandboxImage), Severity: "error"})
		}
	}
	allowed := map[string]bool{}
	if man.Policy != nil {
		for _, t := range man.Policy.AllowedHarnessTypes {
			allowed[t] = true
		}
	}
	names := make([]string, 0, len(man.Harnesses))
	for n := range man.Harnesses {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, name := range names {
		h := man.Harnesses[name]
		if len(allowed) > 0 && !allowed[h.Type] {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: "$.harnesses." + name + ".type", Message: fmt.Sprintf("harness type %q is not in policy.allowed_harness_types", h.Type), Severity: "error"})
		}
		if (h.Type == "docker" || h.Image != "") && !sha256DigestRe.MatchString(h.Image) {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: "$.harnesses." + name + ".image", Message: fmt.Sprintf("harness image %q must be digest-pinned (@sha256:<64-hex>)", h.Image), Severity: "error"})
		}
		if h.Type == "custom" && h.PluginSHA256 == "" {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: "$.harnesses." + name + ".plugin_sha256", Message: "custom harness requires plugin_sha256 (64 lowercase hex chars)", Severity: "error"})
		} else if h.PluginSHA256 != "" && !pluginSHA256Re.MatchString(h.PluginSHA256) {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: "$.harnesses." + name + ".plugin_sha256", Message: fmt.Sprintf("plugin_sha256 %q must be 64 lowercase hex characters", h.PluginSHA256), Severity: "error"})
		}
	}
	return diags
}

func checkPathContainment(lm *m.LoadedManifest) []m.Diagnostic {
	var diags []m.Diagnostic
	check := func(jsonPath, val string) {
		if val == "" {
			return
		}
		if err := m.CheckContainedPath(lm.Dir, val); err != nil {
			diags = append(diags, m.Diagnostic{Rule: "S15", Path: jsonPath, Message: err.Error(), Severity: "error"})
		}
	}
	man := &lm.Manifest
	if man.Bay.Repo != nil {
		check("$.bay.repo.root", man.Bay.Repo.Root)
		check("$.bay.repo.manifest_path", man.Bay.Repo.ManifestPath)
	}
	if man.Bay.Workspace != nil {
		check("$.bay.workspace.workdir", man.Bay.Workspace.Workdir)
	}
	for name, out := range man.Outputs {
		check("$.outputs."+name+".source", out.Source)
		check("$.outputs."+name+".migration_brief_file", out.MigrationBriefFile)
		if out.Adapter != nil {
			check("$.outputs."+name+".adapter.spec", out.Adapter.Spec)
		}
	}
	for i, dep := range man.Deps {
		if dep.External != nil && dep.External.Adapter != nil {
			check(fmt.Sprintf("$.deps[%d].external.adapter.spec", i), dep.External.Adapter.Spec)
		}
	}
	for i, st := range man.Flow {
		check(fmt.Sprintf("$.flow[%d].outputs_file", i), st.OutputsFile)
		if st.Produces != nil {
			check(fmt.Sprintf("$.flow[%d].produces.values_file", i), st.Produces.ValuesFile)
			for j, art := range st.Produces.Artifacts {
				check(fmt.Sprintf("$.flow[%d].produces.artifacts[%d].path", i, j), art.Path)
			}
		}
		for j, c := range st.Consumes {
			check(fmt.Sprintf("$.flow[%d].consumes[%d].mount_as", i, j), c.MountAs)
		}
	}
	return diags
}
