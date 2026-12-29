// Package telemetryotlp exports one OTLP trace per cascade keyed by root_run_id (G10).
package telemetryotlp

import (
	"crypto/sha256"
	"encoding/hex"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
)

// ServiceKey names the OTLP span exporter buffer inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "telemetry.otlp"

// Span represents one exported OTLP-compatible span keyed by root_run_id trace ID.
type Span struct {
	TraceID   string         `json:"trace_id"`
	SpanID    string         `json:"span_id"`
	Name      string         `json:"name"`
	BayID     string         `json:"bay_id"`
	RunID     string         `json:"run_id,omitempty"`
	Timestamp string         `json:"timestamp"`
	Attrs     map[string]any `json:"attributes,omitempty"`
}

// Exporter records spans emitted across a multi-bay cascade.
type Exporter interface {
	SpansForTrace(rootRunID string) []Span
	AllSpans() []Span
}

// Plugin hooks run/event and handoff/emit to export unified cascade traces (G10).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string                { return "telemetry/otlp" }
func (plugin) Inject() []cordis.Dependency { return nil }

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	exp := &exporter{}
	if _, err := ctx.Provide(ServiceKey, exp); err != nil {
		return err
	}
	if _, err := ctx.On(engseam.EventRun, func(_ *cordis.Context, payload any) {
		ev, ok := payload.(engseam.RunEventPayload)
		if !ok {
			return
		}
		exp.add(ev.RootRunID, "run."+ev.Kind, ev.BayID, ev.RunID, map[string]any{"status": ev.Status, "stage": ev.StageID})
	}); err != nil {
		return err
	}
	_, err := ctx.Waterfall(hoseam.EventEmit, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		env, ok := payload.(*hoseam.Envelope)
		if ok && env != nil {
			exp.add(env.Source.RootRunID, "handoff."+env.Event, env.Source.BayID, env.Source.RunID, map[string]any{"handoff_id": env.HandoffID})
		}
		return next(payload)
	})
	return err
}

type exporter struct {
	mu    sync.RWMutex
	spans []Span
}

func traceIDFor(rootRunID string) string {
	h := sha256.Sum256([]byte(rootRunID))
	return hex.EncodeToString(h[:16])
}

func (e *exporter) add(rootRunID, name, bayID, runID string, attrs map[string]any) {
	if rootRunID == "" {
		rootRunID = runID
	}
	sh := sha256.Sum256([]byte(rootRunID + ":" + name + ":" + time.Now().UTC().Format(time.RFC3339Nano)))
	e.mu.Lock()
	e.spans = append(e.spans, Span{
		TraceID:   traceIDFor(rootRunID),
		SpanID:    hex.EncodeToString(sh[:8]),
		Name:      name,
		BayID:     bayID,
		RunID:     runID,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
		Attrs:     attrs,
	})
	e.mu.Unlock()
}

func (e *exporter) SpansForTrace(rootRunID string) []Span {
	tid := traceIDFor(rootRunID)
	e.mu.RLock()
	defer e.mu.RUnlock()
	var out []Span
	for _, s := range e.spans {
		if s.TraceID == tid {
			out = append(out, s)
		}
	}
	return out
}

func (e *exporter) AllSpans() []Span {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]Span, len(e.spans))
	copy(out, e.spans)
	return out
}
