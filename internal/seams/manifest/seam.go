// Package manifest defines the manifest.{loader,validator,scaffold} capability
// seams, the manifest/validate waterfall event, and shared faktri/v1 DTOs.
package manifest

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// Service keys for manifest capability seams.
const (
	LoaderKey    cordis.ServiceKey = "manifest.loader"
	ValidatorKey cordis.ServiceKey = "manifest.validator"
	ScaffoldKey  cordis.ServiceKey = "manifest.scaffold"
)

// EventValidate is dispatched as a waterfall around manifest validation.
// Security rule plugins attach with Prepend: true; tier plugins attach normally.
var EventValidate = cordis.EventSpec{
	Name: "manifest/validate",
	Mode: cordis.ModeWaterfall,
}

// Loader parses faktri.yml files strictly (preserving unquoted `on:` keys, P5).
type Loader interface {
	LoadFile(path string) (*LoadedManifest, error)
	LoadBytes(path string, data []byte) (*LoadedManifest, error)
}

// Validator evaluates a LoadedManifest through the manifest/validate waterfall.
type Validator interface {
	Validate(lm *LoadedManifest, opts ValidateOptions) []Diagnostic
}

// Scaffold initializes a new v1-core faktri.yml and .faktri/outputs/ directory.
type Scaffold interface {
	InitBay(dir, bayID, templateName string) (string, error)
}

// LoadedManifest bundles a parsed manifest with its raw JSON-compatible document.
type LoadedManifest struct {
	Path     string
	Dir      string
	RawBytes []byte
	Raw      map[string]any
	Manifest Manifest
}

