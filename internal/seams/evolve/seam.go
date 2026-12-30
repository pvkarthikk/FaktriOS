// Package evolve defines the evolve.engine capability seam for daemon-graded self-evolution (F20, R3, R4, R8).
package evolve

import "github.com/pvkarthikk/FaktriOS/internal/cordis"

// ServiceKey names the governed evolution engine inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "evolve.engine"

// Proposal lifecycle statuses (spec 12 §2.3).
const (
	StatusObserving = "observing"
	StatusOpen      = "open"
	StatusTrial     = "trial"
	StatusAdopted   = "adopted"
	StatusReverted  = "reverted"
	StatusRejected  = "rejected"
)

// Proposal represents a schema-validated, daemon-graded evolution proposal.
type Proposal struct {
	ID                  string   `json:"proposal_id"`
	Scope               string   `json:"scope"` // "bay" or "factory"
	FactoryID           string   `json:"factory_id"`
	BayID               string   `json:"bay_id,omitempty"`
	ProposedBy          string   `json:"proposed_by"` // "bay-manager" or "factory-manager"
	Category            string   `json:"category"`
	Title               string   `json:"title"`
	Summary             string   `json:"summary"`
	TargetKind          string   `json:"target_kind"` // "faktri-yml", "factory-config", "playbook", "template"
	TargetPath          string   `json:"target_path"`
	Patch               string   `json:"patch"`
	EpisodeIDs          []string `json:"episode_ids"`
	Confidence          float64  `json:"confidence"`      // Daemon-computed (R3)
	Verdict             string   `json:"verdict"`         // Daemon-computed: "pending", "improved", "neutral", "regressed" (R3)
	RequiresAdmin       bool     `json:"requires_admin"`  // Daemon-computed (R3)
	Status              string   `json:"status"`          // "observing", "open", "trial", "adopted", "reverted", "rejected"
	ObserveReasons      []string `json:"observe_reasons,omitempty"`
	TrialOverlayPath    string   `json:"trial_overlay_path,omitempty"`
	BaselineSuccessRate float64  `json:"baseline_success_rate"`
	TrialSuccessRate    float64  `json:"trial_success_rate"`
	PRURL               string   `json:"pr_url,omitempty"`
	RevertReason        string   `json:"revert_reason,omitempty"`
	CreatedAt           string   `json:"created_at"`
	UpdatedAt           string   `json:"updated_at"`
}

// ProposeRequest submits an AI-proposed optimization. The daemon overwrites AIConfidence,
// AIVerdict, and AIRequiresAdmin per R3.
type ProposeRequest struct {
	Scope              string
	BayID              string
	ProposedBy         string
	Category           string
	Title              string
	Summary            string
	TargetKind         string
	TargetPath         string
	Patch              string
	EpisodeIDs         []string
	ProjectedImpactPct *float64
	AIConfidence       float64
	AIVerdict          string
	AIRequiresAdmin    bool
}

// TrialOutcome records a single trial run result for daemon grading.
type TrialOutcome struct {
	Succeeded  bool
	CostUSD    float64
	DurationMS int64
}

// Engine enforces R3 (daemon-computed grading), R4 (local overlay trial -> git-land PR + faktri trust),
// and R8 (off by default + factory-wide open proposal cap).
type Engine interface {
	Enable(enabled bool, maxOpenFactory int, actorID string) error
	Config() (enabled bool, maxOpenFactory int)
	// Propose evaluates an evolution candidate against daemon thresholds (spec 12 §2.1).
	//   - Invalid requests (evolution disabled, missing required fields, invalid scope/target_kind,
	//     empty/unknown/tainted/wrong-bay episode IDs, schema errors, or open-proposal cap reached
	//     when promoting) return a non-nil error.
	//   - Valid candidates whose verified evidence has not yet met all configured thresholds
	//     (min_episodes, min_confidence, min_impact_pct, cooldown) return
	//     Proposal{Status: StatusObserving, ObserveReasons: [...]}, nil with no persisted row,
	//     no open-proposal slot consumed, no approval request, and no user notification.
	//   - Once all thresholds pass, Propose persists (or deduplicates) a single StatusOpen proposal.
	Propose(req ProposeRequest) (Proposal, error)
	Grade(proposalID string) (Proposal, error)
	StartTrial(proposalID, actorID string) (Proposal, error)
	RecordTrialOutcome(proposalID string, outcome TrialOutcome) (Proposal, error)
	Adopt(proposalID, actorID string, prMerged, trustPinned bool) (Proposal, error)
	Revert(proposalID, actorID, reason string) (Proposal, error)
	DirectMutateTrustedBranch(proposalID, actorID string) error
	Get(proposalID string) (*Proposal, error)
	List(status string) ([]Proposal, error)
}
