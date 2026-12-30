package handofflocal_test

import (
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
)

// P0.3: mode: notify must NOT trigger consumer execution.
// P0.4: Invalid payload against consumer input_schema must record schema_mismatch and block execution.
// P0.5: Duplicate Emit/Ingest must enforce idempotency and create zero duplicate runs.
// P0.6: Nested JSONPath when expression filters accurately.
func TestP0_3_4_5_6_Notify_SchemaMismatch_Idempotency_And_JSONPathWhen(t *testing.T) {
	ctx := setupPhase4(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)

	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: p0-prov
  name: P0 Provider
  repo: { url: https://github.com/acme/p0-prov, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdTrue()+`"
`)

	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: p0-notify
  name: P0 Notify Consumer
  repo: { url: https://github.com/acme/p0-notify, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: p0-prov
    alias: p
    on: [release]
    mode: notify
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdTrue()+`"
`)

	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: p0-strict-cons
  name: P0 Strict Consumer
  repo: { url: https://github.com/acme/p0-strict-cons, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: p0-prov
    alias: p
    on: [release]
    mode: auto
    when: "$.payload.meta.env in ['prod', 'staging'] && $.payload.meta.deploy == true"
    input_schema:
      type: object
      required: [version, meta]
      properties:
        version: { type: string }
        meta:
          type: object
          required: [env, deploy]
          properties:
            env: { type: string }
            deploy: { type: boolean }
    map:
      target_env: $.payload.meta.env
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdTrue()+`"
`)

	// 1. Invalid payload -> p0-strict-cons gets schema_mismatch (0 runs) + receipt; p0-notify gets notified (0 runs).
	badEnv, badDels, err := hb.Emit(hoseam.EmitRequest{
		BayID:   "p0-prov",
		RunID:   "run_bad_1",
		Event:   "release",
		Payload: map[string]any{"version": 999},
	})
	if err != nil {
		t.Fatalf("Emit bad payload: %v", err)
	}
	byTarget := map[string]hoseam.Delivery{}
	for _, d := range badDels {
		byTarget[d.TargetBayID] = d
	}
	if byTarget["p0-notify"].Status != "notified" || byTarget["p0-notify"].RunID != "" {
		t.Fatalf("P0.3 expected mode:notify -> notified with no run, got %+v", byTarget["p0-notify"])
	}
	if byTarget["p0-strict-cons"].Status != "schema_mismatch" || byTarget["p0-strict-cons"].RunID != "" {
		t.Fatalf("P0.4 expected schema_mismatch with no run, got %+v", byTarget["p0-strict-cons"])
	}
	if runs, _ := eng.ListRuns("p0-notify", 10); len(runs) != 0 {
		t.Fatalf("P0.3 mode:notify triggered %d runs", len(runs))
	}
	if runs, _ := eng.ListRuns("p0-strict-cons", 10); len(runs) != 0 {
		t.Fatalf("P0.4 invalid payload triggered %d runs", len(runs))
	}
	if ru, _ := rc.Rollup(badEnv.HandoffID); ru.Failed != 1 {
		t.Fatalf("P0.4 expected schema_mismatch receipt counted in failed, got %+v", ru)
	}

	// 2. Valid payload failing nested JSONPath `when` -> filtered_out (0 runs).
	_, filtDels, err := hb.Emit(hoseam.EmitRequest{
		BayID: "p0-prov",
		RunID: "run_filt_1",
		Event: "release",
		Payload: map[string]any{
			"version": "v1.0.0",
			"meta":    map[string]any{"env": "dev", "deploy": true},
		},
	})
	if err != nil {
		t.Fatalf("Emit filtered payload: %v", err)
	}
	for _, d := range filtDels {
		if d.TargetBayID == "p0-strict-cons" && d.Status != "filtered_out" {
			t.Fatalf("P0.6 expected filtered_out for env=dev, got %+v", d)
		}
	}

	// 3. Valid payload matching nested JSONPath `when` -> delivered once; duplicate Emit & Ingest create 0 extra runs!
	okEnv, okDels, err := hb.Emit(hoseam.EmitRequest{
		BayID: "p0-prov",
		RunID: "run_ok_1",
		Event: "release",
		Payload: map[string]any{
			"version": "v2.0.0",
			"meta":    map[string]any{"env": "prod", "deploy": true},
		},
	})
	if err != nil {
		t.Fatalf("Emit ok payload: %v", err)
	}
	var deliveredRunID string
	for _, d := range okDels {
		if d.TargetBayID == "p0-strict-cons" {
			if d.Status != "delivered" || d.RunID == "" {
				t.Fatalf("expected delivered run for p0-strict-cons, got %+v", d)
			}
			deliveredRunID = d.RunID
		}
	}
	// Duplicate Emit with same RunID + Event.
	dupEnv, _, err := hb.Emit(hoseam.EmitRequest{
		BayID: "p0-prov",
		RunID: "run_ok_1",
		Event: "release",
		Payload: map[string]any{
			"version": "v2.0.0",
			"meta":    map[string]any{"env": "prod", "deploy": true},
		},
	})
	if err != nil || dupEnv.HandoffID != okEnv.HandoffID {
		t.Fatalf("P0.5 expected duplicate Emit to return existing handoff %s, got %+v (%v)", okEnv.HandoffID, dupEnv, err)
	}
	// Duplicate Ingest with same envelope.
	if _, err := hb.Ingest(okEnv, false); err != nil {
		t.Fatalf("duplicate Ingest: %v", err)
	}
	runs, _ := eng.ListRuns("p0-strict-cons", 10)
	if len(runs) != 1 || runs[0].ID != deliveredRunID {
		t.Fatalf("P0.5 expected exactly 1 consumer run after duplicate Emit+Ingest, got %+v", runs)
	}
	// Verify nested JSONPath mapping populated target_env = "prod".
	if runs[0].Inputs["target_env"] != "prod" {
		t.Fatalf("P0.6 expected mapped target_env='prod', got %+v", runs[0].Inputs)
	}
}
