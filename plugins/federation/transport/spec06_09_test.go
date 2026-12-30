package fedtransport_test

import (
	"bytes"
	"crypto/tls"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	authseam "github.com/pvkarthikk/FaktriOS/internal/seams/auth"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
	"github.com/pvkarthikk/FaktriOS/profiles"
)

type negotiator interface {
	SetSupportedProtocols(protos []string)
	NegotiatePeer(peerID string) (fedseam.HelloAck, error)
	NegotiateStreamWS(endpoint string) (fedseam.HelloAck, int, error)
}

func setupFedPair(t *testing.T) (ctxA, ctxB *cordis.Context, trA, trB fedseam.Transport, epB string) {
	t.Helper()
	t.Setenv("FAKTRI_HOME", t.TempDir())
	var err error
	ctxA, err = profiles.NewContext("federated")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctxA.Dispose)
	t.Setenv("FAKTRI_HOME", t.TempDir())
	ctxB, err = profiles.NewContext("federated")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(ctxB.Dispose)

	trA, _ = cordis.MustUse[fedseam.Transport](ctxA, fedseam.TransportKey)
	trB, _ = cordis.MustUse[fedseam.Transport](ctxB, fedseam.TransportKey)
	trA.SetFactoryID("factory-a")
	trB.SetFactoryID("factory-b")
	epB, err = trB.StartTLS("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	inv, err := trB.CreateInvite([]string{"handoff", "chat", "pause"})
	if err != nil {
		t.Fatal(err)
	}
	inv.Endpoint = epB
	inv.FactoryID = "factory-b"
	if _, err := trA.AddPeer(inv); err != nil {
		t.Fatal(err)
	}
	if _, err := trA.ApprovePeer("factory-b", []string{"handoff", "chat", "pause"}); err != nil {
		t.Fatal(err)
	}
	invA, _ := trA.CreateInvite([]string{"handoff", "chat", "pause"})
	invA.FactoryID = "factory-a"
	invA.Endpoint = "https://127.0.0.1:1"
	_, _ = trB.AddPeer(invA)
	_, _ = trB.ApprovePeer("factory-a", []string{"handoff", "chat", "pause"})
	return ctxA, ctxB, trA, trB, epB
}

func tlsHTTPClient() *http.Client {
	return &http.Client{
		Timeout: 5 * time.Second,
		Transport: &http.Transport{
			TLSClientConfig: &tls.Config{MinVersion: tls.VersionTLS13, InsecureSkipVerify: true},
		},
	}
}

