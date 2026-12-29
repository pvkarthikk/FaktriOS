// Package manifest loads, schema-validates, and enforces security and tier rules
// on FaktriOS faktri.yml bay manifests.
package manifest

// Manifest represents a parsed faktri/v1 bay manifest.
type Manifest struct {
	APIVersion    string             `json:"apiVersion"`
	Bay           Bay                `json:"bay"`
	Manager       *Manager           `json:"manager,omitempty"`
	Harnesses     map[string]Harness `json:"harnesses,omitempty"`
	Triggers      []Trigger          `json:"triggers,omitempty"`
	Deps          []Dependency       `json:"deps,omitempty"`
	DepsSync      *DepsSync          `json:"deps_sync,omitempty"`
	Inputs        map[string]any     `json:"inputs,omitempty"`
	Outputs       map[string]Output  `json:"outputs,omitempty"`
	Flow          []Stage            `json:"flow"`
	Environments  []Environment      `json:"environments,omitempty"`
	Budget        *Budget            `json:"budget,omitempty"`
	Notifications *Notifications     `json:"notifications,omitempty"`
	Policy        *Policy            `json:"policy,omitempty"`
	Memory        map[string]any     `json:"memory,omitempty"`
	Evolve        map[string]any     `json:"evolve,omitempty"`
}

// Bay describes the identity, repo, sandbox, landing, and feature configs of a bay.
type Bay struct {
	ID            string               `json:"id"`
	Name          string               `json:"name"`
	Description   string               `json:"description,omitempty"`
	Repo          *Repo                `json:"repo,omitempty"`
	Tags          []string             `json:"tags,omitempty"`
	Workspace     *Workspace           `json:"workspace,omitempty"`
	Landing       *Landing             `json:"landing,omitempty"`
	AssemblyLines *AssemblyLines       `json:"assembly_lines,omitempty"`
	Review        *ReviewConfig        `json:"review,omitempty"`
	Preflight     *PreflightConfig     `json:"preflight,omitempty"`
	ChangeSet     map[string]any       `json:"change_set,omitempty"`
	Rollout       map[string]any       `json:"rollout,omitempty"`
	ImpactComment *ImpactCommentConfig `json:"impact_comment,omitempty"`
	Badge         map[string]any       `json:"badge,omitempty"`
	Attestations  map[string]any       `json:"attestations,omitempty"`
	Telemetry     map[string]any       `json:"telemetry,omitempty"`
	Template      map[string]any       `json:"template,omitempty"`
}

