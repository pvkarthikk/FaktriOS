package enginequeue_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	appseam "github.com/pvkarthikk/FaktriOS/internal/seams/approval"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func TestItem1_CLIGateRejectionFinalizesRejectedAndDrainsQueue(t *testing.T) {
	ctx, _ := setupEngineCtx(t, "solo")
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)
	approv, _ := cordis.MustUse[appseam.Service](ctx, appseam.ServiceKey)
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	tok, _, err := au.Login("usr_admin")
	if err != nil {
		t.Fatalf("login: %v", err)
	}
	if err := ks.Set("cli.session.token", []byte(tok)); err != nil {
		t.Fatalf("store cli token: %v", err)
	}

	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: rej-cli
  name: Reject CLI Bay
  repo: { url: https://github.com/acme/rej-cli, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  assembly_lines: { max_lines: 1, default_mode: queue, max_queue_depth: 5 }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: verify, role: verify, harness: ci-shell, retries: 2, command: "`+testutil.CmdTrue()+`" }
  - { id: gate, role: gate, harness: human-gate, needs: [verify] }
  - { id: deploy, role: deploy, harness: ci-shell, needs: [gate], command: "`+testutil.CmdTrue()+`" }
`, nil)

	// Task A pauses at gate; Task B waits in FIFO queue.
	runA, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "rej-cli", InitiatorID: "usr_admin"})
	if err != nil || runA.Status != "awaiting_approval" || runA.ApprovalID == "" {
		t.Fatalf("expected runA awaiting_approval, got %+v (%v)", runA, err)
	}
	runB, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "rej-cli", InitiatorID: "usr_admin"})
	if err != nil || runB.Status != "queued" {
		t.Fatalf("expected runB queued behind runA, got %+v (%v)", runB, err)
	}

	// Reject runA via CLI `faktri reject <approval-id>`.
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	root := reg.Root()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&stdout)
	root.SetArgs([]string{"reject", runA.ApprovalID, "--note", "policy denied"})
	if err := root.Execute(); err != nil {
		t.Fatalf("CLI reject failed: %v (out=%s)", err, stdout.String())
	}

	// Both approval record and run record are rejected (distinct records, never canceled).
	aprA, err := approv.Get(runA.ApprovalID)
	if err != nil || aprA == nil || aprA.Status != "rejected" {
		t.Fatalf("item 1 expected approval record rejected, got %+v (%v)", aprA, err)
	}
	afterA, _ := eng.RunDetail(runA.ID)
	if afterA == nil || afterA.Status != "rejected" || afterA.CancelReason != "approval_rejected" {
		t.Fatalf("item 1 expected runA rejected (approval_rejected), got %+v", afterA)
	}
	// No retry or downstream deploy stage executed on rejected runA.
	verifyAttempts := 0
	for _, st := range afterA.Stages {
		if st.StageID == "verify" {
			verifyAttempts++
		}
		if st.StageID == "deploy" {
			t.Fatalf("item 1 deploy must not execute after gate rejection: %+v", afterA.Stages)
		}
	}
	if verifyAttempts != 1 {
		t.Fatalf("item 1 expected no retry on verify after rejection (got %d attempts)", verifyAttempts)
	}
	// Calling Reject twice must fail (finalized once).
	if err := eng.Reject(runA.ID, "approval_rejected"); err == nil {
		t.Fatal("item 1 second Reject on terminal run must return error")
	}

	// Line was released and runB automatically started!
	afterB, _ := eng.RunDetail(runB.ID)
	if afterB == nil || afterB.Status != "awaiting_approval" {
		t.Fatalf("item 1 expected runB drained and started, got %+v", afterB)
	}
	// Explicit cancel still ends as canceled.
	if err := eng.Cancel(runB.ID, "canceled_by_user"); err != nil {
		t.Fatalf("explicit Cancel failed: %v", err)
	}
	canceledB, _ := eng.RunDetail(runB.ID)
	if canceledB == nil || canceledB.Status != "canceled" || canceledB.CancelReason != "canceled_by_user" {
		t.Fatalf("item 1 expected explicit cancel to remain canceled, got %+v", canceledB)
	}
}

func TestItem3_QueueStatusFIFOAfterReopenAndOver100Waiting(t *testing.T) {
	ctx, home := setupEngineCtx(t, "solo")
	_ = os.WriteFile(filepath.Join(home, "config.toml"), []byte("[security.limits]\nmax_queue_depth_per_bay = 150\n"), 0o600)
	eng, _ := cordis.MustUse[engseam.Scheduler](ctx, engseam.ServiceKey)

	initGitBay(t, ctx, `apiVersion: faktri/v1
bay:
  id: fifo-bay
  name: FIFO Bay
  repo: { url: https://github.com/acme/fifo-bay, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
  assembly_lines: { max_lines: 1, default_mode: queue, max_queue_depth: 150 }
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - { id: verify, role: verify, harness: ci-shell, command: "`+testutil.CmdTrue()+`" }
  - { id: gate, role: gate, harness: human-gate, needs: [verify] }
`, nil)

	// 1. Hold A at gate, submit B then C -> QueueStatus shows [B, C] in FIFO order.
	runA, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "fifo-bay", InitiatorID: "usr_admin", Inputs: map[string]any{"seq": "A"}})
	if err != nil || runA.Status != "awaiting_approval" {
		t.Fatalf("enqueue A: %+v (%v)", runA, err)
	}
	runB, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "fifo-bay", InitiatorID: "usr_admin", Inputs: map[string]any{"seq": "B"}})
	if err != nil || runB.Status != "queued" {
		t.Fatalf("enqueue B: %+v (%v)", runB, err)
	}
	runC, err := eng.Enqueue(engseam.EnqueueRequest{BayID: "fifo-bay", InitiatorID: "usr_admin", Inputs: map[string]any{"seq": "C"}})
	if err != nil || runC.Status != "queued" {
		t.Fatalf("enqueue C: %+v (%v)", runC, err)
	}

	qv, err := eng.QueueStatus("fifo-bay")
	if err != nil {
		t.Fatalf("QueueStatus: %v", err)
	}
	if len(qv.ActiveLines) != 1 || qv.ActiveLines[0].ID != runA.ID {
		t.Fatalf("item 3 expected ActiveLines=[A], got %+v", qv.ActiveLines)
	}
	if len(qv.QueuedRuns) != 2 || qv.QueuedRuns[0].ID != runB.ID || qv.QueuedRuns[1].ID != runC.ID {
		t.Fatalf("item 3 expected FIFO QueuedRuns=[%s,%s], got %+v", runB.ID, runC.ID, qv.QueuedRuns)
	}

	// 2. Reopen context/SQLite DB on the same home -> QueueStatus STILL shows [B, C].
	ctx.Dispose()
	ctx2, err := profiles.NewContext("local-daemon")
	if err != nil {
		t.Fatalf("reopen local-daemon: %v", err)
	}
	t.Cleanup(ctx2.Dispose)
	reg2, _ := cordis.MustUse[cliseam.Registry](ctx2, cliseam.ServiceKey)
	reg2.Flags().Home = home
	eng2, _ := cordis.MustUse[engseam.Scheduler](ctx2, engseam.ServiceKey)
	approv2, _ := cordis.MustUse[appseam.Service](ctx2, appseam.ServiceKey)

	qv2, err := eng2.QueueStatus("fifo-bay")
	if err != nil {
		t.Fatalf("reopened QueueStatus: %v", err)
	}
	if len(qv2.QueuedRuns) != 2 || qv2.QueuedRuns[0].ID != runB.ID || qv2.QueuedRuns[1].ID != runC.ID {
		t.Fatalf("item 3 reopened expected FIFO QueuedRuns=[%s,%s], got %+v", runB.ID, runC.ID, qv2.QueuedRuns)
	}

	// 3. Release A -> B starts first, C stays queued.
	if _, err := approv2.Decide(runA.ApprovalID, runA.BoundDigest, "usr_admin", true, "go"); err != nil {
		t.Fatalf("approve A: %v", err)
	}
	if _, err := eng2.ResumeAfterApproval(runA.ID); err != nil {
		t.Fatalf("resume A: %v", err)
	}
	bAfter, _ := eng2.RunDetail(runB.ID)
	cAfter, _ := eng2.RunDetail(runC.ID)
	if bAfter == nil || bAfter.Status != "awaiting_approval" || cAfter == nil || cAfter.Status != "queued" {
		t.Fatalf("item 3 expected B started and C still queued, got B=%+v C=%+v", bAfter, cAfter)
	}

	// 4. Submit 103 more tasks (total 104 waiting behind B) -> QueueStatus returns ALL 104 in FIFO order without 100-row omission!
	wantOrder := []string{runC.ID}
	for i := 1; i <= 103; i++ {
		r, err := eng2.Enqueue(engseam.EnqueueRequest{
			BayID:       "fifo-bay",
			InitiatorID: "usr_admin",
			Inputs:      map[string]any{"seq": fmt.Sprintf("Q-%03d", i)},
		})
		if err != nil {
			t.Fatalf("enqueue #%d: %v", i, err)
		}
		wantOrder = append(wantOrder, r.ID)
	}
	qvMany, err := eng2.QueueStatus("fifo-bay")
	if err != nil {
		t.Fatalf("QueueStatus >100: %v", err)
	}
	if len(qvMany.QueuedRuns) != len(wantOrder) {
		t.Fatalf("item 3 expected %d queued runs (no 100-row cap), got %d", len(wantOrder), len(qvMany.QueuedRuns))
	}
	for i, id := range wantOrder {
		if qvMany.QueuedRuns[i].ID != id {
			t.Fatalf("item 3 FIFO order mismatch at index %d: got %s, want %s", i, qvMany.QueuedRuns[i].ID, id)
		}
	}
	// ListRuns history MUST stay newest-first (last enqueued first).
	hist, err := eng2.ListRuns("fifo-bay", 5)
	if err != nil || len(hist) != 5 || hist[0].ID != wantOrder[len(wantOrder)-1] {
		t.Fatalf("item 3 ListRuns history must stay newest-first, got %+v (%v)", hist, err)
	}
}