func TestSPEC06_ListPeersHealthBoundaries(t *testing.T) {
	ctxA, _, trA, _, _ := setupFedPair(t)
	st, _ := cordis.MustUse[storeseam.Store](ctxA, storeseam.ServiceKey)
	db, _ := st.DB()
	// Revoke/re-enable isn't needed; wait 10ms after setting old timestamps and verify via ClassifyHealth + ListPeers.
	// Use a dedicated pending->online DB row without background probe loop so timestamps are deterministic.
	now := time.Now().UTC()
	_, _ = db.Exec(`INSERT INTO remote_peers (peer_id, endpoint, pubkey_hex, key_id, scopes_json, status, protocol, created_at, last_seen_at)
		VALUES ('peer-health', '', 'aa', 'k1', '["handoff"]', 'online', 'faktri.fed/1', ?, ?)`, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	cases := []struct {
		name string
		age  time.Duration
		dlq  int
		want string
	}{
		{"44s online", 44 * time.Second, 0, "online"},
		{"45s degraded", 45 * time.Second, 0, "degraded"},
		{"120s degraded", 119 * time.Second, 0, "degraded"},
		{"121s offline", 121 * time.Second, 0, "offline"},
		{"fresh with dead_letter degraded", 10 * time.Second, 1, "degraded"},
	}
	for _, c := range cases {
		_, _ = db.Exec(`DELETE FROM federation_outbox WHERE peer_id = 'peer-health'`)
		_, _ = db.Exec(`UPDATE remote_peers SET last_seen_at = ? WHERE peer_id = 'peer-health'`, now.Add(-c.age).Format(time.RFC3339Nano))
		for i := 0; i < c.dlq; i++ {
			_, _ = db.Exec(`INSERT INTO federation_outbox (peer_id, handoff_id, envelope_json, status, created_at) VALUES ('peer-health', ?, '{}', 'dead_letter', ?)`, hoseam.NewULID(), now.Format(time.RFC3339))
		}
		peers, err := trA.ListPeers()
		if err != nil {
			t.Fatalf("%s: ListPeers err=%v", c.name, err)
		}
		var found *fedseam.Peer
		for i := range peers {
			if peers[i].PeerID == "peer-health" {
				found = &peers[i]
				break
			}
		}
		if found == nil || found.Health != c.want {
			t.Errorf("%s: got %+v want health=%q", c.name, found, c.want)
		}
	}
}

func TestSPEC07_TargetedWithdrawAfterNewerReleaseNotRejectedAsStale(t *testing.T) {
	_, ctxB, _, trB, _ := setupFedPair(t)
	hb, _ := cordis.MustUse[hoseam.Bus](ctxB, hoseam.ServiceKey)
	idA := hoseam.NewULID()
	idB := hoseam.NewULID()

	mk := func(id, event, supers, bay string, seq int64) hoseam.Envelope {
		return hoseam.Envelope{
			EnvelopeVersion:     "faktri.handoff/v1",
			HandoffID:           id,
			IdempotencyKey:      id,
			Event:               event,
			SupersedesHandoffID: supers,
			Source:              hoseam.Source{FactoryID: "factory-a", BayID: bay, RunID: "r1", EmittedAt: time.Now().UTC().Format(time.RFC3339), Epoch: 1, Sequence: seq},
			Contract:            hoseam.Contract{SchemaID: "s", SchemaVersion: "1.0.0", PayloadSHA256: strings.Repeat("a", 64)},
			Payload:             map[string]any{"v": seq},
		}
	}
	if st, _, err := trB.DeliverInboundHandoff("factory-a", mk(idA, "release", "", "prov", 1)); err != nil || st != "accepted" {
		t.Fatalf("release A failed: %s %v", st, err)
	}
	if st, _, err := trB.DeliverInboundHandoff("factory-a", mk(idB, "release", "", "prov", 2)); err != nil || st != "accepted" {
		t.Fatalf("release B failed: %s %v", st, err)
	}
	if st, _, err := trB.DeliverInboundHandoff("factory-a", mk(hoseam.NewULID(), "withdraw", idA, "other-bay", 1)); err == nil || st != "forbidden" || !strings.Contains(err.Error(), "withdraw_origin_mismatch") {
		t.Fatalf("expected withdraw_origin_mismatch, got status=%q err=%v", st, err)
	}
	if st, _, err := trB.DeliverInboundHandoff("factory-a", mk(hoseam.NewULID(), "withdraw", idA, "prov", 1)); err != nil || st != "accepted" {
		t.Fatalf("targeted withdraw A failed: status=%q err=%v", st, err)
	}
	if !hb.IsWithdrawn(idA) {
		t.Fatal("expected A to be withdrawn")
	}
	if hb.IsWithdrawn(idB) {
		t.Fatal("expected B NOT to be withdrawn")
	}
}

func TestSPEC08_RemoteScopedPauseAndAdminPauseLock(t *testing.T) {
	_, ctxB, _, _, epB := setupFedPair(t)
	auB, _ := cordis.MustUse[authseam.Service](ctxB, authseam.ServiceKey)
	_, _ = auB.InitAdmin("usr_admin", "team")
	_ = auB.AddUser("usr_admin", "usr_op", "Op", authseam.RoleOperator)
	pcB, _ := cordis.MustUse[pauseseam.Controller](ctxB, pauseseam.ServiceKey)

	if _, err := pcB.Pause("bay:api", "usr_admin", "maintenance"); err != nil {
		t.Fatal(err)
	}
	cli := tlsHTTPClient()
	body, _ := json.Marshal(map[string]string{"scope_key": "bay:api", "actor_id": "usr_op"})
	req, _ := http.NewRequest(http.MethodPost, epB+"/v1/federation/resume", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Faktri-Protocol", fedseam.BootstrapProtocol)
	resp, err := cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	buf := new(bytes.Buffer)
	_, _ = buf.ReadFrom(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden || !strings.Contains(buf.String(), "admin_pause_locked") {
		t.Fatalf("expected 403 admin_pause_locked, got %d %s", resp.StatusCode, buf.String())
	}
	body, _ = json.Marshal(map[string]string{"scope_key": "bay:api", "actor_id": "usr_admin"})
	req, _ = http.NewRequest(http.MethodPost, epB+"/v1/federation/resume", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Faktri-Protocol", fedseam.BootstrapProtocol)
	resp, err = cli.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on admin resume, got %d", resp.StatusCode)
	}
}

func TestSPEC09_BootstrapNegotiationRESTAndWebSocket(t *testing.T) {
	_, _, trA, trB, epB := setupFedPair(t)
	negA := trA.(negotiator)
	negB := trB.(negotiator)
	negA.SetSupportedProtocols([]string{"faktri.fed/1", "faktri.fed/2"})
	negB.SetSupportedProtocols([]string{"faktri.fed/1", "faktri.fed/2", "faktri.fed/3"})

	ack, err := negA.NegotiatePeer("factory-b")
	if err != nil {
		t.Fatalf("NegotiatePeer: %v", err)
	}
	if ack.ProtocolVersion != "faktri.fed/2" {
		t.Fatalf("expected faktri.fed/2, got %q", ack.ProtocolVersion)
	}
	peers, _ := trA.ListPeers()
	if len(peers) == 0 || peers[0].Protocol != "faktri.fed/2" {
		t.Fatalf("expected persisted peer protocol faktri.fed/2, got %+v", peers)
	}

	wsAck, code, err := negA.NegotiateStreamWS(epB)
	if err != nil || wsAck.ProtocolVersion != "faktri.fed/2" || code != 1000 {
		t.Fatalf("WS negotiate: ack=%+v code=%d err=%v", wsAck, code, err)
	}

	negA.SetSupportedProtocols([]string{"faktri.fed/9"})
	negB.SetSupportedProtocols([]string{"faktri.fed/1"})
	if _, err := negA.NegotiatePeer("factory-b"); err == nil || !strings.Contains(err.Error(), "426") {
		t.Fatalf("expected HTTP 426 on REST mismatch, got %v", err)
	}
	_, wsCode, wsErr := negA.NegotiateStreamWS(epB)
	if wsErr == nil || wsCode != fedseam.WSCloseIncompatibleProtocol {
		t.Fatalf("expected WS close code 4002 on mismatch, got code=%d err=%v", wsCode, wsErr)
	}
}
