// Package rulessecurity implements the Sealed security rules plugin hooking
// manifest/validate with Prepend: true (Q4, S2, S4, S11, S14, S15).
package rulessecurity

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	hseam "github.com/pvkarthikk/FaktriOS/internal/seams/harness"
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

func isBuiltinHarness(name string) bool {
	return hseam.IsBuiltinStageHarness(name)
}

func isDeterministicVerifyHarness(man *m.Manifest, harnessRef string) (bool, string) {
	if h, declared := man.Harnesses[harnessRef]; declared {
		switch h.Type {
		case "shell", "docker":
			return true, h.Type
		case "custom":
			if h.Agentic == nil || !*h.Agentic {
				return true, h.Type
			}
			return false, "custom (agentic: true)"
		default:
			return false, h.Type
		}
	}
	if harnessRef == "shell" || harnessRef == "docker" {
		return true, harnessRef
	}
	return false, harnessRef
}

var (
	cronMonthNames = map[string]bool{"JAN": true, "FEB": true, "MAR": true, "APR": true, "MAY": true, "JUN": true, "JUL": true, "AUG": true, "SEP": true, "OCT": true, "NOV": true, "DEC": true}
	cronDOWNames   = map[string]bool{"SUN": true, "MON": true, "TUE": true, "WED": true, "THU": true, "FRI": true, "SAT": true}
)

func validCronValue(tok string, minV, maxV int, names map[string]bool) bool {
	if tok == "" {
		return false
	}
	if names != nil && names[strings.ToUpper(tok)] {
		return true
	}
	n, err := strconv.Atoi(tok)
	if err != nil {
		return false
	}
	return n >= minV && n <= maxV
}

func validCronField(field string, minV, maxV int, names map[string]bool) bool {
	if field == "" {
		return false
	}
	for _, part := range strings.Split(field, ",") {
		if part == "" {
			return false
		}
		stepSplit := strings.Split(part, "/")
		if len(stepSplit) > 2 {
			return false
		}
		base := stepSplit[0]
		if len(stepSplit) == 2 {
			step, err := strconv.Atoi(stepSplit[1])
			if err != nil || step <= 0 || step > maxV-minV+1 {
				return false
			}
		}
		if base == "*" {
			continue
		}
		rangeSplit := strings.Split(base, "-")
		if len(rangeSplit) == 1 {
			if !validCronValue(rangeSplit[0], minV, maxV, names) {
				return false
			}
			continue
		}
		if len(rangeSplit) == 2 {
			if !validCronValue(rangeSplit[0], minV, maxV, names) || !validCronValue(rangeSplit[1], minV, maxV, names) {
				return false
			}
			continue
		}
		return false
	}
	return true
}

func validateCronSchedule(sched string) error {
	fields := strings.Fields(strings.TrimSpace(sched))
	if len(fields) != 5 {
		return fmt.Errorf("cron schedule %q must be a standard 5-field expression (got %d fields)", sched, len(fields))
	}
	specs := []struct {
		name  string
		minV  int
		maxV  int
		names map[string]bool
	}{
		{"minute", 0, 59, nil},
		{"hour", 0, 23, nil},
		{"day-of-month", 1, 31, nil},
		{"month", 1, 12, cronMonthNames},
		{"day-of-week", 0, 7, cronDOWNames},
	}
	for i, sp := range specs {
		if !validCronField(fields[i], sp.minV, sp.maxV, sp.names) {
			return fmt.Errorf("cron schedule %q has invalid %s field %q", sched, sp.name, fields[i])
		}
	}
	return nil
}

