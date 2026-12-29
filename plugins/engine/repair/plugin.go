// Package enginerepair provides S2-isolated run-context writers for inputs.json,
// repair-feedback.json (F2), and conflict-feedback.json (Q2).
package enginerepair

import (
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
)

// ServiceKey names the run-context feedback helper inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "engine.repair"

// Plugin provides engine.repair for structured, read-only run-context feedback files.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string                { return "engine/repair" }
func (plugin) Inject() []cordis.Dependency { return nil }

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	_, err := ctx.Provide(ServiceKey, &Writer{})
	return err
}

// RepairFeedback is serialized to .faktri/run-context/repair-feedback.json (F2).
type RepairFeedback struct {
	RunID         string `json:"run_id"`
	FailedStageID string `json:"failed_stage_id"`
	Round         int    `json:"round"`
	ExitCode      int    `json:"exit_code"`
	Logs          string `json:"logs,omitempty"`
}

// ConflictFeedback is serialized to .faktri/run-context/conflict-feedback.json (Q2).
type ConflictFeedback struct {
	RunID         string   `json:"run_id"`
	BaseBranch    string   `json:"base_branch"`
	Retry         int      `json:"retry"`
	ConflictFiles []string `json:"conflict_files"`
	Message       string   `json:"message"`
}

// Writer materializes structured JSON files under .faktri/run-context/ (S2).
type Writer struct{}

func (w *Writer) WriteInputs(workdir string, inputs map[string]any) (string, error) {
	if inputs == nil {
		inputs = map[string]any{}
	}
	return writeContextJSON(workdir, "inputs.json", inputs)
}

func (w *Writer) WriteRepairFeedback(workdir string, fb RepairFeedback) (string, error) {
	return writeContextJSON(workdir, "repair-feedback.json", fb)
}

func (w *Writer) WriteConflictFeedback(workdir string, fb ConflictFeedback) (string, error) {
	return writeContextJSON(workdir, "conflict-feedback.json", fb)
}

func writeContextJSON(workdir, name string, v any) (string, error) {
	dir := filepath.Join(workdir, ".faktri", "run-context")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	p := filepath.Join(dir, name)
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", err
	}
	// Remove read-only bit if rewriting between repair rounds.
	_ = os.Chmod(p, 0o644)
	if err := os.WriteFile(p, b, 0o444); err != nil {
		return "", err
	}
	return p, nil
}