// Diagnostic represents a single validation finding on a manifest.
type Diagnostic struct {
	Rule     string `json:"rule"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	Severity string `json:"severity"` // "error" or "warning"
}

// ValidateOptions configures manifest validation checks.
type ValidateOptions struct {
	Tier   string // "" or "v1-core"
	Strict bool
}

// ValidateRequest flows through the manifest/validate waterfall event.
type ValidateRequest struct {
	Manifest    *LoadedManifest
	Options     ValidateOptions
	Diagnostics []Diagnostic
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

var winAbsPathRe = regexp.MustCompile(`^[a-zA-Z]:[\\/]`)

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

type Repo struct {
	URL           string `json:"url,omitempty"`
	DefaultBranch string `json:"default_branch,omitempty"`
	TrustedBranch string `json:"trusted_branch,omitempty"`
	Root          string `json:"root,omitempty"`
	ManifestPath  string `json:"manifest_path,omitempty"`
}

type Workspace struct {
	Strategy string   `json:"strategy,omitempty"`
	Workdir  string   `json:"workdir,omitempty"`
	Sandbox  *Sandbox `json:"sandbox,omitempty"`
}

type Sandbox struct {
	Isolation     string                 `json:"isolation,omitempty"`
	Image         string                 `json:"image,omitempty"`
	Network       string                 `json:"network,omitempty"`
	AllowedHosts  []string               `json:"allowed_hosts,omitempty"`
	NetworkByRole map[string]NetworkRole `json:"network_by_role,omitempty"`
}

type NetworkRole struct {
	Network      string   `json:"network,omitempty"`
	AllowedHosts []string `json:"allowed_hosts,omitempty"`
}

type Landing struct {
	Strategy      string `json:"strategy,omitempty"`
	WaitForMerge  *bool  `json:"wait_for_merge,omitempty"`
	MergeTimeout  string `json:"merge_timeout,omitempty"`
	BranchPrefix  string `json:"branch_prefix,omitempty"`
	MergeMethod   string `json:"merge_method,omitempty"`
	CredentialRef string `json:"credential_ref,omitempty"`
}

type AssemblyLines struct {
	MaxLines           int    `json:"max_lines,omitempty"`
	DefaultMode        string `json:"default_mode,omitempty"`
	MaxQueueDepth      int    `json:"max_queue_depth,omitempty"`
	QueueGate          string `json:"queue_gate,omitempty"`
	MaxStackDepth      int    `json:"max_stack_depth,omitempty"`
	OnConflict         string `json:"on_conflict,omitempty"`
	MaxConflictRetries *int   `json:"max_conflict_retries,omitempty"`
}

type ReviewConfig struct {
	Mode                   string `json:"mode,omitempty"`
	PRMergeSatisfiesReview *bool  `json:"pr_merge_satisfies_review,omitempty"`
}

type PreflightConfig struct {
	Enabled         bool `json:"enabled,omitempty"`
	RequireAllPass  bool `json:"require_all_pass,omitempty"`
	AllowAgentBuild bool `json:"allow_agent_build,omitempty"`
}

type ImpactCommentConfig struct {
	Enabled             bool   `json:"enabled,omitempty"`
	Target              string `json:"target,omitempty"`
	Mode                string `json:"mode,omitempty"`
	IncludePreflight    bool   `json:"include_preflight,omitempty"`
	MaxDependentsListed int    `json:"max_dependents_listed,omitempty"`
	Visibility          string `json:"visibility,omitempty"`
	BlockMergeOnBreak   bool   `json:"block_merge_on_break,omitempty"`
}

type Harness struct {
	Type         string   `json:"type"`
	Provider     string   `json:"provider,omitempty"`
	Model        string   `json:"model,omitempty"`
	Command      string   `json:"command,omitempty"`
	Args         []string `json:"args,omitempty"`
	Image        string   `json:"image,omitempty"`
	PluginSHA256 string   `json:"plugin_sha256,omitempty"`
	Timeout      string   `json:"timeout,omitempty"`
	Agentic      *bool    `json:"agentic,omitempty"`
}

type Trigger struct {
	ID                  string   `json:"id"`
	Type                string   `json:"type"`
	Schedule            string   `json:"schedule,omitempty"`
	Events              []string `json:"events,omitempty"`
	Branch              string   `json:"branch,omitempty"`
	Paths               []string `json:"paths,omitempty"`
	PathsIgnore         []string `json:"paths_ignore,omitempty"`
	IgnoreFaktriCommits *bool    `json:"ignore_faktri_commits,omitempty"`
	ExecutionMode       string   `json:"execution_mode,omitempty"`
	Enabled             *bool    `json:"enabled,omitempty"`
}

type DepsSync struct {
	Strategy string   `json:"strategy,omitempty"`
	WaitFor  []string `json:"wait_for,omitempty"`
	Window   string   `json:"window,omitempty"`
}

type Dependency struct {
	Bay           string                    `json:"bay,omitempty"`
	Alias         string                    `json:"alias"`
	External      *ExternalUpstream         `json:"external,omitempty"`
	On            []string                  `json:"on,omitempty"`
	Mode          string                    `json:"mode,omitempty"`
	ExecutionMode string                    `json:"execution_mode,omitempty"`
	Required      *bool                     `json:"required,omitempty"`
	When          string                    `json:"when,omitempty"`
	InputSchema   any                       `json:"input_schema,omitempty"`
	Map           map[string]string         `json:"map,omitempty"`
	Events        map[string]DepEventConfig `json:"events,omitempty"`
}

type DepEventConfig struct {
	Mode          string            `json:"mode,omitempty"`
	ExecutionMode string            `json:"execution_mode,omitempty"`
	When          string            `json:"when,omitempty"`
	InputSchema   any               `json:"input_schema,omitempty"`
	Map           map[string]string `json:"map,omitempty"`
}

type ExternalUpstream struct {
	Source  string           `json:"source"`
	Ref     string           `json:"ref"`
	Adapter *ContractAdapter `json:"adapter,omitempty"`
}

type Output struct {
	Version            string           `json:"version,omitempty"`
	Source             string           `json:"source,omitempty"`
	Adapter            *ContractAdapter `json:"adapter,omitempty"`
	MigrationBriefFile string           `json:"migration_brief_file,omitempty"`
	Schema             map[string]any   `json:"schema,omitempty"`
}

type ContractAdapter struct {
	Kind          string   `json:"kind"`
	Spec          string   `json:"spec"`
	ExportSymbols []string `json:"export_symbols,omitempty"`
	CompatMode    string   `json:"compat_mode,omitempty"`
}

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
	Argv         []string        `json:"argv,omitempty"`
	OutputsFile  string          `json:"outputs_file,omitempty"`
	Produces     *ProducesConfig `json:"produces,omitempty"`
	Consumes     []ConsumesDef   `json:"consumes,omitempty"`
	Repair       *RepairConfig   `json:"repair,omitempty"`
	AllowFailure *bool           `json:"allow_failure,omitempty"`
	Secrets      []string        `json:"secrets,omitempty"`
	Timeout      string          `json:"timeout,omitempty"`
	Retries      int             `json:"retries,omitempty"`
}

type RepairConfig struct {
	TargetStage string `json:"target_stage"`
	MaxRounds   int    `json:"max_rounds"`
	IncludeLogs *bool  `json:"include_logs,omitempty"`
}

type ProducesConfig struct {
	ValuesFile string        `json:"values_file,omitempty"`
	Artifacts  []ArtifactDef `json:"artifacts,omitempty"`
}

type ArtifactDef struct {
	Name     string `json:"name"`
	Path     string `json:"path"`
	Required *bool  `json:"required,omitempty"`
}

type ConsumesDef struct {
	FromStage string `json:"from_stage"`
	Artifact  string `json:"artifact"`
	MountAs   string `json:"mount_as,omitempty"`
}

type Environment struct {
	Name            string   `json:"name"`
	PromotesFrom    string   `json:"promotes_from,omitempty"`
	RequireApproval *bool    `json:"require_approval,omitempty"`
	Secrets         []string `json:"secrets,omitempty"`
}

type Budget struct {
	MaxUSD      float64 `json:"max_usd,omitempty"`
	MaxDailyUSD float64 `json:"max_daily_usd,omitempty"`
	OnExceed    string  `json:"on_exceed,omitempty"`
}

type Notifications struct {
	OnRelease        []string       `json:"on_release,omitempty"`
	OnDeploy         []string       `json:"on_deploy,omitempty"`
	OnWithdraw       []string       `json:"on_withdraw,omitempty"`
	OnFailure        []string       `json:"on_failure,omitempty"`
	OnApprovalNeeded []string       `json:"on_approval_needed,omitempty"`
	Reminders        map[string]any `json:"reminders,omitempty"`
	DailyDigest      map[string]any `json:"daily_digest,omitempty"`
}

type Policy struct {
	AllowRemoteTrigger    *bool    `json:"allow_remote_trigger,omitempty"`
	AllowRemoteConfig     *bool    `json:"allow_remote_config,omitempty"`
	RedactSecrets         *bool    `json:"redact_secrets,omitempty"`
	ImmutablePaths        []string `json:"immutable_paths,omitempty"`
	ProtectedPaths        []string `json:"protected_paths,omitempty"`
	AllowedModelProviders []string `json:"allowed_model_providers,omitempty"`
	AllowedHarnessTypes   []string `json:"allowed_harness_types,omitempty"`
}

type Manager struct {
	Harness      string   `json:"harness,omitempty"`
	Provider     string   `json:"provider,omitempty"`
	Model        string   `json:"model,omitempty"`
	Autonomy     string   `json:"autonomy,omitempty"`
	Instructions string   `json:"instructions,omitempty"`
	ChatChannels []string `json:"chat_channels,omitempty"`
}

func (d Dependency) EffectiveMode(event string) string {
	if ev, ok := d.Events[event]; ok && ev.Mode != "" {
		return ev.Mode
	}
	if d.Mode != "" {
		return d.Mode
	}
	return "approve"
}

// EffectiveExecutionMode resolves execution_mode by precedence: event > dependency > bay > "queue" (SPEC-18).
func (d Dependency) EffectiveExecutionMode(event, bayDefault string) string {
	if ev, ok := d.Events[event]; ok && ev.ExecutionMode != "" {
		return ev.ExecutionMode
	}
	if d.ExecutionMode != "" {
		return d.ExecutionMode
	}
	if bayDefault != "" {
		return bayDefault
	}
	return "queue"
}

func (d Dependency) EffectiveWhen(event string) string {
	if ev, ok := d.Events[event]; ok && ev.When != "" {
		return ev.When
	}
	return d.When
}

func (d Dependency) EffectiveInputSchema(event string) any {
	if ev, ok := d.Events[event]; ok && ev.InputSchema != nil {
		return ev.InputSchema
	}
	return d.InputSchema
}

func (d Dependency) EffectiveMap(event string) map[string]string {
	if ev, ok := d.Events[event]; ok && len(ev.Map) > 0 {
		return ev.Map
	}
	return d.Map
}

func (d Dependency) IsRemote() bool {
	return strings.Contains(d.Bay, "/")
}