func applyRules(req *m.ValidateRequest) {
	lm := req.Manifest
	addErr := func(rule, path, msg string) {
		req.Diagnostics = append(req.Diagnostics, m.Diagnostic{Rule: rule, Path: path, Message: msg, Severity: "error"})
	}

	// Q4 / SPEC-14: reject removed policy.max_concurrent_runs and legacy concurrency keys.
	if policyMap, ok := lm.Raw["policy"].(map[string]any); ok {
		if _, exists := policyMap["max_concurrent_runs"]; exists {
			addErr("Q4", "$.policy.max_concurrent_runs", "policy.max_concurrent_runs was removed; configure bay.assembly_lines.max_lines instead")
		}
		if _, exists := policyMap["concurrency"]; exists {
			addErr("Q4", "$.policy.concurrency", "policy.concurrency was removed; configure bay.assembly_lines.max_lines instead")
		}
	}
	if _, exists := lm.Raw["concurrency"]; exists {
		addErr("Q4", "$.concurrency", "top-level concurrency was removed; configure bay.assembly_lines.max_lines instead")
	}
	// SPEC-22: reject nested bay.triggers / bay.inputs with clear migration hints (and note conflict with top-level).
	if bayMap, ok := lm.Raw["bay"].(map[string]any); ok {
		if _, exists := bayMap["concurrency"]; exists {
			addErr("Q4", "$.bay.concurrency", "bay.concurrency was removed; configure bay.assembly_lines.max_lines instead")
		}
		if _, exists := bayMap["triggers"]; exists {
			if _, topExists := lm.Raw["triggers"]; topExists {
				addErr("triggers", "$.bay.triggers", "conflicting nested bay.triggers and top-level triggers; remove bay.triggers and use top-level triggers only")
			} else {
				addErr("triggers", "$.bay.triggers", "bay.triggers is invalid; move triggers to top-level triggers")
			}
		}
		if _, exists := bayMap["inputs"]; exists {
			if _, topExists := lm.Raw["inputs"]; topExists {
				addErr("inputs", "$.bay.inputs", "conflicting nested bay.inputs and top-level inputs; remove bay.inputs and use top-level inputs only")
			} else {
				addErr("inputs", "$.bay.inputs", "bay.inputs is invalid; move inputs to top-level inputs")
			}
		}
	}

	// F21: in-place workspaces forbid max_lines > 1 and default_mode: parallel.
	if lm.Manifest.Bay.Workspace != nil && lm.Manifest.Bay.Workspace.Strategy == "in-place" && lm.Manifest.Bay.AssemblyLines != nil {
		if lm.Manifest.Bay.AssemblyLines.MaxLines > 1 {
			addErr("F21", "$.bay.assembly_lines.max_lines", "workspace.strategy 'in-place' forbids assembly_lines.max_lines > 1")
		}
		if lm.Manifest.Bay.AssemblyLines.DefaultMode == "parallel" {
			addErr("F21", "$.bay.assembly_lines.default_mode", "workspace.strategy 'in-place' forbids assembly_lines.default_mode 'parallel'")
		}
	}

	// Item 02: reject self-dependency (local or local-factory/<bay-id>).
	bayID := lm.Manifest.Bay.ID
	for i, dep := range lm.Manifest.Deps {
		if dep.Bay != "" && bayID != "" && (dep.Bay == bayID || dep.Bay == "local-factory/"+bayID) {
			addErr("deps", fmt.Sprintf("$.deps[%d].bay", i), fmt.Sprintf("bay %q cannot depend on itself", bayID))
		}
	}

	// SPEC-03: Validate deps_sync.wait_for aliases resolve and reject notify-only wait_for aliases.
	if lm.Manifest.DepsSync != nil && lm.Manifest.DepsSync.Strategy == "all" {
		for i, alias := range lm.Manifest.DepsSync.WaitFor {
			matched := false
			var dep m.Dependency
			for _, d := range lm.Manifest.Deps {
				if (d.Alias != "" && d.Alias == alias) || (d.Bay != "" && d.Bay == alias) {
					matched = true
					dep = d
					break
				}
			}
			if !matched {
				addErr("deps_sync", fmt.Sprintf("$.deps_sync.wait_for[%d]", i), fmt.Sprintf("wait_for alias %q does not match any entry in deps[]", alias))
				continue
			}
			// Reject if every subscribed release/deploy event resolves to mode: notify.
			events := dep.On
			if len(events) == 0 {
				events = []string{"release"}
			}
			hasActive := false
			hasSub := false
			for _, ev := range events {
				if ev == "release" || ev == "deploy" {
					hasSub = true
					if dep.EffectiveMode(ev) != "notify" {
						hasActive = true
					}
				}
			}
			if hasSub && !hasActive {
				addErr("deps_sync", fmt.Sprintf("$.deps_sync.wait_for[%d]", i), fmt.Sprintf("wait_for alias %q is notify-only and cannot satisfy deps_sync.strategy 'all'", alias))
			}
		}
	}

	// Item 02: reject duplicate trigger IDs and require valid 5-field cron expressions.
	seenTriggers := map[string]bool{}
	for i, tr := range lm.Manifest.Triggers {
		if tr.ID != "" {
			if seenTriggers[tr.ID] {
				addErr("triggers", fmt.Sprintf("$.triggers[%d].id", i), fmt.Sprintf("duplicate trigger id %q", tr.ID))
			}
			seenTriggers[tr.ID] = true
		}
		sched := strings.TrimSpace(tr.Schedule)
		if tr.Type == "cron" && sched == "" {
			addErr("triggers", fmt.Sprintf("$.triggers[%d].schedule", i), fmt.Sprintf("cron trigger %q requires a 5-field schedule expression", tr.ID))
		} else if sched != "" {
			if err := validateCronSchedule(sched); err != nil {
				addErr("triggers", fmt.Sprintf("$.triggers[%d].schedule", i), err.Error())
			}
		}
	}
	if lm.Manifest.Notifications != nil && lm.Manifest.Notifications.DailyDigest != nil {
		if sched, ok := lm.Manifest.Notifications.DailyDigest["schedule"].(string); ok && strings.TrimSpace(sched) != "" {
			if err := validateCronSchedule(sched); err != nil {
				addErr("triggers", "$.notifications.daily_digest.schedule", err.Error())
			}
		}
	}

	// S2: forbidden dynamic interpolation in command/prompt.
	for i, st := range lm.Manifest.Flow {
		if hit := s2InterpRe.FindString(st.Command); hit != "" {
			addErr("S2", fmt.Sprintf("$.flow[%d].command", i), fmt.Sprintf("forbidden interpolation %q in command; read .faktri/run-context/inputs.json instead", hit))
		}
		for j, arg := range st.Argv {
			if hit := s2InterpRe.FindString(arg); hit != "" {
				addErr("S2", fmt.Sprintf("$.flow[%d].argv[%d]", i, j), fmt.Sprintf("forbidden interpolation %q in argv; read .faktri/run-context/inputs.json instead", hit))
			}
		}
		if hit := s2InterpRe.FindString(st.Prompt); hit != "" {
			addErr("S2", fmt.Sprintf("$.flow[%d].prompt", i), fmt.Sprintf("forbidden interpolation %q in prompt; read .faktri/run-context/inputs.json instead", hit))
		}
	}

	// S4: verify allow_failure: false, deterministic verify harness, missing harness, acyclic flow, transitive verify ancestor.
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
		// Item 02: verify stage harness reference exists (declared or built-in).
		_, declared := man.Harnesses[st.Harness]
		exists := declared || isBuiltinHarness(st.Harness)
		if st.Harness == "" || !exists {
			diags = append(diags, m.Diagnostic{Rule: "harness", Path: fmt.Sprintf("$.flow[%d].harness", i), Message: fmt.Sprintf("stage %q references undeclared harness %q", st.ID, st.Harness), Severity: "error"})
		} else if st.Role == "verify" {
			// Item 01 (S4): role: verify MUST resolve to a deterministic harness type.
			if ok, resolvedType := isDeterministicVerifyHarness(man, st.Harness); !ok {
				diags = append(diags, m.Diagnostic{Rule: "S4", Path: fmt.Sprintf("$.flow[%d].harness", i), Message: fmt.Sprintf("verify stage %q must use a deterministic harness (shell, docker, or custom with agentic: false); %q resolves to %q", st.ID, st.Harness, resolvedType), Severity: "error"})
			}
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
	effectiveIso := "container"
	sbImage := ""
	if man.Bay.Workspace != nil && man.Bay.Workspace.Sandbox != nil {
		sb := man.Bay.Workspace.Sandbox
		if sb.Isolation != "" {
			effectiveIso = sb.Isolation
		}
		sbImage = sb.Image
	}
	if effectiveIso == "none" {
		diags = append(diags, m.Diagnostic{Rule: "S3", Path: "$.bay.workspace.sandbox.isolation", Message: "isolation: none is forbidden by default; use container (with digest-pinned image) or os-sandbox (S3 admin exception allow_unsandboxed_agents is disabled by default)", Severity: "error"})
	} else if effectiveIso == "container" || sbImage != "" {
		if !sha256DigestRe.MatchString(sbImage) {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: "$.bay.workspace.sandbox.image", Message: fmt.Sprintf("effective container isolation requires a digest-pinned bay.workspace.sandbox.image (@sha256:<64-hex>), got %q", sbImage), Severity: "error"})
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
		if !hseam.IsSupportedManifestHarnessType(h.Type) {
			diags = append(diags, m.Diagnostic{Rule: "S14", Path: "$.harnesses." + name + ".type", Message: fmt.Sprintf("unsupported harness type %q (supported: %s)", h.Type, strings.Join(hseam.SupportedManifestHarnessTypes, ", ")), Severity: "error"})
		}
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
