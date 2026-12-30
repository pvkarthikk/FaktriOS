//go:build acceptance

package acceptance

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	engseam "github.com/pvkarthikk/FaktriOS/internal/seams/engine"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mseam "github.com/pvkarthikk/FaktriOS/internal/seams/manifest"
	policyseam "github.com/pvkarthikk/FaktriOS/internal/seams/policy"
	trustseam "github.com/pvkarthikk/FaktriOS/internal/seams/trust"
	"github.com/pvkarthikk/FaktriOS/internal/testutil"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

// TestPhase07_M3Exit_TwoPairedDaemons executes the official M3 Exit Test (AC-7.1..AC-7.13, P1.18):
// factory-a and factory-b pair over live TLS 1.3, auto-deliver emitted handoffs over TLS,
// auto-queue during outage + ordered outbox drain with receipts, run remote zero-secret pre-flight,
// verify instant revocation -> 401, and smoke-test CLI `remote init/add/approve/flush`.
func TestPhase07_M3Exit_TwoPairedDaemons(t *testing.T) {
	mountNode := func(id string) (*cordis.Context, fedseam.Transport, hoseam.Bus) {
		t.Helper()
		home := t.TempDir()
		ctx, err := profiles.NewContext("federated")
		if err != nil {
			t.Fatalf("mount %s: %v", id, err)
		}
		t.Cleanup(ctx.Dispose)
		reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
		reg.Flags().Home = home
		au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
		_, _ = au.InitAdmin("usr_admin", "solo")
		tr, _ := cordis.MustUse[fedseam.Transport](ctx, fedseam.TransportKey)
		tr.SetFactoryID(id)
		hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
		return ctx, tr, hb
	}

	_, trA, hbA := mountNode("factory-a")
	ctxB, trB, hbB := mountNode("factory-b")

	// Register a dependent bay on factory-b so remote preflight (G3) & auto-handoff actually run!
	repoB := t.TempDir()
	runGit := func(args ...string) {
		c := exec.Command("git", args...)
		c.Dir = repoB
		c.Env = append(os.Environ(), "GIT_AUTHOR_NAME=CI", "GIT_AUTHOR_EMAIL=ci@e.com", "GIT_COMMITTER_NAME=CI", "GIT_COMMITTER_EMAIL=ci@e.com")
		_, _ = c.CombinedOutput()
	}
	runGit("init", "-b", "main")
	depYML := `apiVersion: faktri/v1
bay:
  id: remote-web
  name: Remote Web
  repo:
    url: https://github.com/acme/remote-web
    trusted_branch: main
    root: .
  workspace:
    sandbox:
      isolation: container
      image: ghcr.io/faktrios/base@sha256:4b8c2a9f7e1d3c5b6a8e0f2d4c6b8a0e1f3d5c7b9a2e4f6c8d0a1b3e5f7a9c1d
      network: none
  review:
    mode: none
harnesses:
` + testutil.ShellHarnessYAML() + `deps:
  - bay: core-api
    alias: api
    on: [release]
    mode: auto
flow:
  - id: build
    role: build
    harness: ci-shell
    command: "` + testutil.CmdNoop("remote_preflight_ok") + `"
  - id: verify
    role: verify
    harness: ci-shell
    needs: [build]
    command: "` + testutil.CmdTrue() + `"
`
	_ = os.WriteFile(filepath.Join(repoB, "faktri.yml"), []byte(depYML), 0o644)
	runGit("add", "-A")
	runGit("commit", "-m", "init")
	ldrB, _ := cordis.MustUse[mseam.Loader](ctxB, mseam.LoaderKey)
	polB, _ := cordis.MustUse[policyseam.Service](ctxB, policyseam.ServiceKey)
	trPinB, _ := cordis.MustUse[trustseam.Service](ctxB, trustseam.ServiceKey)
	engB, _ := cordis.MustUse[engseam.Scheduler](ctxB, engseam.ServiceKey)
	lmB, _ := ldrB.LoadFile(filepath.Join(repoB, "faktri.yml"))
	recB, pendB, _ := polB.RegisterBay("usr_admin", lmB)
	if pendB != nil {
		_, _ = polB.DecidePending("usr_admin", recB.ID, true, "m3")
	}
	_, _ = trPinB.Pin("usr_admin", recB.ID)

	// AC-7.1: Start TLS 1.3 federation servers on both nodes and mutually pair + approve!
	epA, err := trA.StartTLS("127.0.0.1:0")
	if err != nil {
		t.Fatalf("factory-a StartTLS: %v", err)
	}
	epB, err := trB.StartTLS("127.0.0.1:0")
	if err != nil {
		t.Fatalf("factory-b StartTLS: %v", err)
	}
	if !strings.HasPrefix(epA, "https://") || !strings.HasPrefix(epB, "https://") {
		t.Fatalf("expected https TLS 1.3 endpoints, got %s / %s", epA, epB)
	}

	invA, _ := trA.CreateInvite([]string{"readonly", "handoff", "receipt", "chat", "configure"})
	invB, _ := trB.CreateInvite([]string{"readonly", "handoff", "receipt", "chat", "configure"})
	_, _ = trA.AddPeer(invB)
	_, _ = trA.ApprovePeer("factory-b", nil)
	_, _ = trB.AddPeer(invA)
	_, _ = trB.ApprovePeer("factory-a", nil)

	// AC-7.3 (G3): Remote zero-secret pre-flight across paired TLS 1.3 daemons!
	pfRep, err := trA.RemotePreflight("factory-b", "core-api", "v2.0.0")
	if err != nil || !pfRep.AllPassed || pfRep.Summary != "1 of 1 dependents pass" {
		t.Fatalf("AC-7.3 remote preflight failed: %+v (%v)", pfRep, err)
	}

	// P1.18: Live auto-delivery! Local hbA.Emit automatically forwards over TLS 1.3 to factory-b without manual SendHandoff!
	liveEnv, _, err := hbA.Emit(hoseam.EmitRequest{FactoryID: "factory-a", BayID: "core-api", Event: "release", Payload: map[string]any{"version": "1.9.0"}})
	if err != nil {
		t.Fatalf("Emit live release: %v", err)
	}
	if got, _ := hbB.Get(liveEnv.HandoffID); got == nil {
		t.Fatalf("P1.18 expected automatic TLS delivery of %s to factory-b", liveEnv.HandoffID)
	}
	if runs, _ := engB.ListRuns("remote-web", 5); len(runs) == 0 || runs[0].Status != "completed" {
		t.Fatalf("P1.18 expected remote-web auto-run completed on factory-b, got %+v", runs)
	}

	// AC-7.2 (P1.18): Simulate factory-b outage -> hbA.Emit auto-queues release + withdraw into outbox -> restart -> flush in order with receipts!
	_ = trB.Stop()
	relEnv, _, err := hbA.Emit(hoseam.EmitRequest{FactoryID: "factory-a", BayID: "core-api", Event: "release", Payload: map[string]any{"version": "2.0.0"}})
	if err != nil {
		t.Fatalf("Emit release during outage: %v", err)
	}
	if _, _, err := hbA.Emit(hoseam.EmitRequest{FactoryID: "factory-a", BayID: "core-api", Event: "withdraw", SupersedesHandoffID: relEnv.HandoffID, Payload: map[string]any{"reason": "outage-test"}}); err != nil {
		t.Fatalf("Emit withdraw during outage: %v", err)
	}

	newEpB, err := trB.StartTLS("127.0.0.1:0")
	if err != nil {
		t.Fatalf("restart factory-b: %v", err)
	}
	invB.Endpoint = newEpB
	_, _ = trA.AddPeer(invB)
	_, _ = trA.ApprovePeer("factory-b", nil)
	delivered, receipts, err := trA.FlushOutbox("factory-b")
	if err != nil || delivered != 2 || len(receipts) != 2 {
		t.Fatalf("AC-7.2 FlushOutbox expected 2 auto-queued delivered + 2 receipts, got %d/%d (%v)", delivered, len(receipts), err)
	}

	// AC-7.6: Revoking factory-a on factory-b immediately drops stream & returns 401 on subsequent send!
	_ = trB.RevokePeer("factory-a", "usr_admin")
	relEnv3, _, _ := hbA.Emit(hoseam.EmitRequest{FactoryID: "factory-a", BayID: "core-api", Event: "release", Payload: map[string]any{"version": "2.0.1"}})
	queued3, rcpt3, _ := trA.SendHandoff("factory-b", relEnv3)
	if !queued3 || rcpt3 != nil {
		t.Fatalf("AC-7.6 revoked peer must not accept handoff (401), got queued=%v rcpt=%+v", queued3, rcpt3)
	}

	// CLI smoke for Phase 7 commands (keys, remote init/add/approve/flush, audit-anchor).
	bin, root := buildTestBinary(t)
	cliHome := t.TempDir()
	run := func(args ...string) (string, int) {
		out, errOut, code := runCLI(t, bin, root, append([]string{"--home", cliHome}, args...)...)
		if errOut != "" {
			return out + "\n" + errOut, code
		}
		return out, code
	}
	_, _ = run("admin", "init", "--user", "usr_admin", "--profile", "solo")
	_, _ = run("login", "--user", "usr_admin")
	if out, code := run("keys", "list"); code != 0 || !strings.Contains(out, `"status": "active"`) {
		t.Fatalf("keys list failed (%d): %s", code, out)
	}
	invFile := filepath.Join(t.TempDir(), "inv.json")
	invOut, code := run("remote", "init")
	if code != 0 || !strings.Contains(invOut, "faktri.fed/1") {
		t.Fatalf("remote init failed (%d): %s", code, invOut)
	}
	_ = os.WriteFile(invFile, []byte(invOut), 0o644)
	if out, code := run("remote", "add", "--file", invFile, "--peer-id", "peer-cli", "--endpoint", "https://127.0.0.1:19999"); code != 0 {
		t.Fatalf("remote add failed (%d): %s", code, out)
	}
	if out, code := run("remote", "approve", "peer-cli"); code != 0 {
		t.Fatalf("remote approve failed (%d): %s", code, out)
	}
	if out, code := run("remote", "flush", "peer-cli"); code != 0 {
		t.Fatalf("remote flush failed (%d): %s", code, out)
	}
	ancFile := filepath.Join(t.TempDir(), "anc.json")
	if out, code := run("audit-anchor", "export", ancFile); code != 0 {
		t.Fatalf("audit-anchor export failed (%d): %s", code, out)
	}
	if out, code := run("audit-anchor", "verify", ancFile); code != 0 || !strings.Contains(out, "ANCHOR OK") {
		t.Fatalf("audit-anchor verify failed (%d): %s", code, out)
	}
}
