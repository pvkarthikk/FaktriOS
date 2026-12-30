package handofflocal_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
)

// P1.14: mode:approve creates real approval.service records, rejecting emits rejected receipt,
// approving dispatches preserving dep mappings, and pause/resume preserves notify & approve modes.
func TestP1_14_HandoffApprovalsAndPauseResumeModePreservation(t *testing.T) {
	ctx := setupPhase4(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	ps, _ := cordis.MustUse[pauseseam.Controller](ctx, pauseseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_ = au.AddUser("usr_admin", "usr_approver", "Approver", authseam.RoleApprover)

	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: p1-prov
  name: P1 Provider
  repo: { url: https://github.com/acme/p1-prov, trusted_branch: main, root: . }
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
  id: p1-gated
  name: P1 Gated Consumer
  repo: { url: https://github.com/acme/p1-gated, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: p1-prov
    alias: prov
    on: [release]
    mode: approve
    map:
      sdk_ver: $.payload.version
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdCheckFileContains(".faktri/run-context/inputs.json", "2.3.4")+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdTrue()+`"
`)

	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: p1-notify
  name: P1 Notify Consumer
  repo: { url: https://github.com/acme/p1-notify, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: p1-prov
    alias: prov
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

	// 1. Emit #1 -> p1-gated gets pending_approval with real approval.service record.
	env1, dels1, err := hb.Emit(hoseam.EmitRequest{
		BayID: "p1-prov", RunID: "r1", Event: "release", Payload: map[string]any{"version": "2.3.4"},
	})
	if err != nil {
		t.Fatalf("Emit #1: %v", err)
	}
	var gated1 hoseam.Delivery
	for _, d := range dels1 {
		if d.TargetBayID == "p1-gated" {
			gated1 = d
		}
	}
	if gated1.Status != "pending_approval" || gated1.ApprovalID == "" {
		t.Fatalf("P1.14 expected pending_approval with ApprovalID, got %+v", gated1)
	}
	apr1, err := ap.Get(gated1.ApprovalID)
	if err != nil || apr1 == nil || apr1.Kind != "handoff_delivery" || apr1.Status != "pending" {
		t.Fatalf("P1.14 expected real handoff_delivery approval record, got %+v (%v)", apr1, err)
	}
	// Approve via delivery ID -> approval record decided + run launched with mapped sdk_ver=2.3.4!
	approvedDel, err := hb.ApproveDelivery(gated1.ID, "usr_approver")
	if err != nil || approvedDel.Status != "delivered" || approvedDel.RunID == "" {
		t.Fatalf("P1.14 ApproveDelivery failed: %+v (%v)", approvedDel, err)
	}
	if run, err := eng.RunDetail(approvedDel.RunID); err != nil || run == nil || run.Status != "completed" {
		t.Fatalf("P1.14 approved delivery run did not complete with mapped sdk_ver: %+v (%v)", run, err)
	}
	apr1After, _ := ap.Get(gated1.ApprovalID)
	if apr1After.Status != "approved" {
		t.Fatalf("P1.14 expected approval record status=approved, got %s", apr1After.Status)
	}
	_ = env1

	// 2. Emit #2 -> reject delivery -> rejected status + rejected receipt + no run!
	env2, dels2, err := hb.Emit(hoseam.EmitRequest{
		BayID: "p1-prov", RunID: "r2", Event: "release", Payload: map[string]any{"version": "2.4.0"},
	})
	if err != nil {
		t.Fatalf("Emit #2: %v", err)
	}
	var gated2 hoseam.Delivery
	for _, d := range dels2 {
		if d.TargetBayID == "p1-gated" {
			gated2 = d
		}
	}
	rejDel, err := hb.RejectDelivery(gated2.ID, "usr_approver", "incompatible release")
	if err != nil || rejDel.Status != "rejected" || rejDel.RunID != "" {
		t.Fatalf("P1.14 RejectDelivery failed: %+v (%v)", rejDel, err)
	}
	ru2, _ := rc.Rollup(env2.HandoffID)
	foundRejected := false
	for _, r := range ru2.Receipts {
		if r.Responder.BayID == "p1-gated" && r.Outcome == "rejected" {
			foundRejected = true
		}
	}
	if !foundRejected {
		t.Fatalf("P1.14 expected rejected receipt for p1-gated, got %+v", ru2.Receipts)
	}

	// 3. Pause p1-prov -> p1-gated and p1-prov -> p1-notify, emit, resume -> modes MUST be preserved!
	_, _ = ps.Pause("link:p1-prov:p1-gated", "usr_admin", "freeze")
	_, _ = ps.Pause("link:p1-prov:p1-notify", "usr_admin", "freeze")
	env3, _, err := hb.Emit(hoseam.EmitRequest{
		BayID: "p1-prov", RunID: "r3", Event: "release", Payload: map[string]any{"version": "2.5.0"},
	})
	if err != nil {
		t.Fatalf("Emit #3: %v", err)
	}
	_ = ps.Resume("link:p1-prov:p1-gated", "usr_admin")
	_ = ps.Resume("link:p1-prov:p1-notify", "usr_admin")
	if _, err := hb.DrainPausedLink("p1-prov", "p1-gated"); err != nil {
		t.Fatalf("DrainPausedLink gated: %v", err)
	}
	if _, err := hb.DrainPausedLink("p1-prov", "p1-notify"); err != nil {
		t.Fatalf("DrainPausedLink notify: %v", err)
	}
	dels3, _ := hb.Deliveries(env3.HandoffID)
	for _, d := range dels3 {
		if d.TargetBayID == "p1-gated" && (d.Status != "pending_approval" || d.ApprovalID == "" || d.RunID != "") {
			t.Fatalf("P1.14 resume must preserve mode:approve, got %+v", d)
		}
		if d.TargetBayID == "p1-notify" && (d.Status != "notified" || d.RunID != "") {
			t.Fatalf("P1.14 resume must preserve mode:notify, got %+v", d)
		}
	}
}

// P1.16: Per-consumer latest isolation, deps_sync:all freshness window, and sibling hydration.
func TestP1_16_PerConsumerLatest_Freshness_And_SiblingHydration(t *testing.T) {
	ctx := setupPhase4(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)

	for _, id := range []string{"sib-a", "sib-b"} {
		registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: `+id+`
  name: `+id+`
  repo: { url: https://github.com/acme/`+id+`, trusted_branch: main, root: . }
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
	}

	// Consumer auto-syncs both sib-a and sib-b within 1h freshness window and verifies sibling hydration.
	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: sync-consumer
  name: Sync Consumer
  repo: { url: https://github.com/acme/sync-consumer, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps_sync:
  strategy: all
  wait_for: [a, b]
  window: 1h
deps:
  - bay: sib-a
    alias: a
    on: [release]
    mode: auto
    map:
      ver_a: $.payload.version
  - bay: sib-b
    alias: b
    on: [release]
    mode: auto
    map:
      ver_b: $.payload.version
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: build
    role: build
    harness: ci-shell
    command: "`+testutil.CmdCheckFileContains(".faktri/run-context/inputs.json", "A-1.0")+`"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "`+testutil.CmdCheckFileContains(".faktri/run-context/inputs.json", "B-2.0")+`"
`)

	// Gated consumer must NOT see sib-a's latest until approved!
	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: gated-isolated
  name: Gated Isolated
  repo: { url: https://github.com/acme/gated-isolated, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: sib-a
    alias: a
    on: [release]
    mode: approve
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

	// 1. Emit sib-a -> sync-consumer waits (waiting_sync); sync-consumer latest sees it, gated-isolated does NOT.
	envA, delsA, err := hb.Emit(hoseam.EmitRequest{
		BayID: "sib-a", RunID: "sa1", Event: "release", Payload: map[string]any{"version": "A-1.0"},
	})
	if err != nil {
		t.Fatalf("Emit sib-a: %v", err)
	}
	for _, d := range delsA {
		if d.TargetBayID == "sync-consumer" && d.Status != "waiting_sync" {
			t.Fatalf("P1.16 expected waiting_sync, got %+v", d)
		}
	}
	if lat, _ := hb.LatestForConsumer("sync-consumer", "sib-a"); lat == nil || lat.HandoffID != envA.HandoffID {
		t.Fatalf("P1.16 expected sync-consumer latest=%s, got %+v", envA.HandoffID, lat)
	}
	if lat, _ := hb.LatestForConsumer("gated-isolated", "sib-a"); lat != nil {
		t.Fatalf("P1.16 gated-isolated must NOT see unapproved sib-a latest, got %+v", lat)
	}

	// 2. Age sib-a envelope outside 1h window -> emitting sib-b must hold sync-consumer in waiting_sync!
	db, _ := st.DB()
	oldTS := time.Now().UTC().Add(-2 * time.Hour).Format(time.RFC3339)
	oldRaw := strings.Replace(func() string {
		var s string
		_ = db.QueryRow(`SELECT envelope_json FROM handoff_envelopes WHERE handoff_id = ?`, envA.HandoffID).Scan(&s)
		return s
	}(), envA.Source.EmittedAt, oldTS, 1)
	_, _ = db.Exec(`UPDATE handoff_envelopes SET envelope_json = ? WHERE handoff_id = ?`, oldRaw, envA.HandoffID)

	_, delsBStale, err := hb.Emit(hoseam.EmitRequest{
		BayID: "sib-b", RunID: "sb1", Event: "release", Payload: map[string]any{"version": "B-2.0"},
	})
	if err != nil {
		t.Fatalf("Emit sib-b stale check: %v", err)
	}
	for _, d := range delsBStale {
		if d.TargetBayID == "sync-consumer" && d.Status != "waiting_sync" {
			t.Fatalf("P1.16 stale sibling outside 1h window must keep waiting_sync, got %+v", d)
		}
	}

	// 3. Emit fresh sib-a -> both siblings now fresh -> dispatches sync-consumer with BOTH A-1.0 and B-2.0 hydrated!
	_, delsAFresh, err := hb.Emit(hoseam.EmitRequest{
		BayID: "sib-a", RunID: "sa2", Event: "release", Payload: map[string]any{"version": "A-1.0"},
	})
	if err != nil {
		t.Fatalf("Emit sib-a fresh: %v", err)
	}
	var runID string
	for _, d := range delsAFresh {
		if d.TargetBayID == "sync-consumer" {
			if d.Status != "delivered" || d.RunID == "" {
				t.Fatalf("P1.16 expected delivered after both siblings fresh, got %+v", d)
			}
			runID = d.RunID
		}
	}
	if run, err := eng.RunDetail(runID); err != nil || run == nil || run.Status != "completed" {
		t.Fatalf("P1.16 expected both sibling payloads hydrated into inputs.json and run completed, got %+v (%v)", run, err)
	}
	_ = os.RemoveAll(filepath.Join(t.TempDir(), "unused"))
}
