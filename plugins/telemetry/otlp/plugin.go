// Package telemetryotlp exports one OTLP/HTTP JSON trace per cascade keyed by root_run_id (G10, K13).
package telemetryotlp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
)

// ServiceKey names the OTLP span exporter inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "telemetry.otlp"

// Span represents one exported OTLP-compatible span keyed by root_run_id trace ID.
type Span struct {
	TraceID   string         `json:"trace_id"`
	SpanID    string         `json:"span_id"`
	Name      string         `json:"name"`
	BayID     string         `json:"bay_id"`
	RunID     string         `json:"run_id,omitempty"`
	Timestamp string         `json:"timestamp"`
	UnixNano  int64          `json:"unix_nano"`
	Attrs     map[string]any `json:"attributes,omitempty"`
}

// Exporter records and exports spans emitted across a multi-bay cascade via OTLP/HTTP.
type Exporter interface {
	SpansForTrace(rootRunID string) []Span
	AllSpans() []Span
	Flush(ctx context.Context) error
	ExportedCount() int64
	LastExportError() string
}

// Plugin hooks run/event and handoff/emit to export unified cascade traces over OTLP/HTTP (G10, K13).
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
	if _, err := ctx.Waterfall(hoseam.EventEmit, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		env, ok := payload.(*hoseam.Envelope)
		if ok && env != nil {
			exp.add(env.Source.RootRunID, "handoff."+env.Event, env.Source.BayID, env.Source.RunID, map[string]any{"handoff_id": env.HandoffID})
		}
		return next(payload)
	}); err != nil {
		return err
	}

	// K13: Background periodic OTLP/HTTP flush ticker, cleanly stopped & drained on ctx.Dispose().
	loopCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		t := time.NewTicker(5 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-loopCtx.Done():
				return
			case <-t.C:
				fCtx, fCancel := context.WithTimeout(context.Background(), 5*time.Second)
				_ = exp.Flush(fCtx)
				fCancel()
			}
		}
	}()
	ctx.Effect(func() {
		cancel()
		<-done
		if resolveOTLPEndpoint() != "" {
			fCtx, fCancel := context.WithTimeout(context.Background(), 2*time.Second)
			_ = exp.Flush(fCtx)
			fCancel()
		}
	})
	return nil
}

type exporter struct {
	mu       sync.RWMutex
	spans    []Span
	pending  []Span
	exported atomic.Int64
	lastErr  string
}

func resolveOTLPEndpoint() string {
	if ep := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")); ep != "" {
		return ep
	}
	base := strings.TrimRight(strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")), "/")
	if base == "" {
		return ""
	}
	if strings.HasSuffix(base, "/v1/traces") {
		return base
	}
	return base + "/v1/traces"
}

func parseOTLPHeaders() map[string]string {
	out := map[string]string{}
	raw := strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_HEADERS"))
	if raw == "" {
		return out
	}
	for _, pair := range strings.Split(raw, ",") {
		parts := strings.SplitN(strings.TrimSpace(pair), "=", 2)
		if len(parts) == 2 && parts[0] != "" {
			out[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	return out
}

func traceIDFor(rootRunID string) string {
	return traceseam.TraceIDFor(rootRunID)
}

func (e *exporter) add(rootRunID, name, bayID, runID string, attrs map[string]any) {
	if rootRunID == "" {
		rootRunID = runID
	}
	now := time.Now().UTC()
	sh := sha256.Sum256([]byte(rootRunID + ":" + name + ":" + now.Format(time.RFC3339Nano)))
	sp := Span{
		TraceID:   traceIDFor(rootRunID),
		SpanID:    hex.EncodeToString(sh[:8]),
		Name:      name,
		BayID:     bayID,
		RunID:     runID,
		Timestamp: now.Format(time.RFC3339),
		UnixNano:  now.UnixNano(),
		Attrs:     attrs,
	}
	e.mu.Lock()
	e.spans = append(e.spans, sp)
	e.pending = append(e.pending, sp)
	e.mu.Unlock()
}

func (e *exporter) Flush(ctx context.Context) error {
	endpoint := resolveOTLPEndpoint()
	if endpoint == "" {
		return nil
	}
	e.mu.Lock()
	if len(e.pending) == 0 {
		e.mu.Unlock()
		return nil
	}
	batch := append([]Span(nil), e.pending...)
	e.pending = nil
	e.mu.Unlock()

	otlpSpans := make([]map[string]any, 0, len(batch))
	for _, sp := range batch {
		attrs := []map[string]any{
			{"key": "faktri.bay_id", "value": map[string]any{"stringValue": sp.BayID}},
		}
		if sp.RunID != "" {
			attrs = append(attrs, map[string]any{"key": "faktri.run_id", "value": map[string]any{"stringValue": sp.RunID}})
		}
		for k, v := range sp.Attrs {
			attrs = append(attrs, map[string]any{"key": k, "value": map[string]any{"stringValue": fmt.Sprintf("%v", v)}})
		}
		ts := strconv.FormatInt(sp.UnixNano, 10)
		otlpSpans = append(otlpSpans, map[string]any{
			"traceId":           sp.TraceID,
			"spanId":            sp.SpanID,
			"name":              sp.Name,
			"kind":              1,
			"startTimeUnixNano": ts,
			"endTimeUnixNano":   ts,
			"attributes":        attrs,
		})
	}
	payload, _ := json.Marshal(map[string]any{
		"resourceSpans": []map[string]any{
			{
				"resource": map[string]any{
					"attributes": []map[string]any{
						{"key": "service.name", "value": map[string]any{"stringValue": "faktrios"}},
					},
				},
				"scopeSpans": []map[string]any{
					{
						"scope": map[string]any{"name": "faktrios/telemetry-otlp"},
						"spans": otlpSpans,
					},
				},
			},
		},
	})

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		e.requeue(batch, err)
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range parseOTLPHeaders() {
		req.Header.Set(k, v)
	}
	resp, err := (&http.Client{Timeout: 10 * time.Second}).Do(req)
	if err != nil {
		e.requeue(batch, err)
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 300 {
		err = fmt.Errorf("OTLP HTTP %d from %s", resp.StatusCode, endpoint)
		e.requeue(batch, err)
		return err
	}
	e.exported.Add(int64(len(batch)))
	e.mu.Lock()
	e.lastErr = ""
	e.mu.Unlock()
	return nil
}

func (e *exporter) requeue(batch []Span, err error) {
	e.mu.Lock()
	e.pending = append(batch, e.pending...)
	if len(e.pending) > 5000 {
		e.pending = e.pending[len(e.pending)-5000:]
	}
	e.lastErr = err.Error()
	e.mu.Unlock()
}

func (e *exporter) ExportedCount() int64 { return e.exported.Load() }

func (e *exporter) LastExportError() string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return e.lastErr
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
