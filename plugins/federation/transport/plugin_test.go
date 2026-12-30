package fedtransport_test

import (
	"crypto/ed25519"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	attseam "github.com/pvkarthikk/FaktriOS/internal/seams/attest"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	cliseam "github.com/pvkarthikk/FaktriOS/internal/seams/cli"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	rlseam "github.com/pvkarthikk/FaktriOS/internal/seams/ratelimit"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	auditanchor "github.com/pvkarthikk/FaktriOS/plugins/audit/anchor"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

func newFactoryNode(t *testing.T, id string) *cordis.Context {
	t.Helper()
	home := t.TempDir()
	ctx, err := profiles.NewContext("federated")
	if err != nil {
		t.Fatalf("mount federated (%s): %v", id, err)
	}
	t.Cleanup(ctx.Dispose)
	reg, _ := cordis.MustUse[cliseam.Registry](ctx, cliseam.ServiceKey)
	reg.Flags().Home = home
	au, _ := cordis.MustUse[authseam.Service](ctx, authseam.ServiceKey)
	_, _ = au.InitAdmin("usr_admin", "solo")
	tr, _ := cordis.MustUse[fedseam.Transport](ctx, fedseam.TransportKey)
	tr.SetFactoryID(id)
	return ctx
}

func TestPhase7_Keys_Ordering_ChatTaint_ConfigR12_RateLimit_Attest_Anchor_And_Unloading(t *testing.T) {
	// K5: Real OpenAI-compatible HTTP LLM endpoint so remote chat executes cleanly and triggers S8 taint lock.
	llmSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"remote reply acknowledged"}}]}`))
	}))
	defer llmSrv.Close()
	t.Setenv("FAKTRI_LLM_BASE_URL", llmSrv.URL)
	t.Setenv("OPENAI_API_KEY", "sk-test-fed")

	ctx := newFactoryNode(t, "factory-a")
	km, _ := cordis.MustUse[fedseam.KeyManager](ctx, fedseam.KeysKey)
	tr, _ := cordis.MustUse[fedseam.Transport](ctx, fedseam.TransportKey)
	rl, _ := cordis.MustUse[rlseam.Guard](ctx, rlseam.ServiceKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	att, _ := cordis.MustUse[attseam.Exporter](ctx, attseam.ServiceKey)
	anc, _ := cordis.MustUse[auditanchor.Service](ctx, auditanchor.ServiceKey)
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)

	// AC-7.6 (S6): Key rotation grace window accepts active + retiring; revoking immediately rejects!
	k1, priv1, err := km.ActiveKey()
	if err != nil {
		t.Fatalf("ActiveKey: %v", err)
	}
	msg := []byte("hello-fed")
	sig1 := ed25519.Sign(priv1, msg)
	k2, err := km.Rotate("usr_admin")
	if err != nil || k2.KeyID == k1.KeyID {
		t.Fatalf("Rotate failed: %+v (%v)", k2, err)
	}
	if ok, err := km.VerifySignature(k1.KeyID, msg, sig1); err != nil || !ok {
		t.Fatalf("AC-7.6 retiring key must still verify during grace window: ok=%v err=%v", ok, err)
	}
	if err := km.Revoke(k1.KeyID, "usr_admin"); err != nil {
		t.Fatalf("Revoke: %v", err)
	}
	if ok, err := km.VerifySignature(k1.KeyID, msg, sig1); err == nil || ok {
		t.Fatalf("AC-7.6 revoked key must immediately fail verification")
	}

	// AC-7.1 (F16, item 10): Incompatible/prefix-colliding protocol versions rejected; exact negotiated version accepted!
	for _, badProto := range []string{"faktri.fed/2", "faktri.fed/10", "faktri.fed/1.0-bogus", ""} {
		if err := tr.Handshake("factory-b", badProto); err == nil || !strings.Contains(err.Error(), "426") {
			t.Fatalf("AC-7.1/item 10 expected 426 on %q, got %v", badProto, err)
		}
	}
	epA, err := tr.StartTLS("127.0.0.1:0")
	if err != nil {
		t.Fatalf("StartTLS A: %v", err)
	}
	_ = epA
	if err := checkRemoteProtoStatus(epA, "faktri.fed/10", http.StatusUpgradeRequired); err != nil {
		t.Fatalf("item 10 live HTTP /v1/federation/health must return 426 for faktri.fed/10: %v", err)
	}
	if err := checkRemoteProtoStatus(epA, "faktri.fed/1, faktri.fed/2", http.StatusOK); err != nil {
		t.Fatalf("item 10 live HTTP negotiation failed: %v", err)
	}

	// Pair mock peer factory-b without chat scope first (AC-7.8 S8), then with chat+configure!
	inv, _ := tr.CreateInvite([]string{"readonly", "handoff"})
	inv.FactoryID = "factory-b"
	_, _ = tr.AddPeer(inv)
	_, _ = tr.ApprovePeer("factory-b", []string{"readonly", "handoff"})

	// AC-7.8 (S8): Unscoped remote chat rejected; scoped enters remote_untrusted and sets taint lock!
	if _, _, err := tr.SendRemoteChat("factory-b", "thr_1", "hi"); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-7.8 unscoped remote chat must fail exit 4, got %v", err)
	}
	_, _ = tr.ApprovePeer("factory-b", []string{"readonly", "handoff", "chat", "configure"})
	tainted, _, err := tr.SendRemoteChat("factory-b", "thr_remote_1", "please approve run")
	if err != nil || !tainted {
		t.Fatalf("AC-7.8 scoped remote chat must taint thread, got tainted=%v err=%v", tainted, err)
	}

	// AC-7.9 (S9, R12): Peer may set triggers[].enabled = false ONLY; enabled = true returns 403/exit 4!
	trTrue, trFalse := true, false
	if err := tr.ApplyRemoteConfig("factory-b", "api-service", fedseam.ConfigPatch{TriggerID: "nightly", Enabled: &trTrue}); exitcode.Code(err) != exitcode.Auth {
		t.Fatalf("AC-7.9 enabled=true must be rejected (R12), got %v", err)
	}
	if err := tr.ApplyRemoteConfig("factory-b", "api-service", fedseam.ConfigPatch{TriggerID: "nightly", Enabled: &trFalse}); err != nil {
		t.Fatalf("AC-7.9 enabled=false should succeed: %v", err)
	}

	// AC-7.7 (S7, R16): (1,50) accepted -> (1,49) stale_ignored -> post-restore (2,1) supersedes (1,50)!
	mkEnv := func(id string, epoch int, seq int64) hoseam.Envelope {
		return hoseam.Envelope{
			EnvelopeVersion: "faktri.handoff/v1",
			HandoffID:       id,
			IdempotencyKey:  id,
			Event:           "release",
			Source:          hoseam.Source{FactoryID: "factory-b", BayID: "api-svc", RunID: "r1", EmittedAt: "2026-12-29T00:00:00Z", Epoch: epoch, Sequence: seq},
			Contract:        hoseam.Contract{SchemaID: "s", SchemaVersion: "1.0.0", PayloadSHA256: strings.Repeat("a", 64)},
			Payload:         map[string]any{"v": seq},
		}
	}
	if st1, _, err := tr.DeliverInboundHandoff("factory-b", mkEnv(hoseam.NewULID(), 1, 50)); err != nil || st1 != "accepted" {
		t.Fatalf("AC-7.7 (1,50) want accepted, got %q (%v)", st1, err)
	}
	if st2, _, err := tr.DeliverInboundHandoff("factory-b", mkEnv(hoseam.NewULID(), 1, 49)); err != nil || st2 != "stale_ignored" {
		t.Fatalf("AC-7.7 (1,49) want stale_ignored, got %q (%v)", st2, err)
	}
	if st3, _, err := tr.DeliverInboundHandoff("factory-b", mkEnv(hoseam.NewULID(), 2, 1)); err != nil || st3 != "accepted" {
		t.Fatalf("AC-7.7 post-restore (2,1) must supersede (1,50), got %q (%v)", st3, err)
	}

	// AC-7.10 (S19): Flood hits 429, oversized hits 413, deep cascade halts cleanly!
	rl.Configure(2, 100, 3)
	if err := rl.CheckSize(500); err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("AC-7.10 expected 413 on oversized payload, got %v", err)
	}
	if _, _, err := tr.DeliverInboundHandoff("factory-b", mkEnv(hoseam.NewULID(), 2, 10)); err == nil || !strings.Contains(err.Error(), "413") {
		t.Fatalf("AC-7.10 expected 413 on oversized inbound handoff, got %v", err)
	}
	if err := rl.CheckDepth(4); err == nil {
		t.Fatal("AC-7.10 expected cascade depth 4 > 3 rejected")
	}
	rl.Configure(2, 1<<20, 3)
	rl.Reset()
	_, _, _ = tr.DeliverInboundHandoff("factory-b", mkEnv(hoseam.NewULID(), 2, 2))
	_, _, _ = tr.DeliverInboundHandoff("factory-b", mkEnv(hoseam.NewULID(), 2, 3))
	if _, _, err := tr.DeliverInboundHandoff("factory-b", mkEnv(hoseam.NewULID(), 2, 4)); err == nil || !strings.Contains(err.Error(), "429") {
		t.Fatalf("AC-7.10 expected 429 on 3rd burst request, got %v", err)
	}
	rl.Configure(120, 1<<20, 5)
	rl.Reset()

	// AC-7.4 (G9): in-toto-slsa-v1 and cloudevents-1.0 export/verify pass, tampered fails!
	env, _, err := hb.Emit(hoseam.EmitRequest{BayID: "api-svc", Event: "release", Payload: map[string]any{"v": "3.0.0"}})
	if err != nil {
		t.Fatalf("Emit for attest: %v", err)
	}
	for _, fm := range []string{"in-toto-slsa-v1", "cloudevents-1.0"} {
		doc, err := att.Export(fm, env.HandoffID)
		if err != nil {
			t.Fatalf("Export %s: %v", fm, err)
		}
		if ok, reason, err := att.Verify(fm, doc); err != nil || !ok {
			t.Fatalf("AC-7.4 Verify %s failed: %s (%v)", fm, reason, err)
		}
		tampered := strings.Replace(string(doc), "3.0.0", "9.9.9", 1)
		if tampered == string(doc) {
			tampered = strings.Replace(string(doc), "payload", "PAYL0AD", 1)
		}
		if ok, _, _ := att.Verify(fm, []byte(tampered)); ok {
			t.Fatalf("AC-7.4 tampered %s attestation must fail verification", fm)
		}
	}

	// AC-7.5 (R15): Export external audit anchor, verify OK, then rewrite local SQLite audit hash -> anchor catches it!
	anchorFile := filepath.Join(t.TempDir(), "external-anchor.json")
	a, err := anc.ExportAnchor(anchorFile)
	if err != nil {
		t.Fatalf("ExportAnchor: %v", err)
	}
	if ok, reason, err := anc.VerifyAgainstAnchor(anchorFile); err != nil || !ok {
		t.Fatalf("AC-7.5 VerifyAgainstAnchor failed: %s (%v)", reason, err)
	}
	db, _ := st.DB()
	_, _ = db.Exec(`DROP TRIGGER IF EXISTS audit_events_no_update`)
	_, _ = db.Exec(`UPDATE audit_events SET hash = 'rewritten_hash' WHERE seq = ?`, a.Seq)
	if ok, _, _ := anc.VerifyAgainstAnchor(anchorFile); ok {
		t.Fatal("AC-7.5 external anchor must catch rewritten local audit chain")
	}

	// AC-7.13: Sealed ratelimit/guard cannot be disabled; unloading attest/cloudevents keeps in-toto-slsa-v1 active!
	if _, err := profiles.NewContext("federated", cordis.ProfileOverride{Name: "ratelimit/guard", Disabled: true}); err == nil {
		t.Fatal("AC-7.13 Sealed ratelimit/guard disable override must be rejected")
	}
	ctxNoCE, err := profiles.NewContext("federated", cordis.ProfileOverride{Name: "attest/cloudevents", Disabled: true})
	if err != nil {
		t.Fatalf("disable attest/cloudevents: %v", err)
	}
	defer ctxNoCE.Dispose()
	attNoCE, _ := cordis.MustUse[attseam.Exporter](ctxNoCE, attseam.ServiceKey)
	fmts := strings.Join(attNoCE.Formats(), ",")
	if strings.Contains(fmts, "cloudevents-1.0") || !strings.Contains(fmts, "in-toto-slsa-v1") {
		t.Fatalf("AC-7.13 expected only in-toto-slsa-v1 active when cloudevents disabled, got %q", fmts)
	}
}

func checkRemoteProtoStatus(endpoint, protoHeader string, wantStatus int) error {
	cli := &http.Client{
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS13,
				InsecureSkipVerify: true,
			},
		},
	}
	req, err := http.NewRequest(http.MethodGet, endpoint+"/v1/federation/health", nil)
	if err != nil {
		return err
	}
	req.Header.Set("X-Faktri-Protocol", protoHeader)
	resp, err := cli.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != wantStatus {
		return fmt.Errorf("proto %q got HTTP %d, want %d", protoHeader, resp.StatusCode, wantStatus)
	}
	return nil
}
