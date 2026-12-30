package fedtransport_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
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
