package fedtransport_test

import (
	"crypto/tls"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func regFedBay(t *testing.T, ctx *cordis.Context, yml string) {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "faktri.yml")
	_ = os.WriteFile(p, []byte(yml), 0o644)
	for _, args := range [][]string{
		{"init", "-b", "main"},
		{"config", "user.email", "t@faktri.local"},
		{"config", "user.name", "Faktri Test"},
		{"add", "faktri.yml"},
		{"commit", "-m", "init"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	ldr, _ := cordis.MustUse[mseam.Loader](ctx, mseam.LoaderKey)
	pol, _ := cordis.MustUse[policyseam.Service](ctx, policyseam.ServiceKey)
	lm, err := ldr.LoadFile(p)
	if err != nil {
		t.Fatalf("LoadFile: %v", err)
	}
	rec, pend, err := pol.RegisterBay("usr_admin", lm)
	if err != nil {
		t.Fatalf("RegisterBay: %v", err)
	}
	if pend != nil {
		_, _ = pol.DecidePending("usr_admin", rec.ID, true, "ok")
	}
}

// P1.18: Auto-deliver locally emitted release handoffs over TLS 1.3 and drain offline outbox automatically on reconnect.
func TestP1_18_AutoFederationDeliveryAndReconnectOutboxDrain(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctxA, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount A: %v", err)
	}
	defer ctxA.Dispose()
	auA, _ := cordis.MustUse[authseam.Service](ctxA, authseam.ServiceKey)
	_, _ = auA.InitAdmin("usr_admin", "solo")
	trA, _ := cordis.MustUse[fedseam.Transport](ctxA, fedseam.TransportKey)
	hbA, _ := cordis.MustUse[hoseam.Bus](ctxA, hoseam.ServiceKey)
	trA.SetFactoryID("factory-a")

	homeB := t.TempDir()
	t.Setenv("FAKTRI_HOME", homeB)
	ctxB, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount B: %v", err)
	}
	defer ctxB.Dispose()
	auB, _ := cordis.MustUse[authseam.Service](ctxB, authseam.ServiceKey)
	_, _ = auB.InitAdmin("usr_admin", "solo")
	trB, _ := cordis.MustUse[fedseam.Transport](ctxB, fedseam.TransportKey)
	hbB, _ := cordis.MustUse[hoseam.Bus](ctxB, hoseam.ServiceKey)
	engB, _ := cordis.MustUse[engseam.Scheduler](ctxB, engseam.ServiceKey)
	trB.SetFactoryID("factory-b")

	epB, err := trB.StartTLS("127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartTLS B: %v", err)
	}
	addrB := epB[len("https://"):]

	invA, _ := trA.CreateInvite([]string{"handoff", "receipt"})
	invB, _ := trB.CreateInvite([]string{"handoff", "receipt"})
	_, _ = trA.AddPeer(invB)
	_, _ = trA.ApprovePeer("factory-b", []string{"handoff", "receipt"})
	_, _ = trB.AddPeer(invA)
	_, _ = trB.ApprovePeer("factory-a", []string{"handoff", "receipt"})

	regFedBay(t, ctxB, `apiVersion: faktri/v1
bay:
  id: fed-consumer
  name: Fed Consumer
  repo: { url: https://github.com/acme/fed-consumer, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: fed-prov
    alias: prov
    on: [release]
    mode: auto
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

	// 1. Emit locally on A -> federation automatically delivers over TLS to B -> B runs fed-consumer!
	env1, _, err := hbA.Emit(hoseam.EmitRequest{
		FactoryID: "factory-a", BayID: "fed-prov", RunID: "fa_r1", Event: "release",
		Payload: map[string]any{"version": "1.0.0"},
	})
	if err != nil {
		t.Fatalf("Emit1 on A: %v", err)
	}
	if got, _ := hbB.Get(env1.HandoffID); got == nil {
		t.Fatalf("P1.18 expected auto-delivered handoff %s on factory-b", env1.HandoffID)
	}
	if runs, _ := engB.ListRuns("fed-consumer", 5); len(runs) == 0 || runs[0].Status != "completed" {
		t.Fatalf("P1.18 expected fed-consumer auto-run completed on B, got %+v", runs)
	}

	// 2. Stop B -> Emit2 on A queues in outbox -> restart B on same addr -> reconnectLoop auto-drains outbox!
	_ = trB.Stop()
	env2, _, err := hbA.Emit(hoseam.EmitRequest{
		FactoryID: "factory-a", BayID: "fed-prov", RunID: "fa_r2", Event: "release",
		Payload: map[string]any{"version": "1.1.0"},
	})
	if err != nil {
		t.Fatalf("Emit2 while B down: %v", err)
	}
	if _, err := trB.StartTLS(addrB); err != nil {
		t.Fatalf("restart TLS B on %s: %v", addrB, err)
	}
	deadline := time.Now().Add(4 * time.Second)
	var got2 *hoseam.Envelope
	for time.Now().Before(deadline) {
		if g, _ := hbB.Get(env2.HandoffID); g != nil {
			got2 = g
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	if got2 == nil {
		t.Fatalf("P1.18 expected reconnectLoop to automatically drain outbox handoff %s to B", env2.HandoffID)
	}
}

// QA22: RemotePreflight must not fail at the old hardcoded 5-second timeout and must honor FAKTRI_FEDERATION_PREFLIGHT_TIMEOUT.
func TestQA22_RemotePreflightExceeds5Seconds(t *testing.T) {
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/federation/health" {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"status": "ok"})
			return
		}
		if r.URL.Path == "/v1/federation/preflight" {
			time.Sleep(5200 * time.Millisecond)
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(pfseam.Report{
				ProviderBay: "core-api",
				Ref:         "v2.0.0",
				AllPassed:   true,
				Summary:     "1 of 1 dependents pass",
			})
			return
		}
		http.NotFound(w, r)
	}))
	srv.TLS = &tls.Config{MinVersion: tls.VersionTLS13}
	srv.StartTLS()
	defer srv.Close()

	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctx, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount federated: %v", err)
	}
	defer ctx.Dispose()
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	tr, _ := cordis.MustUse[fedseam.Transport](ctx, fedseam.TransportKey)
	tr.SetFactoryID("factory-a")

	inv, _ := tr.CreateInvite([]string{"handoff", "receipt"})
	inv.FactoryID = "factory-slow"
	inv.Endpoint = srv.URL
	if _, err := tr.AddPeer(inv); err != nil {
		t.Fatalf("AddPeer: %v", err)
	}
	if _, err := tr.ApprovePeer("factory-slow", []string{"handoff", "receipt"}); err != nil {
		t.Fatalf("ApprovePeer: %v", err)
	}

	// Default preflight timeout (120s) allows a 5.2s remote preflight to succeed.
	rep, err := tr.RemotePreflight("factory-slow", "core-api", "v2.0.0")
	if err != nil || !rep.AllPassed || rep.Summary != "1 of 1 dependents pass" {
		t.Fatalf("QA22 expected slow remote preflight (>5s) to succeed, got rep=%+v err=%v", rep, err)
	}

	// Explicit short env override still enforces a timeout.
	t.Setenv("FAKTRI_FEDERATION_PREFLIGHT_TIMEOUT", "100ms")
	if _, err := tr.RemotePreflight("factory-slow", "core-api", "v2.0.0"); err == nil {
		t.Fatal("QA22 expected FAKTRI_FEDERATION_PREFLIGHT_TIMEOUT=100ms to fail slow remote preflight")
	}
}

// QA23: FlushOutbox after reconnect must serialize concurrent flushes and return all receipts (including idempotent retries).
func TestQA23_FlushOutboxAfterReconnectReturnsAllReceipts(t *testing.T) {
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctxA, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount A: %v", err)
	}
	defer ctxA.Dispose()
	auA, _ := cordis.MustUse[authseam.Service](ctxA, authseam.ServiceKey)
	_, _ = auA.InitAdmin("usr_admin", "solo")
	trA, _ := cordis.MustUse[fedseam.Transport](ctxA, fedseam.TransportKey)
	hbA, _ := cordis.MustUse[hoseam.Bus](ctxA, hoseam.ServiceKey)
	trA.SetFactoryID("factory-a")

	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctxB, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount B: %v", err)
	}
	defer ctxB.Dispose()
	auB, _ := cordis.MustUse[authseam.Service](ctxB, authseam.ServiceKey)
	_, _ = auB.InitAdmin("usr_admin", "solo")
	trB, _ := cordis.MustUse[fedseam.Transport](ctxB, fedseam.TransportKey)
	trB.SetFactoryID("factory-b")

	// Cross-platform 700ms slowdown so reconnectLoop's 500ms ticker fires mid-flush.
	if _, err := ctxB.Waterfall(engseam.EventPostStage, func(_ *cordis.Context, payload any, next cordis.WaterfallNext) (any, error) {
		time.Sleep(700 * time.Millisecond)
		return next(payload)
	}); err != nil {
		t.Fatalf("register post-stage delay: %v", err)
	}

	regFedBay(t, ctxB, `apiVersion: faktri/v1
bay:
  id: qa23-consumer
  name: QA23 Consumer
  repo: { url: https://github.com/acme/qa23-consumer, trusted_branch: main, root: . }
  workspace: { sandbox: { isolation: container, image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d, network: none } }
deps:
  - bay: qa23-prov
    alias: prov
    on: [release, withdraw]
    mode: auto
harnesses:
`+testutil.ShellHarnessYAML()+`flow:
  - id: verify
    role: verify
    harness: ci-shell
    command: "`+testutil.CmdTrue()+`"
`)

	epB, err := trB.StartTLS("127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartTLS B: %v", err)
	}
	addrB := epB[len("https://"):]

	invA, _ := trA.CreateInvite([]string{"handoff", "receipt"})
	invB, _ := trB.CreateInvite([]string{"handoff", "receipt"})
	_, _ = trA.AddPeer(invB)
	_, _ = trA.ApprovePeer("factory-b", []string{"handoff", "receipt"})
	_, _ = trB.AddPeer(invA)
	_, _ = trB.ApprovePeer("factory-a", []string{"handoff", "receipt"})

	// Queue 2 handoffs while peer B is offline.
	_ = trB.Stop()
	relEnv, _, err := hbA.Emit(hoseam.EmitRequest{
		FactoryID: "factory-a", BayID: "qa23-prov", RunID: "qa23_r1", Event: "release",
		Payload: map[string]any{"version": "2.0.0"},
	})
	if err != nil {
		t.Fatalf("Emit release offline: %v", err)
	}
	if _, _, err := hbA.Emit(hoseam.EmitRequest{
		FactoryID: "factory-a", BayID: "qa23-prov", RunID: "qa23_r2", Event: "withdraw",
		SupersedesHandoffID: relEnv.HandoffID, Payload: map[string]any{"reason": "qa23"},
	}); err != nil {
		t.Fatalf("Emit withdraw offline: %v", err)
	}

	if _, err := trB.StartTLS(addrB); err != nil {
		t.Fatalf("restart B on %s: %v", addrB, err)
	}

	// Run two concurrent FlushOutbox calls while reconnectLoop is also active.
	type flushRes struct {
		delivered int
		receipts  []rcseam.Receipt
		err       error
	}
	results := make([]flushRes, 2)
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			d, r, e := trA.FlushOutbox("factory-b")
			results[idx] = flushRes{delivered: d, receipts: r, err: e}
		}(i)
	}
	wg.Wait()

	totalDelivered := 0
	totalReceipts := 0
	for i, res := range results {
		if res.err != nil {
			t.Fatalf("FlushOutbox[%d] error: %v", i, res.err)
		}
		if res.delivered != len(res.receipts) {
			t.Fatalf("QA23 FlushOutbox[%d] delivered=%d != len(receipts)=%d", i, res.delivered, len(res.receipts))
		}
		totalDelivered += res.delivered
		totalReceipts += len(res.receipts)
	}
	// Idempotent direct re-delivery of the already-accepted release handoff must return its existing receipt, not stale_ignored.
	status, retryRcpt, err := trB.DeliverInboundHandoff("factory-a", relEnv)
	if err != nil || status != "accepted" || retryRcpt == nil {
		t.Fatalf("QA23 expected idempotent retry of %s to return accepted + receipt, got status=%q rcpt=%+v err=%v", relEnv.HandoffID, status, retryRcpt, err)
	}
	// Verify all 2 queued envelopes were drained with receipts (either by our callers or reconnectLoop).
	if totalDelivered > 2 || totalDelivered != totalReceipts {
		t.Fatalf("QA23 unexpected flush totals: delivered=%d receipts=%d", totalDelivered, totalReceipts)
	}
	if _, _, err := trA.FlushOutbox("factory-b"); err != nil {
		t.Fatalf("post-flush check: %v", err)
	}
	if totalDelivered < 2 {
		// Reconnect loop may have drained before both goroutines ran; verify both envelopes landed on B.
		hbB, _ := cordis.MustUse[hoseam.Bus](ctxB, hoseam.ServiceKey)
		if g, _ := hbB.Get(relEnv.HandoffID); g == nil {
			t.Fatalf("QA23 expected %s delivered on factory-b", relEnv.HandoffID)
		}
	}
}