// Repo identifies the backing Git repository and monorepo root for a bay.
type Repo struct {
	URL           string `json:"url,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
	TrustedBranch string `json:"trusted_branch,omitempty"`
	Root          string `json:"root,omitempty"`
	ManifestPath  string `json:"manifest_path,omitempty"`
}

// Workspace configures execution isolation and stage sandboxing.
type Workspace struct {
	Strategy string   `json:"strategy,omitempty"`
	Workdir  string   `json:"workdir,omitempty"`
	Sandbox  *Sandbox `json:"sandbox,omitempty"`
}

// Sandbox configures container or OS-level isolation and egress policy.
type Sandbox struct {
	Isolation     string                 `json:"isolation,omitempty"`
	Image         string                 `json:"image,omitempty"`
	Network       string                 `json:"network,omitempty"`
	AllowedHosts  []string               `json:"allowed_hosts,omitempty"`
	NetworkByRole map[string]NetworkRole `json:"network_by_role,omitempty"`
}

// NetworkRole configures per-stage-role network egress (R2).
type NetworkRole struct {
	Network      string   `json:"network,omitempty"`
	AllowedHosts []string `json:"allowed_hosts,omitempty"`
}

// Landing configures how verified edits land on the repo.
type Landing struct {
	Strategy       string `json:"strategy,omitempty"`
	WaitForMerge   *bool  `json:"wait_for_merge,omitempty"`
	MergeTimeout   string `json:"merge_timeout,omitempty"`
	BranchPrefix   string `json:"branch_prefix,omitempty"`
	MergeMethod    string `json:"merge_method,omitempty"`
	CredentialRef  string `json:"credential_ref,omitempty"`
}

// AssemblyLines configures FIFO queuing and parallel git-worktree lines (F21, Q1-Q4).
type AssemblyLines struct {
	MaxLines           int    `json:"max_lines,omitempty"`
	DefaultMode        string `json:"default_mode,omitempty"`
	MaxQueueDepth      int    `json:"max_queue_depth,omitempty"`
	QueueGate          string `json:"queue_gate,omitempty"`
	MaxStackDepth      int    `json:"max_stack_depth,omitempty"`
	OnConflict         string `json:"on_conflict,omitempty"`
	MaxConflictRetries *int   `json:"max_conflict_retries,omitempty"`
}

// ReviewConfig configures combined vs per-gate approvals (R1).
type ReviewConfig struct {
	Mode                  string `json:"mode,omitempty"`
	PRMergeSatisfiesReview *bool  `json:"pr_merge_satisfies_review,omitempty"`
}

// PreflightConfig configures zero-secret downstream pre-flight checks (G3).
type PreflightConfig struct {
	Enabled         bool `json:"enabled,omitempty"`
	RequireAllPass  bool `json:"require_all_pass,omitempty"`
	AllowAgentBuild bool `json:"allow_agent_build,omitempty"`
}

// ImpactCommentConfig configures provider PR impact comments (G8, T5).
type ImpactCommentConfig struct {
	Enabled             bool   `json:"enabled,omitempty"`
	Target              string `json:"target,omitempty"`
	Mode                string `json:"mode,omitempty"`
	IncludePreflight    bool   `json:"include_preflight,omitempty"`
	MaxDependentsListed int    `json:"max_dependents_listed,omitempty"`
	Visibility          string `json:"visibility,omitempty"`
	BlockMergeOnBreak   bool   `json:"block_merge_on_break,omitempty"`
}

// Harness configures an execution adapter for flow stages.
type Harness struct {
	Type         string   `json:"type"`
	Provider     string   `json:"provider,omitempty"`
	Model        string   `json:"model,omitempty"`
	Command      string   `json:"command,omitempty"`
	Args         []string `json:"args,omitempty"`
	Image        string   `json:"image,omitempty"`
	PluginSHA256 string   `json:"plugin_sha256,omitempty"`
	Timeout      string   `json:"timeout,omitempty"`
}

// Trigger defines an inbound event source.
type Trigger struct {
	ID                  string   `json:"id"`
	Type                string   `json:"type"`
	Events              []string `json:"events,omitempty"`
	Branch              string   `json:"branch,omitempty"`
	Paths               []string `json:"paths,omitempty"`
	PathsIgnore         []string `json:"paths_ignore,omitempty"`
	IgnoreFaktriCommits *bool    `json:"ignore_faktri_commits,omitempty"`
	Enabled             *bool    `json:"enabled,omitempty"`
}

// DepsSync configures multi-upstream synchronization (F3).
type DepsSync struct {
	Strategy string `json:"strategy,omitempty"`
}

// Dependency declares an upstream provider bay or unmanaged external repo/package.
type Dependency struct {
	Bay         string                    `json:"bay,omitempty"`
	Alias       string                    `json:"alias"`
	External    *ExternalUpstream         `json:"external,omitempty"`
	On          []string                  `json:"on,omitempty"`
	Mode        string                    `json:"mode,omitempty"`
	Required    *bool                     `json:"required,omitempty"`
	When        string                    `json:"when,omitempty"`
	InputSchema any                       `json:"input_schema,omitempty"`
	Map         map[string]string         `json:"map,omitempty"`
	Events      map[string]DepEventConfig `json:"events,omitempty"`
}

// DepEventConfig configures per-event dependency overrides (N11).
type DepEventConfig struct {
	Mode        string            `json:"mode,omitempty"`
	When        string            `json:"when,omitempty"`
	InputSchema any               `json:"input_schema,omitempty"`
	Map         map[string]string `json:"map,omitempty"`
}

// ExternalUpstream describes a watched unmanaged repo or package (G4).
type ExternalUpstream struct {
	Source  string           `json:"source"`
	Ref     string           `json:"ref"`
	Adapter *ContractAdapter `json:"adapter,omitempty"`
}

// Output declares a typed output contract emitted on release or deploy.
type Output struct {
	Version            string           `json:"version,omitempty"`
	Source             string           `json:"source,omitempty"`
	Adapter            *ContractAdapter `json:"adapter,omitempty"`
	MigrationBriefFile string           `json:"migration_brief_file,omitempty"`
	Schema             map[string]any   `json:"schema,omitempty"`
}

// ContractAdapter points to an offline contract specification (G2).
type ContractAdapter struct {
	Kind          string   `json:"kind"`
	Spec          string   `json:"spec"`
	ExportSymbols []string `json:"export_symbols,omitempty"`
	CompatMode    string   `json:"compat_mode,omitempty"`
}

// Stage represents one step in a bay's execution flow DAG.
type Stage struct {
	ID           string          `json:"id"`
	Name         string          `json:"name,omitempty"`
	Role         string          `json:"role"`
	Environment  string          `json:"environment,omitempty"`
	Harness      string          `json:"harness"`
	SandboxImage string          `json:"sandbox_image,omitempty"`
	Needs        []string        `json:"needs,omitempty"`
	NeedsPolicy  string          `json:"needs_policy,omitempty"`
	When         string          `json:"when,omitempty"`
	Prompt       string          `json:"prompt,omitempty"`
	Command      string          `json:"command,omitempty"`
	OutputsFile  string          `json:"outputs_file,omitempty"`
	Produces     *ProducesConfig `json:"produces,omitempty"`
	Consumes     []ConsumesDef   `json:"consumes,omitempty"`
	Repair       *RepairConfig   `json:"repair,omitempty"`
	AllowFailure *bool           `json:"allow_failure,omitempty"`
	Secrets      []string        `json:"secrets,omitempty"`
	Timeout      string          `json:"timeout,omitempty"`
}

// RepairConfig configures bounded verify->build repair loops (F2).
type RepairConfig struct {
	TargetStage string `json:"target_stage"`
	MaxRounds   int    `json:"max_rounds"`
	IncludeLogs *bool  `json:"include_logs,omitempty"`
}

// ProducesConfig declares stage outputs and artifacts (F10).
type ProducesConfig struct {
	ValuesFile string        `json:"values_file,omitempty"`
	Artifacts  []ArtifactDef `json:"artifacts,omitempty"`
}

// ArtifactDef declares a produced file artifact.
type ArtifactDef struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Required *bool  `json:"required,omitempty"`
}

// ConsumesDef declares a consumed artifact from an upstream stage.
type ConsumesDef struct {
	FromStage string `json:"from_stage"`
	Artifact  string `json:"artifact"`
	MountAs   string `json:"mount_as,omitempty"`
}

// Environment defines a deployment environment and promotion gate (F12).
type Environment struct {
	Name            string   `json:"name"`
	PromotesFrom    string   `json:"promotes_from,omitempty"`
	RequireApproval *bool    `json:"require_approval,omitempty"`
	Secrets         []string `json:"secrets,omitempty"`
}

// Budget configures per-run and daily cost caps (F13).
type Budget struct {
	MaxUSD      float64 `json:"max_usd,omitempty"`
	MaxDailyUSD float64 `json:"max_daily_usd,omitempty"`
	OnExceed    string  `json:"on_exceed,omitempty"`
}

// Notifications configures outbound alert targets and reminders/digest.
type Notifications struct {
	OnRelease        []string       `json:"on_release,omitempty"`
	OnDeploy         []string       `json:"on_deploy,omitempty"`
	OnWithdraw       []string       `json:"on_withdraw,omitempty"`
	OnFailure        []string       `json:"on_failure,omitempty"`
	OnApprovalNeeded []string       `json:"on_approval_needed,omitempty"`
	Reminders        map[string]any `json:"reminders,omitempty"`
	DailyDigest      map[string]any `json:"daily_digest,omitempty"`
}

// Policy defines security and governance constraints for the bay.
type Policy struct {
	AllowRemoteTrigger    *bool    `json:"allow_remote_trigger,omitempty"`
	AllowRemoteConfig     *bool    `json:"allow_remote_config,omitempty"`
	RedactSecrets         *bool    `json:"redact_secrets,omitempty"`
	ImmutablePaths        []string `json:"immutable_paths,omitempty"`
	ProtectedPaths        []string `json:"protected_paths,omitempty"`
	AllowedModelProviders []string `json:"allowed_model_providers,omitempty"`
	AllowedHarnessTypes   []string `json:"allowed_harness_types,omitempty"`
}

// Manager configures a bay's dedicated Manager Agent.
type Manager struct {
	Harness      string   `json:"harness,omitempty"`
	Provider     string   `json:"provider,omitempty"`
	Model        string   `json:"model,omitempty"`
	Autonomy     string   `json:"autonomy,omitempty"`
	Instructions string   `json:"instructions,omitempty"`
	ChatChannels []string `json:"chat_channels,omitempty"`
}

// EffectiveMode returns the resolved dependency reaction mode for an event.
func (d Dependency) EffectiveMode(event string) string {
	if ev, ok := d.Events[event]; ok && ev.Mode != "" {
		return ev.Mode
	}
	if d.Mode != "" {
		return d.Mode
	}
	return "approve"
}

// EffectiveWhen returns the resolved dependency `when` condition for an event.
func (d Dependency) EffectiveWhen(event string) string {
	if ev, ok := d.Events[event]; ok && ev.When != "" {
		return ev.When
	}
	return d.When
}

// EffectiveInputSchema returns the resolved input schema for an event.
func (d Dependency) EffectiveInputSchema(event string) any {
	if ev, ok := d.Events[event]; ok && ev.InputSchema != nil {
		return ev.InputSchema
	}
	return d.InputSchema
}

// EffectiveMap returns the resolved payload map for an event.
func (d Dependency) EffectiveMap(event string) map[string]string {
	if ev, ok := d.Events[event]; ok && len(ev.Map) > 0 {
		return ev.Map
	}
	return d.Map
}

// IsRemote reports whether the dependency points to another factory (`<factory>/<bay>`).
func (d Dependency) IsRemote() bool {
	for i := 0; i < len(d.Bay); i++ {
		if d.Bay[i] == '/' {
			return true
		}
	}
	return false
}
