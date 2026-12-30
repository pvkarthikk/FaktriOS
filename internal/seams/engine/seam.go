// Package engine defines the engine.scheduler capability seam and run lifecycle events (F1, F2, F10, F21, Q1-Q4).
package engine

import (
	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
)

// ServiceKey names the run scheduler & execution engine inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "engine.scheduler"

// EventPreStage fires as a waterfall before each stage executes (used by Q3 checks, pause, taint, etc.).
var EventPreStage = cordis.EventSpec{
	Name: "run/pre-stage",
	Mode: cordis.ModeWaterfall,
}

// EventPostStage fires as a waterfall after each stage executes (used by artifacts, memory, metrics).
var EventPostStage = cordis.EventSpec{
	Name: "run/post-stage",
	Mode: cordis.ModeWaterfall,
}

// EventRun broadcasts non-blocking run/stage status transitions (used by metrics, OTLP, Web UI WS).
var EventRun = cordis.EventSpec{
	Name: "run/event",
	Mode: cordis.ModeEmit,
}

// StageHookPayload flows through run/pre-stage and run/post-stage waterfalls.
type StageHookPayload struct {
	Run         *Run
	Stage       mseam.Stage
	Manifest    *mseam.Manifest
	Workdir     string
	Attempt     int
	Simulate    bool
	Skipped     bool
	SkipReason  string
	Cancel      bool
	CancelCode  string
	ExitCode    int
	CostUSD     float64
	Outputs     map[string]any
}

// RunEventPayload is emitted on run/event for observers.
type RunEventPayload struct {
	RootRunID string         `json:"root_run_id"`
	RunID     string         `json:"run_id"`
	BayID     string         `json:"bay_id"`
	StageID   string         `json:"stage_id,omitempty"`
	Kind      string         `json:"kind"` // "run_queued", "run_started", "stage_started", "stage_finished", "run_paused", "run_completed", "run_failed", "run_canceled", "run_rejected"
	Status    string         `json:"status"`
	CostUSD   float64        `json:"cost_usd,omitempty"`
	Detail    map[string]any `json:"detail,omitempty"`
}

// EnqueueRequest submits a task to a bay's assembly line scheduler.
type EnqueueRequest struct {
	BayID            string         `json:"bay_id"`
	RootRunID        string         `json:"root_run_id,omitempty"`
	TriggerType      string         `json:"trigger_type"` // "cli", "git", "cron", "handoff", "tracker", "preflight", "simulate"
	Event            string         `json:"event,omitempty"`
	InitiatorID      string         `json:"initiator_id"`
	GitAuthorEmail   string         `json:"git_author_email,omitempty"`
	HandoffID        string         `json:"handoff_id,omitempty"`
	Mode             string         `json:"mode,omitempty"`       // "queue" (default) or "parallel"
	QueueGate        string         `json:"queue_gate,omitempty"` // "" (manifest default), "wait-merge", "stack"
	Environment      string         `json:"environment,omitempty"`
	BranchName       string         `json:"branch_name,omitempty"`
	Inputs           map[string]any `json:"inputs,omitempty"`
	Simulate         bool           `json:"simulate,omitempty"`
	Preflight        bool           `json:"preflight,omitempty"`
	AutoApprove      bool           `json:"auto_approve,omitempty"`
	ForceRunNow      bool           `json:"force_run_now,omitempty"` // synchronous execution helper
}

// Run represents a persisted bay execution record.
type Run struct {
	ID               string         `json:"id"`
	RootRunID        string         `json:"root_run_id"`
	BayID            string         `json:"bay_id"`
	TriggerType      string         `json:"trigger_type"`
	Event            string         `json:"event,omitempty"`
	InitiatorID      string         `json:"initiator_id"`
	GitAuthorEmail   string         `json:"git_author_email,omitempty"`
	HandoffID        string         `json:"handoff_id,omitempty"`
	Mode             string         `json:"mode"`
	QueueGate        string         `json:"queue_gate"`
	StackParentRunID string         `json:"stack_parent_run_id,omitempty"`
	StackDepth       int            `json:"stack_depth"`
	LineID           string         `json:"line_id,omitempty"`
	BranchName       string         `json:"branch_name,omitempty"`
	PRURL            string         `json:"pr_url,omitempty"`
	Status           string         `json:"status"` // queued, awaiting_merge:<id>, running, awaiting_approval, awaiting_pr_merge, completed, failed, canceled, rejected
	CancelReason     string         `json:"cancel_reason,omitempty"`
	BoundDigest      string         `json:"bound_digest,omitempty"`
	ApprovalID       string         `json:"approval_id,omitempty"`
	CostUSD          float64        `json:"cost_usd"`
	ConflictRetries  int            `json:"conflict_retries"`
	Inputs           map[string]any `json:"inputs,omitempty"`
	Outputs          map[string]any `json:"outputs,omitempty"`
	CreatedAt        string         `json:"created_at"`
	StartedAt        string         `json:"started_at,omitempty"`
	FinishedAt       string         `json:"finished_at,omitempty"`
	Stages           []StageRecord  `json:"stages,omitempty"`
}

// StageRecord records one stage attempt inside a Run.
type StageRecord struct {
	ID         string  `json:"id"`
	RunID      string  `json:"run_id"`
	StageID    string  `json:"stage_id"`
	Role       string  `json:"role"`
	Status     string  `json:"status"` // pending, running, passed, failed, skipped, simulated_skipped, paused
	Attempt    int     `json:"attempt"`
	ExitCode   int     `json:"exit_code"`
	CostUSD    float64 `json:"cost_usd"`
	Logs       string  `json:"logs,omitempty"`
	StartedAt  string  `json:"started_at,omitempty"`
	FinishedAt string  `json:"finished_at,omitempty"`
}

// QueueView summarizes active lines and queued runs for a bay.
type QueueView struct {
	BayID         string `json:"bay_id"`
	MaxLines      int    `json:"max_lines"`
	ActiveLines   []Run  `json:"active_lines"`
	QueuedRuns    []Run  `json:"queued_runs"`
	AwaitingMerge []Run  `json:"awaiting_merge"`
}

// Scheduler manages queued and parallel assembly-line execution for bays.
type Scheduler interface {
	Enqueue(req EnqueueRequest) (Run, error)
	ResumeAfterApproval(runID string) (Run, error)
	MarkPRMerged(runID, reviewerID string) (Run, error)
	ProcessQueue(bayID string) ([]Run, error)
	Cancel(runID, reason string) error
	Reject(runID, reason string) error
	QueueStatus(bayID string) (QueueView, error)
	RunDetail(runID string) (*Run, error)
	ListRuns(bayID string, limit int) ([]Run, error)
	Logs(runID, stageID string) (string, error)
}
