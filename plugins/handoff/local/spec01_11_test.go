package handofflocal_test

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
)

func TestSPEC01_RetryVsReplayRollupAndSPEC10_LegacyCompat(t *testing.T) {
	ctx := setupPhase4(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)

	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: spec01-prov
  name: Prov
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)
	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: spec01-cons
  name: Cons
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - { bay: spec01-prov, on: [release], mode: auto }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)

	env, dels1, err := hb.Emit(hoseam.EmitRequest{BayID: "spec01-prov", Event: "release", Payload: map[string]any{"v": "1"}})
	if err != nil {
		t.Fatal(err)
	}
	if !hoseam.IsValidULID(env.HandoffID) {
		t.Fatalf("SPEC-10: expected canonical ULID, got %q", env.HandoffID)
	}
	// Two transport retries MUST reuse existing delivery ID and create zero extra runs.
	retry1, err := hb.Ingest(env, false)
	if err != nil || len(retry1) != 1 || retry1[0].ID != dels1[0].ID {
		t.Fatalf("retry1 mismatch: %+v err=%v", retry1, err)
	}
	retry2, err := hb.Ingest(env, false)
	if err != nil || len(retry2) != 1 || retry2[0].ID != dels1[0].ID {
		t.Fatalf("retry2 mismatch: %+v err=%v", retry2, err)
	}
	// One explicit replay produces a new delivery ID + receipt, but Rollup still counts 1 consumer!
	replayed, err := hb.Replay(env.HandoffID)
	if err != nil || len(replayed) != 1 || replayed[0].ID == dels1[0].ID {
		t.Fatalf("explicit replay must allocate new delivery ID: orig=%s replayed=%+v err=%v", dels1[0].ID, replayed, err)
	}
	ru, err := rc.Rollup(env.HandoffID)
	if err != nil {
		t.Fatal(err)
	}
	if ru.Total != 1 || ru.Succeeded != 1 || ru.Summary != "1 of 1 dependents green" {
		t.Fatalf("SPEC-01 rollup double-counted consumer: total=%d succ=%d summary=%q receipts=%d", ru.Total, ru.Succeeded, ru.Summary, len(ru.Receipts))
	}

	// SPEC-10: malformed IDs rejected by Ingest; historical persisted ho_legacy123 readable & replayable byte-identically.
	bad := env
	bad.HandoffID = "not-a-ulid"
	bad.IdempotencyKey = "bad-key"
	if _, err := hb.Ingest(bad, false); err == nil {
		t.Fatal("expected malformed handoff_id rejected")
	}
	db, _ := st.DB()
	legacy := env
	legacy.HandoffID = "ho_legacy123"
	legacy.IdempotencyKey = "legacy-key"
	legacyBytes, _ := json.Marshal(legacy)
	if _, err := db.Exec(`INSERT INTO handoff_envelopes (handoff_id, idempotency_key, event, source_factory_id, source_bay_id, source_run_id, root_run_id, epoch, sequence, supersedes_handoff_id, tainted, withdrawn, envelope_json, emitted_at)
		VALUES ('ho_legacy123', 'legacy-key', 'release', 'local-factory', 'spec01-prov', 'r_leg', 'r_leg', 1, 1, '', 0, 0, ?, ?)`, string(legacyBytes), legacy.Source.EmittedAt); err != nil {
		t.Fatal(err)
	}
	gotLegacy, err := hb.Get("ho_legacy123")
	if err != nil || gotLegacy == nil || gotLegacy.HandoffID != "ho_legacy123" {
		t.Fatalf("expected historical ho_legacy123 readable: %+v err=%v", gotLegacy, err)
	}
	if _, err := hb.Replay("ho_legacy123"); err != nil {
		t.Fatalf("expected historical ho_legacy123 replayable: %v", err)
	}
	var afterRaw string
	_ = db.QueryRow(`SELECT envelope_json FROM handoff_envelopes WHERE handoff_id = 'ho_legacy123'`).Scan(&afterRaw)
	if afterRaw != string(legacyBytes) {
		t.Fatal("SPEC-10: legacy envelope_json mutated on replay")
	}
}

