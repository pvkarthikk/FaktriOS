package telemetryotlp_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	telemetryotlp "github.com/pvkarthikk/FaktriOS/plugins/telemetry/otlp"
)

func TestK13_OTLPHTTPExport(t *testing.T) {
	var gotPath string
	var gotAuth string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "Authorization=Bearer otel-key")

	ctx := cordis.New()
	t.Cleanup(ctx.Dispose)
	if _, err := ctx.Plugin(telemetryotlp.Plugin, nil); err != nil {
		t.Fatalf("mount telemetry/otlp: %v", err)
	}
	ctx.Emit(engseam.EventRun, engseam.RunEventPayload{
		RootRunID: "root_1",
		RunID:     "run_1",
		BayID:     "api-svc",
		Kind:      "run_started",
		Status:    "running",
	})

	exp, _ := cordis.MustUse[telemetryotlp.Exporter](ctx, telemetryotlp.ServiceKey)
	if err := exp.Flush(context.Background()); err != nil {
		t.Fatalf("Flush failed: %v", err)
	}
	if gotPath != "/v1/traces" || gotAuth != "Bearer otel-key" {
		t.Fatalf("K13 unexpected OTLP request: path=%q auth=%q", gotPath, gotAuth)
	}
	if exp.ExportedCount() != 1 {
		t.Fatalf("K13 expected ExportedCount=1, got %d", exp.ExportedCount())
	}
	if _, ok := gotBody["resourceSpans"]; !ok {
		t.Fatalf("K13 expected resourceSpans payload, got %#v", gotBody)
	}
}
