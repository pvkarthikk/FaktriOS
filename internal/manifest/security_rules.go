package manifest

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// Diagnostic represents a single validation finding on a manifest.
type Diagnostic struct {
	Rule     string `json:"rule"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	Severity string `json:"severity"` // "error" or "warning"
}

// ValidateOptions configures manifest validation checks.
type ValidateOptions struct {
	Tier   string // "" (all tiers) or "v1-core"
	Strict bool
}

var (
	// S2: forbidden dynamic interpolation of untrusted external data in command/prompt.
	s2InterpRe = regexp.MustCompile(`\$\{\s*(inputs|deps|trigger)\b[^}]*\}`)
	// S14: immutable digest-pinned image reference.
	sha256DigestRe = regexp.MustCompile(`@sha256:[0-9a-f]{64}$`)
	// S14: plugin SHA-256 hex digest.
	pluginSHA256Re = regexp.MustCompile(`^[0-9a-f]{64}$`)
	// Windows drive-letter path (e.g. C:\ or C:/).
	winAbsPathRe = regexp.MustCompile(`^[a-zA-Z]:[\\/]`)
)

// Validate runs all static checks on a LoadedManifest:
// Q4 (removed fields), Draft 2020-12 schema, S2, S4, S14, S15, and optional Q5 (v1-core tier).
func Validate(lm *LoadedManifest, opts ValidateOptions) []Diagnostic {
	var diags []Diagnostic

	// Q4: explicit migration error if removed policy.max_concurrent_runs is present.
	if policyMap, ok := lm.Raw["policy"].(map[string]any); ok {
		if _, exists := policyMap["max_concurrent_runs"]; exists {
			diags = append(diags, Diagnostic{
				Rule:     "Q4",
				Path:     "$.policy.max_concurrent_runs",
				Message:  "policy.max_concurrent_runs was removed; configure bay.assembly_lines.max_lines instead",
				Severity: "error",
			})
		}
	}

	// Authoritative Draft 2020-12 JSON Schema validation (offline, S15).
	diags = append(diags, ValidateSchema(lm.Raw)...)

	// S15: block remote $ref in inline JSON schemas.
	if lm.Manifest.Inputs != nil {
		diags = append(diags, CheckOfflineRefs("$.inputs", lm.Manifest.Inputs)...)
	}
	for name, out := range lm.Manifest.Outputs {
		if out.Schema != nil {
			diags = append(diags, CheckOfflineRefs("$.outputs."+name+".schema", out.Schema)...)
		}
	}
	for i, dep := range lm.Manifest.Deps {
		if dep.InputSchema != nil {
			diags = append(diags, CheckOfflineRefs(fmt.Sprintf("$.deps[%d].input_schema", i), dep.InputSchema)...)
		}
		for evName, ev := range dep.Events {
			if ev.InputSchema != nil {
				diags = append(diags, CheckOfflineRefs(fmt.Sprintf("$.deps[%d].events.%s.input_schema", i, evName), ev.InputSchema)...)
			}
		}
	}

	// S2: external data is never interpolated into shell commands or agent prompts.
	for i, st := range lm.Manifest.Flow {
		if m := s2InterpRe.FindString(st.Command); m != "" {
			diags = append(diags, Diagnostic{
				Rule:     "S2",
				Path:     fmt.Sprintf("$.flow[%d].command", i),
				Message:  fmt.Sprintf("forbidden interpolation %q in command; read .faktri/run-context/inputs.json instead", m),
				Severity: "error",
			})
		}
		if m := s2InterpRe.FindString(st.Prompt); m != "" {
			diags = append(diags, Diagnostic{
				Rule:     "S2",
				Path:     fmt.Sprintf("$.flow[%d].prompt", i),
				Message:  fmt.Sprintf("forbidden interpolation %q in prompt; read .faktri/run-context/inputs.json instead", m),
				Severity: "error",
			})
		}
	}

	// S4: verify allow_failure must be false; flow DAG must be valid and acyclic;
	// land/release/deploy must transitively need at least one verify stage.
	diags = append(diags, checkFlowRules(&lm.Manifest)...)

	// S14: pinned container/docker images, plugin_sha256, and harness allowlist.
	diags = append(diags, checkPinningRules(&lm.Manifest)...)

	// S15: workspace path containment (no .., absolute paths, or escaping symlinks).
	diags = append(diags, checkPathContainment(lm)...)

	// Q5: enforce v1-core tier if requested.
	if opts.Tier == "v1-core" {
		diags = append(diags, checkV1CoreTier(&lm.Manifest)...)
	}

	// Strict mode warns on missing recommended hardening.
	if opts.Strict {
		if lm.Manifest.Policy == nil || (lm.Manifest.Policy.RedactSecrets != nil && !*lm.Manifest.Policy.RedactSecrets) {
			diags = append(diags, Diagnostic{
				Rule:     "S11",
				Path:     "$.policy.redact_secrets",
				Message:  "strict mode requires policy.redact_secrets: true",
				Severity: "warning",
			})
		}
	}

	// Deterministic ordering.
	sort.Slice(diags, func(i, j int) bool {
		if diags[i].Severity != diags[j].Severity {
			return diags[i].Severity < diags[j].Severity
		}
		if diags[i].Rule != diags[j].Rule {
			return diags[i].Rule < diags[j].Rule
		}
		if diags[i].Path != diags[j].Path {
			return diags[i].Path < diags[j].Path
		}
		return diags[i].Message < diags[j].Message
	})
	return diags
}

// HasErrors reports whether any diagnostic has severity "error".
func HasErrors(diags []Diagnostic) bool {
	for _, d := range diags {
		if d.Severity == "error" {
			return true
		}
	}
	return false
}

func checkFlowRules(m *Manifest) []Diagnostic {
	var diags []Diagnostic
	byID := make(map[string]Stage, len(m.Flow))
	for i, st := range m.Flow {
		if st.ID != "" {
			if _, dup := byID[st.ID]; dup {
				diags = append(diags, Diagnostic{
					Rule:     "flow",
					Path:     fmt.Sprintf("$.flow[%d].id", i),
					Message:  fmt.Sprintf("duplicate stage id %q", st.ID),
					Severity: "error",
				})
			}
			byID[st.ID] = st
		}
		if st.Role == "verify" && st.AllowFailure != nil && *st.AllowFailure {
			diags = append(diags, Diagnostic{
				Rule:     "S4",
				Path:     fmt.Sprintf("$.flow[%d].allow_failure", i),
				Message:  fmt.Sprintf("verify stage %q cannot set allow_failure: true", st.ID),
				Severity: "error",
			})
		}
	}

	// Check stage needs references exist.
	for i, st := range m.Flow {
		for _, depID := range st.Needs {
			if _, ok := byID[depID]; !ok {
				diags = append(diags, Diagnostic{
					Rule:     "flow",
					Path:     fmt.Sprintf("$.flow[%d].needs", i),
					Message:  fmt.Sprintf("stage %q depends on unknown stage %q", st.ID, depID),
					Severity: "error",
				})
			}
		}
	}

	// Check transitive verify dependency for land/release/deploy stages (S4).
	hasVerifyAncestor := func(startID string) bool {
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
				if d, exists := byID[dep]; exists && d.Role == "verify" {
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

	// Detect cycles in flow DAG.
	state := make(map[string]int, len(m.Flow)) // 0=unvisited, 1=visiting, 2=done
	var hasCycle bool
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
	for _, st := range m.Flow {
		if st.ID != "" && state[st.ID] == 0 {
			visit(st.ID)
			if hasCycle {
				diags = append(diags, Diagnostic{
					Rule:     "flow",
					Path:     "$.flow",
					Message:  "stage dependency cycle detected in flow",
					Severity: "error",
				})
				break
			}
		}
	}

	if !hasCycle {
		for i, st := range m.Flow {
			switch st.Role {
			case "land", "release", "deploy":
				if !hasVerifyAncestor(st.ID) {
					diags = append(diags, Diagnostic{
						Rule:     "S4",
						Path:     fmt.Sprintf("$.flow[%d].needs", i),
						Message:  fmt.Sprintf("%s stage %q must transitively depend on a role: verify stage", st.Role, st.ID),
						Severity: "error",
					})
				}
			}
		}
	}

	return diags
}

func checkPinningRules(m *Manifest) []Diagnostic {
	var diags []Diagnostic

	// Sandbox image must be digest-pinned when isolation is container (or image is provided).
	if m.Bay.Workspace != nil && m.Bay.Workspace.Sandbox != nil {
		sb := m.Bay.Workspace.Sandbox
		if (sb.Isolation == "container" || sb.Image != "") && !sha256DigestRe.MatchString(sb.Image) {
			diags = append(diags, Diagnostic{
				Rule:     "S14",
				Path:     "$.bay.workspace.sandbox.image",
				Message:  fmt.Sprintf("sandbox image %q must be digest-pinned (@sha256:<64-hex>)", sb.Image),
				Severity: "error",
			})
		}
	}

	// Stage sandbox_image overrides must be digest-pinned.
	for i, st := range m.Flow {
		if st.SandboxImage != "" && !sha256DigestRe.MatchString(st.SandboxImage) {
			diags = append(diags, Diagnostic{
				Rule:     "S14",
				Path:     fmt.Sprintf("$.flow[%d].sandbox_image", i),
				Message:  fmt.Sprintf("stage sandbox_image %q must be digest-pinned (@sha256:<64-hex>)", st.SandboxImage),
				Severity: "error",
			})
		}
	}

	allowedHarness := map[string]bool{}
	if m.Policy != nil && len(m.Policy.AllowedHarnessTypes) > 0 {
		for _, t := range m.Policy.AllowedHarnessTypes {
			allowedHarness[t] = true
		}
	}

	names := make([]string, 0, len(m.Harnesses))
	for n := range m.Harnesses {
		names = append(names, n)
	}
	sort.Strings(names)

	for _, name := range names {
		h := m.Harnesses[name]
		if len(allowedHarness) > 0 && !allowedHarness[h.Type] {
			diags = append(diags, Diagnostic{
				Rule:     "S14",
				Path:     "$.harnesses." + name + ".type",
				Message:  fmt.Sprintf("harness type %q is not in policy.allowed_harness_types", h.Type),
				Severity: "error",
			})
		}
		if (h.Type == "docker" || h.Image != "") && !sha256DigestRe.MatchString(h.Image) {
			diags = append(diags, Diagnostic{
				Rule:     "S14",
				Path:     "$.harnesses." + name + ".image",
				Message:  fmt.Sprintf("harness image %q must be digest-pinned (@sha256:<64-hex>)", h.Image),
				Severity: "error",
			})
		}
		if h.Type == "custom" && h.PluginSHA256 == "" {
			diags = append(diags, Diagnostic{
				Rule:     "S14",
				Path:     "$.harnesses." + name + ".plugin_sha256",
				Message:  "custom harness requires plugin_sha256 (64 lowercase hex chars)",
				Severity: "error",
			})
		} else if h.PluginSHA256 != "" && !pluginSHA256Re.MatchString(h.PluginSHA256) {
			diags = append(diags, Diagnostic{
				Rule:     "S14",
				Path:     "$.harnesses." + name + ".plugin_sha256",
				Message:  fmt.Sprintf("plugin_sha256 %q must be 64 lowercase hex characters", h.PluginSHA256),
				Severity: "error",
			})
		}
	}

	return diags
}

// CheckContainedPath verifies relPath stays strictly inside bayRoot without
// absolute paths, parent traversal (`..`), or escaping symlinks (S15).
func CheckContainedPath(bayRoot, relPath string) error {
	if relPath == "" {
		return nil
	}
	if strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, `\`) || winAbsPathRe.MatchString(relPath) {
		return fmt.Errorf("absolute path %q is forbidden (must be relative to bay root)", relPath)
	}
	cleaned := filepath.ToSlash(filepath.Clean(strings.ReplaceAll(relPath, `\`, "/")))
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains(cleaned, "/../") {
		return fmt.Errorf("path %q escapes bay root via '..'", relPath)
	}
	if bayRoot == "" {
		return nil
	}

	absRoot, err := filepath.Abs(bayRoot)
	if err != nil {
		return fmt.Errorf("resolve bay root %q: %w", bayRoot, err)
	}
	target := filepath.Join(absRoot, filepath.FromSlash(cleaned))

	rel, err := filepath.Rel(absRoot, target)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf("path %q escapes bay root %q", relPath, absRoot)
	}

	// If bayRoot and target (or an existing ancestor) exist on disk, check symlink escape.
	realRoot, errRoot := filepath.EvalSymlinks(absRoot)
	if errRoot == nil {
		check := target
		for {
			realTarget, errT := filepath.EvalSymlinks(check)
			if errT == nil {
				realRel, errR := filepath.Rel(realRoot, realTarget)
				if errR != nil || realRel == ".." || strings.HasPrefix(realRel, ".."+string(filepath.Separator)) {
					return fmt.Errorf("path %q resolves via symlink outside bay root", relPath)
				}
				break
			}
			parent := filepath.Dir(check)
			if parent == check {
				break
			}
			check = parent
		}
	}
	return nil
}

func checkPathContainment(lm *LoadedManifest) []Diagnostic {
	var diags []Diagnostic
	check := func(jsonPath, val string) {
		if val == "" {
			return
		}
		if err := CheckContainedPath(lm.Dir, val); err != nil {
			diags = append(diags, Diagnostic{
				Rule:     "S15",
				Path:     jsonPath,
				Message:  err.Error(),
				Severity: "error",
			})
		}
	}

	m := &lm.Manifest
	if m.Bay.Repo != nil {
		check("$.bay.repo.root", m.Bay.Repo.Root)
		check("$.bay.repo.manifest_path", m.Bay.Repo.ManifestPath)
	}
	if m.Bay.Workspace != nil {
		check("$.bay.workspace.workdir", m.Bay.Workspace.Workdir)
	}
	for name, out := range m.Outputs {
		check("$.outputs."+name+".source", out.Source)
		check("$.outputs."+name+".migration_brief_file", out.MigrationBriefFile)
		if out.Adapter != nil {
			check("$.outputs."+name+".adapter.spec", out.Adapter.Spec)
		}
	}
	for i, dep := range m.Deps {
		if dep.External != nil && dep.External.Adapter != nil {
			check(fmt.Sprintf("$.deps[%d].external.adapter.spec", i), dep.External.Adapter.Spec)
		}
	}
	for i, st := range m.Flow {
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

func checkV1CoreTier(m *Manifest) []Diagnostic {
	var diags []Diagnostic
	add := func(path, feature string) {
		diags = append(diags, Diagnostic{
			Rule:     "Q5",
			Path:     path,
			Message:  fmt.Sprintf("%s is a 'later'-tier feature and is disallowed with --tier v1-core", feature),
			Severity: "error",
		})
	}

	if len(m.Environments) > 0 {
		add("$.environments", "environments promotion (F12)")
	}
	if m.Bay.ChangeSet != nil {
		add("$.bay.change_set", "linked change sets (G6)")
	}
	if m.Bay.Rollout != nil {
		add("$.bay.rollout", "staged rollout (G7)")
	}
	if m.Bay.Attestations != nil {
		add("$.bay.attestations", "in-toto/SLSA attestations (G9)")
	}
	if m.Bay.Telemetry != nil {
		add("$.bay.telemetry", "OpenTelemetry export (G10)")
	}
	if m.Bay.Template != nil {
		add("$.bay.template", "composable template catalog (F19)")
	}
	if m.Bay.Repo != nil && m.Bay.Repo.Root != "" && m.Bay.Repo.Root != "." {
		add("$.bay.repo.root", "monorepo subdirectory bay root (F11)")
	}
	if m.Memory != nil {
		add("$.memory", "scoped memory (F20)")
	}
	if m.Evolve != nil {
		add("$.evolve", "self-evolution (F20)")
	}

	for name, h := range m.Harnesses {
		if h.Type == "openhands" || h.Type == "custom" {
			add("$.harnesses."+name+".type", fmt.Sprintf("harness type %q (B8)", h.Type))
		}
	}

	for i, tr := range m.Triggers {
		switch tr.Type {
		case "webhook", "slack", "discord", "telegram", "jira", "linear":
			add(fmt.Sprintf("$.triggers[%d].type", i), fmt.Sprintf("trigger type %q (B10/G11)", tr.Type))
		}
		if len(tr.Paths) > 0 || len(tr.PathsIgnore) > 0 {
			add(fmt.Sprintf("$.triggers[%d].paths", i), "monorepo path filters (F11)")
		}
	}

	for i, dep := range m.Deps {
		if dep.IsRemote() {
			add(fmt.Sprintf("$.deps[%d].bay", i), fmt.Sprintf("remote federated dependency %q (B12)", dep.Bay))
		}
		for _, ev := range dep.On {
			if ev == "withdraw" {
				add(fmt.Sprintf("$.deps[%d].on", i), "withdraw event subscription (F7)")
			}
		}
		if _, hasWithdraw := dep.Events["withdraw"]; hasWithdraw {
			add(fmt.Sprintf("$.deps[%d].events.withdraw", i), "withdraw event handler (F7)")
		}
	}

	for i, st := range m.Flow {
		if st.Role == "rollback" {
			add(fmt.Sprintf("$.flow[%d].role", i), "rollback stage role (F7)")
		}
		if st.Environment != "" {
			add(fmt.Sprintf("$.flow[%d].environment", i), "stage environment binding (F12)")
		}
	}

	isLaterChan := func(ch string) bool {
		return strings.HasPrefix(ch, "slack:") || strings.HasPrefix(ch, "discord:") || strings.HasPrefix(ch, "telegram:")
	}

	if m.Notifications != nil {
		if len(m.Notifications.OnWithdraw) > 0 {
			add("$.notifications.on_withdraw", "withdraw notifications (F7)")
		}
		if m.Notifications.Reminders != nil {
			add("$.notifications.reminders", "approval reminders (F14)")
		}
		if m.Notifications.DailyDigest != nil {
			add("$.notifications.daily_digest", "daily digest (F14)")
		}
		checkChans := func(field string, chans []string) {
			for _, ch := range chans {
				if isLaterChan(ch) {
					add("$.notifications."+field, fmt.Sprintf("chat notification channel %q (B11)", ch))
				}
			}
		}
		checkChans("on_release", m.Notifications.OnRelease)
		checkChans("on_deploy", m.Notifications.OnDeploy)
		checkChans("on_withdraw", m.Notifications.OnWithdraw)
		checkChans("on_failure", m.Notifications.OnFailure)
		checkChans("on_approval_needed", m.Notifications.OnApprovalNeeded)
	}

	if m.Manager != nil {
		for _, ch := range m.Manager.ChatChannels {
			if isLaterChan(ch) {
				add("$.manager.chat_channels", fmt.Sprintf("chat channel %q (B10/B11)", ch))
			}
		}
	}

	return diags
}