func TestSPEC03_RejectNotifyOnlyWaitForAndPendingApprovalBarrier(t *testing.T) {
	ctx := setupPhase4(t)
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	val, _ := cordis.MustUse[mseam.Validator](ctx, mseam.ValidatorKey)
	dir := t.TempDir()
	path := filepath.Join(dir, "faktri.yml")
	_ = os.WriteFile(path, []byte(`apiVersion: faktri/v1
bay:
  id: bad-sync
  name: Bad Sync
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - { alias: a, bay: prov-a, on: [release], mode: notify }
deps_sync:
  strategy: all
  wait_for: [a]
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`), 0o644)
	lm, err := ldr.LoadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	diags := val.Validate(lm, mseam.ValidateOptions{})
	found := false
	for _, d := range diags {
		if strings.Contains(d.Message, "notify-only") {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected notify-only wait_for diagnostic, got: %+v", diags)
	}
}

func TestSPEC11_ProducerApprovalBoundAndConsumerDecisionKeepsEnvelopeImmutable(t *testing.T) {
	ctx := setupPhase4(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	ap, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	_ = au.AddUser("usr_admin", "usr_appr", "Appr", authseam.RoleApprover)

	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: s11-prov
  name: Prov
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)
	registerGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: s11-cons
  name: Cons
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - { bay: s11-prov, on: [release], mode: approve }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: build, role: build, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: verify, role: verify, harness: ci-shell, needs: [build], command: "`+testutil.CmdTrue()+`" }
`)

	// Partial approver (missing approved_digest) MUST fail before sealing.
	if _, _, err := hb.Emit(hoseam.EmitRequest{
		BayID:   "s11-prov",
		Event:   "release",
		Payload: map[string]any{"v": "1"},
		Approver: &hoseam.Approver{
			PrincipalID: "usr_appr",
			Role:        "approver",
			AuthMethod:  "cli-session",
			ApprovedAt:  "2026-12-30T00:00:00Z",
			ApprovalID:  "apr_123",
		},
	}); err == nil {
		t.Fatal("expected partial producer Approver rejected")
	}

	// Valid producer approval ID + 64-hex digest seals under signature.
	apr, err := ap.CreateCombined(appseam.CreateRequest{
		RunID:       "r_prod",
		BayID:       "s11-prov",
		Kind:        appseam.SubjectRunReview,
		BoundDigest: "sha256:" + strings.Repeat("b", 64),
	})
	if err != nil {
		t.Fatal(err)
	}
	decided, err := ap.Decide(apr.ID, apr.BoundDigest, "usr_appr", true, "lgtm")
	if err != nil {
		t.Fatal(err)
	}
	env, dels, err := hb.Emit(hoseam.EmitRequest{
		BayID:   "s11-prov",
		Event:   "release",
		Payload: map[string]any{"v": "1"},
		Approver: &hoseam.Approver{
			PrincipalID:    decided.DecidedBy,
			Role:           decided.ApproverRole,
			AuthMethod:     decided.AuthMethod,
			ApprovedAt:     decided.DecidedAt,
			ApprovalID:     decided.ID,
			ApprovedDigest: strings.Repeat("b", 64),
		},
	})
	if err != nil || len(dels) != 1 || dels[0].Status != "pending_approval" {
		t.Fatalf("emit failed: dels=%+v err=%v", dels, err)
	}

	db, _ := st.DB()
	var rawBefore string
	_ = db.QueryRow(`SELECT envelope_json FROM handoff_envelopes WHERE handoff_id = ?`, env.HandoffID).Scan(&rawBefore)

	// Consumer approves delivery -> envelope_json MUST remain byte-identical!
	if _, err := hb.ApproveDelivery(dels[0].ID, "usr_appr"); err != nil {
		t.Fatalf("ApproveDelivery: %v", err)
	}
	var rawAfter string
	_ = db.QueryRow(`SELECT envelope_json FROM handoff_envelopes WHERE handoff_id = ?`, env.HandoffID).Scan(&rawAfter)
	if !bytes.Equal([]byte(rawBefore), []byte(rawAfter)) {
		t.Fatal("SPEC-11: consumer approval mutated signed envelope_json")
	}
	var storedAprID string
	_ = db.QueryRow(`SELECT approval_id FROM consumer_latest_handoffs WHERE consumer_bay_id = 's11-cons' AND provider_bay_id = 's11-prov'`).Scan(&storedAprID)
	if storedAprID == "" {
		t.Fatal("expected consumer approval_id stored separately in consumer_latest_handoffs")
	}
}
