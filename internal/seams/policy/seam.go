// Package policy defines the policy.gate capability seam (S5, N8, N9, N16, S11).
package policy

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

// ServiceKey names the policy & escalation gate inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "policy.gate"

// EventEvaluate fires as a waterfall during bay registration and escalation checks.
var EventEvaluate = cordis.EventSpec{
	Name: "policy/evaluate",
	Mode: cordis.ModeWaterfall,
}

// Ceilings mirrors [security.ceilings] from ~/.faktri/config.toml (S5).
type Ceilings struct {
	Profile                 string   `toml:"profile" json:"profile"`
	MaxManagerAutonomy      string   `toml:"max_manager_autonomy" json:"max_manager_autonomy"`
	MaxDepMode              string   `toml:"max_dep_mode" json:"max_dep_mode"`
	RequireGateBeforeRelease bool    `toml:"require_gate_before_release" json:"require_gate_before_release"`
	AllowSelfApproval       bool     `toml:"allow_self_approval" json:"allow_self_approval"`
	AllowRemoteTrigger      bool     `toml:"allow_remote_trigger_ceiling" json:"allow_remote_trigger_ceiling"`
	AllowRemoteConfig       bool     `toml:"allow_remote_config_ceiling" json:"allow_remote_config_ceiling"`
	AllowUnsandboxedAgents  bool     `toml:"allow_unsandboxed_agents" json:"allow_unsandboxed_agents"`
	AllowAgentSecrets       bool     `toml:"allow_agent_secrets" json:"allow_agent_secrets"`
	AllowedHarnessTypes     []string `toml:"allowed_harness_types" json:"allowed_harness_types"`
	AllowUnpinnedImages     bool     `toml:"allow_unpinned_images" json:"allow_unpinned_images"`
	AllowedModelProviders   []string `toml:"allowed_model_providers" json:"allowed_model_providers"`
	AllowedEgressHosts      []string `toml:"allowed_egress_hosts" json:"allowed_egress_hosts"`
	MaxDailyUSD             float64  `toml:"max_daily_usd" json:"max_daily_usd"`
	MaxManagerDailyUSD      float64  `toml:"max_manager_daily_usd" json:"max_manager_daily_usd"`
	MaxAssemblyLinesPerBay  int      `toml:"max_assembly_lines_per_bay" json:"max_assembly_lines_per_bay"`
	MaxTotalAssemblyLines   int      `toml:"max_total_assembly_lines" json:"max_total_assembly_lines"`
	MaxQueueDepthPerBay     int      `toml:"max_queue_depth_per_bay" json:"max_queue_depth_per_bay"`
}

// EscalationItem describes a single privilege escalation requiring admin approval (N8, N9).
type EscalationItem struct {
	Rule    string `json:"rule"`
	Field   string `json:"field"`
	Before  string `json:"before,omitempty"`
	After   string `json:"after"`
	Message string `json:"message"`
}

// EvaluationResult is the output of evaluating a bay manifest against Safe Defaults / baseline.
type EvaluationResult struct {
	CeilingViolations []EscalationItem `json:"ceiling_violations,omitempty"`
	Escalations       []EscalationItem `json:"escalations,omitempty"`
	RequiresAdmin     bool             `json:"requires_admin"`
}

// BayRecord represents a registered bay stored in SQLite.
type BayRecord struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	RepoPath      string `json:"repo_path"`
	ManifestPath  string `json:"manifest_path"`
	TrustedBranch string `json:"trusted_branch"`
	Status        string `json:"status"` // "active" or "pending_admin_approval"
	ManifestYAML  string `json:"manifest_yaml,omitempty"`
	CreatedAt     string `json:"created_at"`
	UpdatedAt     string `json:"updated_at"`
}

// PendingApproval represents a bay waiting in pending_admin_approval (S5, N8).
type PendingApproval struct {
	ID          string           `json:"id"`
	BayID       string           `json:"bay_id"`
	RequestedBy string           `json:"requested_by"`
	Status      string           `json:"status"` // "pending", "approved", "denied"
	Escalations []EscalationItem `json:"escalations"`
	CreatedAt   string           `json:"created_at"`
}

// Service manages factory ceilings, Safe Defaults registration, escalations, and bay registry.
type Service interface {
	Ceilings() Ceilings
	EvaluateRegistration(lm *mseam.LoadedManifest) EvaluationResult
	DiffEscalation(prev, next *mseam.Manifest) []EscalationItem
	RegisterBay(actorID string, lm *mseam.LoadedManifest) (BayRecord, *PendingApproval, error)
	RemoveBay(actorID, bayID string) error
	ListBays() ([]BayRecord, error)
	GetBay(bayID string) (*BayRecord, error)
	ListPending() ([]PendingApproval, error)
	DecidePending(actorID, bayOrApprovalID string, approve bool, note string) (BayRecord, error)
}
