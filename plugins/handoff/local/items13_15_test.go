package handofflocal_test

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	cseam "github.com/pvkarthikk/FaktriOS/internal/seams/contract"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	traceseam "github.com/pvkarthikk/FaktriOS/internal/seams/trace"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	telemetryotlp "github.com/pvkarthikk/FaktriOS/plugins/telemetry/otlp"
)

func TestItems13_14_15_EnvelopeMap_RFC8785_And_TraceID(t *testing.T) {
	ctx := setupPhase4(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	tr, _ := cordis.MustUse[traceseam.Recorder](ctx, traceseam.ServiceKey)
	exp, ok := cordis.Use[telemetryotlp.Exporter](ctx, telemetryotlp.ServiceKey)
	if !ok {
		if _, err := ctx.Plugin(telemetryotlp.Plugin, nil); err != nil {
			t.Fatalf("mount telemetry/otlp: %v", err)
		}
		exp, _ = cordis.MustUse[telemetryotlp.Exporter](ctx, telemetryotlp.ServiceKey)
	}
	creg, _ := cordis.MustUse[cseam.Registry](ctx, cseam.ServiceKey)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)

	// Item 14: CanonicalJSON matches RFC 8785 without HTML escaping.
	payload := map[string]any{"z": true, "a": "R&D <v2>"}
	canon, err := hoseam.CanonicalJSON(payload)
	if err != nil {
		t.Fatalf("item 14 CanonicalJSON error: %v", err)
	}
	wantCanon := `{"a":"R&D <v2>","z":true}`
	if string(canon) != wantCanon {
		t.Fatalf("item 14 CanonicalJSON mismatch: got %q, want %q", string(canon), wantCanon)
	}
	wantSum := sha256.Sum256([]byte(wantCanon))
	wantDigest := hex.EncodeToString(wantSum[:])

	// Item 13: register provider and consumer mapping $.payload.version, $.source.bay_id, $.event.
	provYAML := `apiVersion: faktri/v1
bay:
  id: prov-13
  name: Prov 13
  repo: { url: https://github.com/acme/prov-13, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
outputs:
  release:
    version: "1.0.0"
    source: .faktri/outputs/release.json
    schema:
      type: object
      properties:
        a: { type: string }
        z: { type: boolean }
        version: { type: string }
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - { id: verify, role: verify, harness: ci-shell, command: "` + testutil.CmdTrue() + `" }
`
	consYAML := `apiVersion: faktri/v1
bay:
  id: cons-13
  name: Cons 13
  repo: { url: https://github.com/acme/cons-13, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: prov-13
    alias: prov
    on: [release]
    mode: auto
    map:
      sdk_version: $.payload.version
      provider_bay: $.source.bay_id
      handoff_event: $.event
harnesses:
` + testutil.ShellHarnessYAML() + `flow:
  - { id: verify, role: verify, harness: ci-shell, command: "` + testutil.CmdTrue() + `" }
`
	registerGitBay(t, ctx, provYAML)
	registerGitBay(t, ctx, consYAML)

	// Contract compatibility check must NOT flag $.source.bay_id or $.event as missing payload fields.
	plm, _ := ldr.LoadBytes("prov.yml", []byte(provYAML))
	clm, _ := ldr.LoadBytes("cons.yml", []byte(consYAML))
	if creg != nil {
		breaking := creg.CheckConsumer(&plm.Manifest, clm.Manifest.Deps[0], clm.Manifest.Bay.ID, "release")
		if len(breaking) > 0 {
			t.Fatalf("item 13 contract compat flagged envelope metadata map paths: %+v", breaking)
		}
	}

	rootRunID := "run_trace_item15"
	emitPayload := map[string]any{"z": true, "a": "R&D <v2>", "version": "2.0.0"}
	emitCanon, _ := hoseam.CanonicalJSON(emitPayload)
	emitSum := sha256.Sum256(emitCanon)

	env, dels, err := hb.Emit(hoseam.EmitRequest{
		BayID:     "prov-13",
		RunID:     rootRunID,
		RootRunID: rootRunID,
		Event:     "release",
		Payload:   emitPayload,
	})
	if err != nil {
		t.Fatalf("Emit failed: %v", err)
	}
	if env.Contract.PayloadSHA256 != hex.EncodeToString(emitSum[:]) {
		t.Fatalf("item 14 payload_sha256 mismatch: got %s, want %s", env.Contract.PayloadSHA256, hex.EncodeToString(emitSum[:]))
	}

	// Standalone emit digest matches RFC 8785 literal for {"z":true,"a":"R&D <v2>"}.
	env2, _, err := hb.Emit(hoseam.EmitRequest{
		BayID:       "prov-13",
		RunID:       "run_digest_exact",
		RootRunID:   "run_digest_exact",
		Event:       "deploy",
		Payload:     payload,
		DeferDelivery: true,
	})
	if err != nil {
		t.Fatalf("Emit deploy failed: %v", err)
	}
	if env2.Contract.PayloadSHA256 != wantDigest {
		t.Fatalf("item 14 exact digest mismatch: got %s, want %s", env2.Contract.PayloadSHA256, wantDigest)
	}

	// Item 13: consumer run received resolved $.payload.version, $.source.bay_id, $.event.
	if len(dels) != 1 || dels[0].RunID == "" {
		t.Fatalf("item 13 expected 1 dispatched consumer delivery with run_id, got %+v", dels)
	}
	run, err := eng.RunDetail(dels[0].RunID)
	if err != nil || run == nil {
		t.Fatalf("item 13 RunDetail failed: %v", err)
	}
	if run.Inputs["sdk_version"] != "2.0.0" {
		t.Fatalf("item 13 sdk_version mismatch: got %#v", run.Inputs["sdk_version"])
	}
	if run.Inputs["provider_bay"] != "prov-13" {
		t.Fatalf("item 13 provider_bay mismatch (must resolve $.source.bay_id): got %#v", run.Inputs["provider_bay"])
	}
	if run.Inputs["handoff_event"] != "release" {
		t.Fatalf("item 13 handoff_event mismatch: got %#v", run.Inputs["handoff_event"])
	}

	// Item 15: trace_id == hex(SHA-256("faktri-trace" || root_run_id)[:16]) across handoff, trace, and telemetry.
	wantTraceSum := sha256.Sum256([]byte("faktri-trace" + rootRunID))
	wantTraceID := hex.EncodeToString(wantTraceSum[:16])

	if env.Provenance == nil || env.Provenance.Trace == nil || env.Provenance.Trace.TraceID != wantTraceID {
		t.Fatalf("item 15 handoff trace_id mismatch: got %+v, want %s", env.Provenance, wantTraceID)
	}
	tree, err := tr.Tree(rootRunID)
	if err != nil {
		t.Fatalf("item 15 trace.Tree error: %v", err)
	}
	if tree.TraceID != wantTraceID {
		t.Fatalf("item 15 trace.Tree trace_id mismatch: got %s, want %s", tree.TraceID, wantTraceID)
	}
	spans := exp.SpansForTrace(rootRunID)
	if len(spans) == 0 {
		t.Fatalf("item 15 expected telemetry spans for root_run_id %s", rootRunID)
	}
	if spans[0].TraceID != wantTraceID {
		t.Fatalf("item 15 telemetry trace_id mismatch: got %s, want %s", spans[0].TraceID, wantTraceID)
	}
}
