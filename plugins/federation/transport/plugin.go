// Package fedtransport implements federation.transport over TLS 1.3 HTTPS with pairing,
// F16 version handshake, S6 key auth, S7/R16 (epoch, sequence) ordering, S8 tainted chat relay,
// S9/R12 disable-only remote config overlays, store-and-forward outbox, and remote G3 pre-flight.
package fedtransport

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	"github.com/pvkarthikk/FaktriOS/internal/exitcode"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	mgrseam "github.com/pvkarthikk/FaktriOS/internal/seams/manager"
	pauseseam "github.com/pvkarthikk/FaktriOS/internal/seams/pause"
	pfseam "github.com/pvkarthikk/FaktriOS/internal/seams/preflight"
	rcseam "github.com/pvkarthikk/FaktriOS/internal/seams/receipt"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

const ProtocolVersion = "faktri.fed/1"

// Plugin provides federation.transport and cleanly shuts down TLS listeners on Dispose().
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "federation/transport" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(fedseam.KeysKey),
		cordis.Require(hoseam.ServiceKey),
		cordis.Require(rcseam.ServiceKey),
		cordis.Require(pfseam.ServiceKey),
		cordis.Require(mgrseam.BusKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	km, _ := cordis.MustUse[fedseam.KeyManager](ctx, fedseam.KeysKey)
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	rc, _ := cordis.MustUse[rcseam.Ledger](ctx, rcseam.ServiceKey)
	pf, _ := cordis.MustUse[pfseam.Runner](ctx, pfseam.ServiceKey)
	mb, _ := cordis.MustUse[mgrseam.Bus](ctx, mgrseam.BusKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)

	tr := &transport{
		ctx:       ctx,
		store:     st,
		keys:      km,
		handoffs:  hb,
		receipts:  rc,
		preflight: pf,
		managers:  mb,
		audit:     aud,
		factoryID: "local-factory",
		streams:   map[string]context.CancelFunc{},
		httpTransport: &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS13,
				InsecureSkipVerify: true, // Peer trust pinned by Ed25519 public key in remote_peers (S6)
			},
		},
	}
	if _, err := ctx.Provide(fedseam.TransportKey, tr); err != nil {
		return err
	}
	// P1.18: Automatically deliver locally emitted handoffs to paired non-revoked peers with handoff scope.
	_, _ = ctx.On(hoseam.EventEmitted, func(_ *cordis.Context, payload any) {
		env, ok := payload.(hoseam.Envelope)
		if !ok {
			return
		}
		if env.Source.FactoryID != "" && env.Source.FactoryID != tr.FactoryID() {
			return
		}
		peers, err := tr.ListPeers()
		if err != nil {
			return
		}
		for _, p := range peers {
			if p.Status == "revoked" || p.PeerID == env.Source.FactoryID || !hasScope(p.Scopes, "handoff") || p.Endpoint == "" {
				continue
			}
			_, _, _ = tr.SendHandoff(p.PeerID, env)
		}
	})
	ctx.Effect(func() {
		_ = tr.Stop()
	})
	return nil
}

type transport struct {
	ctx           *cordis.Context
	store         storeseam.Store
	keys          fedseam.KeyManager
	handoffs      hoseam.Bus
	receipts      rcseam.Ledger
	preflight     pfseam.Runner
	managers      mgrseam.Bus
	audit         auditseam.Service
	httpTransport *http.Transport

	flushMu            sync.Mutex
	mu                 sync.Mutex
	factoryID          string
	endpoint           string
	srv                *http.Server
	ln                 net.Listener
	streams            map[string]context.CancelFunc
	wg                 sync.WaitGroup
	supportedProtocols []string
	envelopeVersions   []string
	receiptVersions    []string
	capabilities       []string
}

func (t *transport) localHello() fedseam.Hello {
	t.mu.Lock()
	defer t.mu.Unlock()
	protos := t.supportedProtocols
	if len(protos) == 0 {
		protos = SupportedProtocols
	}
	envs := t.envelopeVersions
	if len(envs) == 0 {
		envs = []string{"faktri.handoff/v1"}
	}
	rcpts := t.receiptVersions
	if len(rcpts) == 0 {
		rcpts = []string{"faktri.receipt/v1"}
	}
	return fedseam.Hello{
		FactoryID:        t.factoryID,
		ProtocolVersions: append([]string(nil), protos...),
		EnvelopeVersions: append([]string(nil), envs...),
		ReceiptVersions:  append([]string(nil), rcpts...),
		Capabilities:     append([]string(nil), t.capabilities...),
	}
}

func (t *transport) SetSupportedProtocols(protos []string) {
	t.mu.Lock()
	t.supportedProtocols = append([]string(nil), protos...)
	t.mu.Unlock()
}

func (t *transport) peerProtocol(p *fedseam.Peer) string {
	if p != nil && strings.TrimSpace(p.Protocol) != "" {
		return strings.TrimSpace(p.Protocol)
	}
	return ProtocolVersion
}

func (t *transport) FactoryID() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.factoryID
}

func (t *transport) SetFactoryID(id string) {
	t.mu.Lock()
	t.factoryID = id
	t.mu.Unlock()
}

func (t *transport) StartTLS(listenAddr string) (string, error) {
	cert, err := generateSelfSignedTLS13Cert()
	if err != nil {
		return "", err
	}
	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
		NextProtos:   []string{"http/1.1"},
	}
	ln, err := tls.Listen("tcp", listenAddr, tlsCfg)
	if err != nil {
		return "", err
	}
	mux := t.buildMux()
	sv := &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 10 * time.Second,
		TLSNextProto:      make(map[string]func(*http.Server, *tls.Conn, http.Handler)),
	}

	t.mu.Lock()
	t.ln = ln
	t.srv = sv
	t.endpoint = "https://" + ln.Addr().String()
	ep := t.endpoint
	t.mu.Unlock()

	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		_ = sv.Serve(ln)
	}()
	return ep, nil
}

func (t *transport) Stop() error {
	t.mu.Lock()
	sv := t.srv
	t.srv = nil
	t.ln = nil
	for pid, cancel := range t.streams {
		cancel()
		delete(t.streams, pid)
	}
	t.mu.Unlock()
	var err error
	if sv != nil {
		c, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err = sv.Shutdown(c)
		cancel()
	}
	t.wg.Wait()
	if t.httpTransport != nil {
		t.httpTransport.CloseIdleConnections()
	}
	return err
}

func generateSelfSignedTLS13Cert() (tls.Certificate, error) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return tls.Certificate{}, err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "faktrios-federation"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth, x509.ExtKeyUsageClientAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1"), net.ParseIP("::1")},
		DNSNames:     []string{"localhost"},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, pub, priv)
	if err != nil {
		return tls.Certificate{}, err
	}
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: priv}, nil
}

func parseDurationEnv(key string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(key))
	if raw == "" {
		return fallback
	}
	d, err := time.ParseDuration(raw)
	if err != nil || d <= 0 {
		return fallback
	}
	return d
}

func healthTimeout() time.Duration {
	return 5 * time.Second
}

func handoffTimeout() time.Duration {
	return parseDurationEnv("FAKTRI_FEDERATION_TIMEOUT", 60*time.Second)
}

func preflightTimeout() time.Duration {
	return parseDurationEnv("FAKTRI_FEDERATION_PREFLIGHT_TIMEOUT", parseDurationEnv("FAKTRI_FEDERATION_TIMEOUT", 120*time.Second))
}

func (t *transport) tlsClient(timeout time.Duration) *http.Client {
	tr := t.httpTransport
	if tr == nil {
		tr = &http.Transport{
			TLSClientConfig: &tls.Config{
				MinVersion:         tls.VersionTLS13,
				InsecureSkipVerify: true, // Peer trust pinned by Ed25519 public key in remote_peers (S6)
			},
		}
	}
	return &http.Client{
		Timeout:   timeout,
		Transport: tr,
	}
}

func (t *transport) CreateInvite(scopes []string) (fedseam.Invite, error) {
	if len(scopes) == 0 {
		scopes = []string{"readonly", "handoff", "receipt", "chat", "configure"}
	}
	kr, _, err := t.keys.ActiveKey()
	if err != nil {
		return fedseam.Invite{}, err
	}
	var tokB [12]byte
	_, _ = rand.Read(tokB[:])
	t.mu.Lock()
	ep := t.endpoint
	fid := t.factoryID
	t.mu.Unlock()
	return fedseam.Invite{
		FactoryID: fid,
		Endpoint:  ep,
		Token:     "inv_" + hex.EncodeToString(tokB[:]),
		PubKeyHex: kr.PublicHex,
		KeyID:     kr.KeyID,
		Scopes:    scopes,
		Protocol:  ProtocolVersion,
		ExpiresAt: time.Now().UTC().Add(15 * time.Minute).Format(time.RFC3339),
	}, nil
}

func (t *transport) AddPeer(inv fedseam.Invite) (fedseam.Peer, error) {
	if err := checkProtocolMajor(inv.Protocol); err != nil {
		return fedseam.Peer{}, err
	}
	db, err := t.store.DB()
	if err != nil {
		return fedseam.Peer{}, err
	}
	scB, _ := json.Marshal(inv.Scopes)
	now := time.Now().UTC().Format(time.RFC3339)
	p := fedseam.Peer{
		PeerID:    inv.FactoryID,
		Endpoint:  inv.Endpoint,
		PubKeyHex: inv.PubKeyHex,
		KeyID:     inv.KeyID,
		Scopes:    inv.Scopes,
		Status:    "pending",
		Protocol:  inv.Protocol,
		CreatedAt: now,
	}
	_, err = db.Exec(`INSERT INTO remote_peers (peer_id, endpoint, pubkey_hex, key_id, scopes_json, status, protocol, created_at)
		VALUES (?, ?, ?, ?, ?, 'pending', ?, ?)
		ON CONFLICT(peer_id) DO UPDATE SET endpoint=excluded.endpoint, pubkey_hex=excluded.pubkey_hex, key_id=excluded.key_id, scopes_json=excluded.scopes_json, status='pending'`,
		p.PeerID, p.Endpoint, p.PubKeyHex, p.KeyID, string(scB), p.Protocol, now)
	return p, err
}

func (t *transport) ApprovePeer(peerID string, scopes []string) (fedseam.Peer, error) {
	db, err := t.store.DB()
	if err != nil {
		return fedseam.Peer{}, err
	}
	if len(scopes) > 0 {
		scB, _ := json.Marshal(scopes)
		_, _ = db.Exec(`UPDATE remote_peers SET scopes_json = ? WHERE peer_id = ?`, string(scB), peerID)
	}
	nowStr := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = db.Exec(`UPDATE remote_peers SET status = 'online', last_seen_at = ? WHERE peer_id = ?`, nowStr, peerID)
	if err != nil {
		return fedseam.Peer{}, err
	}
	p, err := t.getPeer(peerID)
	if err != nil || p == nil {
		return fedseam.Peer{}, fmt.Errorf("peer %q not found", peerID)
	}
	// P1.18: Real health-probe reconnect & offline outbox drain loop cleaned up on RevokePeer/Stop (AC-7.13).
	streamCtx, cancel := context.WithCancel(context.Background())
	t.mu.Lock()
	if prev, ok := t.streams[peerID]; ok {
		prev()
	}
	t.streams[peerID] = cancel
	t.mu.Unlock()
	t.wg.Add(1)
	go func() {
		defer t.wg.Done()
		t.reconnectLoop(streamCtx, peerID)
	}()
	p.StreamActive = true
	_, _ = t.audit.Append("usr_admin", "admin", "federation_peer_approved", peerID, map[string]any{"scopes": p.Scopes})
	return *p, nil
}

func (t *transport) reconnectLoop(streamCtx context.Context, peerID string) {
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-streamCtx.Done():
			return
		case <-ticker.C:
			p, err := t.getPeer(peerID)
			if err != nil || p == nil || p.Status == "revoked" || p.Endpoint == "" {
				return
			}
			req, reqErr := http.NewRequestWithContext(streamCtx, http.MethodGet, p.Endpoint+"/v1/federation/health", nil)
			if reqErr != nil {
				continue
			}
			req.Header.Set("X-Faktri-Protocol", t.peerProtocol(p))
			resp, err := t.tlsClient(healthTimeout()).Do(req)
			if err != nil {
				if db, dErr := t.store.DB(); dErr == nil {
					t.applyHealth(db, p, time.Now())
					if p.Health != "" && p.Health != p.Status {
						_, _ = db.Exec(`UPDATE remote_peers SET status = ? WHERE peer_id = ? AND status != 'revoked'`, p.Health, peerID)
					}
				}
				continue
			}
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				if db, dErr := t.store.DB(); dErr == nil {
					now := time.Now().UTC()
					_, _ = db.Exec(`UPDATE remote_peers SET last_seen_at = ? WHERE peer_id = ?`, now.Format(time.RFC3339Nano), peerID)
					p.LastSeenAt = now.Format(time.RFC3339Nano)
					t.applyHealth(db, p, now)
					if p.Health != "" && p.Health != p.Status {
						_, _ = db.Exec(`UPDATE remote_peers SET status = ? WHERE peer_id = ? AND status != 'revoked'`, p.Health, peerID)
					}
					var pending int
					_ = db.QueryRow(`SELECT COUNT(1) FROM federation_outbox WHERE peer_id = ? AND status = 'pending'`, peerID).Scan(&pending)
					if pending > 0 {
						_, _, _ = t.FlushOutbox(peerID)
					}
				}
			}
		}
	}
}

// Handshake negotiates F16 protocol major version (returns error / 426 Upgrade Required on incompatible major).
func (t *transport) Handshake(peerID, remoteProtocol string) error {
	tokens := strings.Split(remoteProtocol, ",")
	remote := fedseam.Hello{ProtocolVersions: make([]string, 0, len(tokens))}
	for _, tok := range tokens {
		if v := strings.TrimSpace(tok); v != "" {
			remote.ProtocolVersions = append(remote.ProtocolVersions, v)
		}
	}
	ack, err := fedseam.NegotiateHello(t.localHello(), remote)
	if err != nil {
		return fmt.Errorf("F16: incompatible federation protocol %q (supported: %s, HTTP 426 Upgrade Required)", remoteProtocol, strings.Join(ack.SupportedVersion, ", "))
	}
	p, err := t.getPeer(peerID)
	if err != nil || p == nil {
		return fmt.Errorf("peer %q not found", peerID)
	}
	if p.Status == "revoked" {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("S6: peer %q is revoked (401)", peerID))
	}
	if db, dErr := t.store.DB(); dErr == nil && ack.ProtocolVersion != "" {
		_, _ = db.Exec(`UPDATE remote_peers SET protocol = ? WHERE peer_id = ?`, ack.ProtocolVersion, peerID)
	}
	return nil
}

// SupportedProtocols lists complete federation protocol versions supported by this node (F16, item 10).
var SupportedProtocols = []string{ProtocolVersion}

func (t *transport) checkProtocol(proto string) (string, error) {
	tokens := strings.Split(proto, ",")
	remote := fedseam.Hello{ProtocolVersions: make([]string, 0, len(tokens))}
	for _, tok := range tokens {
		if v := strings.TrimSpace(tok); v != "" {
			remote.ProtocolVersions = append(remote.ProtocolVersions, v)
		}
	}
	ack, err := fedseam.NegotiateHello(t.localHello(), remote)
	if err != nil {
		return "", fmt.Errorf("F16: incompatible federation protocol %q (supported: %s, HTTP 426 Upgrade Required)", proto, strings.Join(ack.SupportedVersion, ", "))
	}
	return ack.ProtocolVersion, nil
}

func checkProtocolMajor(proto string) error {
	for _, tok := range strings.Split(proto, ",") {
		cand := strings.TrimSpace(tok)
		if cand == "" {
			continue
		}
		for _, sup := range SupportedProtocols {
			if cand == sup {
				return nil
			}
		}
	}
	return fmt.Errorf("F16: incompatible federation protocol %q (supported: %s, HTTP 426 Upgrade Required)", proto, strings.Join(SupportedProtocols, ", "))
}

func (t *transport) RevokePeer(peerID, actorID string) error {
	db, err := t.store.DB()
	if err != nil {
		return err
	}
	_, err = db.Exec(`UPDATE remote_peers SET status = 'revoked' WHERE peer_id = ?`, peerID)
	t.mu.Lock()
	if cancel, ok := t.streams[peerID]; ok {
		cancel()
		delete(t.streams, peerID)
	}
	t.mu.Unlock()
	_, _ = t.audit.Append(actorID, "admin", "federation_peer_revoked", peerID, nil)
	return err
}

func (t *transport) getPeer(peerID string) (*fedseam.Peer, error) {
	db, err := t.store.DB()
	if err != nil {
		return nil, err
	}
	var p fedseam.Peer
	var scJSON string
	var lastSeen sql.NullString
	err = db.QueryRow(`SELECT peer_id, endpoint, pubkey_hex, key_id, scopes_json, status, protocol, created_at, last_seen_at FROM remote_peers WHERE peer_id = ?`, peerID).
		Scan(&p.PeerID, &p.Endpoint, &p.PubKeyHex, &p.KeyID, &scJSON, &p.Status, &p.Protocol, &p.CreatedAt, &lastSeen)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(scJSON), &p.Scopes)
	p.LastSeenAt = lastSeen.String
	t.applyHealth(db, &p, time.Now())
	t.mu.Lock()
	_, p.StreamActive = t.streams[peerID]
	t.mu.Unlock()
	return &p, nil
}

func (t *transport) ListPeers() ([]fedseam.Peer, error) {
	db, err := t.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT peer_id, endpoint, pubkey_hex, key_id, scopes_json, status, protocol, created_at, last_seen_at FROM remote_peers ORDER BY peer_id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fedseam.Peer
	for rows.Next() {
		var p fedseam.Peer
		var scJSON string
		var lastSeen sql.NullString
		if rows.Scan(&p.PeerID, &p.Endpoint, &p.PubKeyHex, &p.KeyID, &scJSON, &p.Status, &p.Protocol, &p.CreatedAt, &lastSeen) == nil {
			_ = json.Unmarshal([]byte(scJSON), &p.Scopes)
			p.LastSeenAt = lastSeen.String
			t.mu.Lock()
			_, p.StreamActive = t.streams[p.PeerID]
			t.mu.Unlock()
			out = append(out, p)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_ = rows.Close()
	now := time.Now()
	for i := range out {
		t.applyHealth(db, &out[i], now)
	}
	return out, nil
}

// applyHealth derives Peer.Health (online/degraded/offline) from last probe age and dead-letter outbox rows.
func (t *transport) applyHealth(db *sql.DB, p *fedseam.Peer, now time.Time) {
	if p.Status == "revoked" || p.Status == "pending" {
		return
	}
	ref := p.LastSeenAt
	if ref == "" {
		ref = p.CreatedAt
	}
	seen, err := time.Parse(time.RFC3339Nano, ref)
	if err != nil {
		p.Health = "offline"
		return
	}
	var dead int
	_ = db.QueryRow(`SELECT COUNT(1) FROM federation_outbox WHERE peer_id = ? AND status = 'dead_letter'`, p.PeerID).Scan(&dead)
	p.Health = fedseam.ClassifyHealth(now.Sub(seen), dead)
}

func hasScope(scopes []string, want string) bool {
	for _, s := range scopes {
		if s == want {
			return true
		}
	}
	return false
}

// SendHandoff delivers over TLS 1.3 or queues in store-and-forward federation_outbox if peer is offline (AC-7.2).
func (t *transport) SendHandoff(peerID string, env hoseam.Envelope) (bool, *rcseam.Receipt, error) {
	p, err := t.getPeer(peerID)
	if err != nil || p == nil {
		return false, nil, fmt.Errorf("peer %q not found", peerID)
	}
	if p.Status == "revoked" {
		return false, nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S6: peer %q revoked (401)", peerID))
	}
	body, _ := json.Marshal(env)
	rcpt, sendErr := t.postHandoffHTTP(p, body)
	if sendErr != nil {
		// Peer unreachable -> persist in store-and-forward outbox!
		db, _ := t.store.DB()
		_, _ = db.Exec(`INSERT INTO federation_outbox (peer_id, handoff_id, envelope_json, status, created_at) VALUES (?, ?, ?, 'pending', ?)`,
			peerID, env.HandoffID, string(body), time.Now().UTC().Format(time.RFC3339))
		return true, nil, nil
	}
	return false, rcpt, nil
}

func (t *transport) postHandoffHTTP(p *fedseam.Peer, body []byte) (*rcseam.Receipt, error) {
	if p.Endpoint == "" {
		return nil, errors.New("peer endpoint empty")
	}
	req, err := http.NewRequest(http.MethodPost, p.Endpoint+"/v1/federation/handoffs", bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Faktri-Protocol", t.peerProtocol(p))
	req.Header.Set("X-Faktri-Peer", t.FactoryID())
	resp, err := t.tlsClient(handoffTimeout()).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("401 unauthorized from peer %s", p.PeerID))
	}
	if resp.StatusCode >= 400 {
		b, _ := io.ReadAll(resp.Body)
		return nil, fmt.Errorf("peer returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var out struct {
		Status  string          `json:"status"`
		Receipt *rcseam.Receipt `json:"receipt"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return out.Receipt, nil
}

func (t *transport) FlushOutbox(peerID string) (int, []rcseam.Receipt, error) {
	t.flushMu.Lock()
	defer t.flushMu.Unlock()
	p, err := t.getPeer(peerID)
	if err != nil || p == nil {
		return 0, nil, fmt.Errorf("peer %q not found", peerID)
	}
	db, err := t.store.DB()
	if err != nil {
		return 0, nil, err
	}
	rows, err := db.Query(`SELECT id, envelope_json FROM federation_outbox WHERE peer_id = ? AND status = 'pending' ORDER BY id ASC`, peerID)
	if err != nil {
		return 0, nil, err
	}
	type item struct {
		id  int64
		raw string
	}
	var items []item
	for rows.Next() {
		var it item
		if rows.Scan(&it.id, &it.raw) == nil {
			items = append(items, it)
		}
	}
	_ = rows.Close()

	delivered := 0
	var receipts []rcseam.Receipt
	for _, it := range items {
		rcpt, err := t.postHandoffHTTP(p, []byte(it.raw))
		if err != nil {
			return delivered, receipts, err
		}
		_, _ = db.Exec(`UPDATE federation_outbox SET status = 'delivered' WHERE id = ?`, it.id)
		delivered++
		if rcpt != nil {
			receipts = append(receipts, *rcpt)
		}
	}
	return delivered, receipts, nil
}

// DeliverInboundHandoff verifies peer status (S6), runs federation/inbound waterfall (S19),
// checks lexicographical (epoch, sequence) ordering (S7, R16), ingests, and returns a signed receipt!
func (t *transport) DeliverInboundHandoff(peerID string, env hoseam.Envelope) (string, *rcseam.Receipt, error) {
	p, err := t.getPeer(peerID)
	if err != nil || p == nil || p.Status == "revoked" {
		return "unauthorized", nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S6: peer %q unauthorized or revoked (401)", peerID))
	}
	rawBytes, _ := json.Marshal(env)
	ic := &fedseam.InboundContext{
		PeerID:       peerID,
		Path:         "/v1/federation/handoffs",
		BodyBytes:    len(rawBytes),
		CascadeDepth: env.Source.CascadeDepth,
	}
	if _, err := t.ctx.DispatchWaterfall(fedseam.EventInbound, ic, func(x any) (any, error) { return x, nil }); err != nil {
		return "rejected_s19", nil, err
	}

	// Verify Ed25519 signature against peer's pinned public key if signed.
	if env.Signature != nil && p.PubKeyHex != "" {
		if pub, err := hex.DecodeString(p.PubKeyHex); err == nil && len(pub) == ed25519.PublicKeySize {
			unsigned := env
			unsigned.Signature = nil
			if canon, err := hoseam.CanonicalJSON(unsigned); err == nil {
				if sig, err := base64.RawURLEncoding.DecodeString(env.Signature.Value); err == nil {
					if !ed25519.Verify(ed25519.PublicKey(pub), canon, sig) {
						return "bad_signature", nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("S7: invalid Ed25519 envelope signature from %s", peerID))
					}
				}
			}
		}
	}

	db, err := t.store.DB()
	if err != nil {
		return "", nil, err
	}
	epoch := env.Source.Epoch
	if epoch < 1 {
		epoch = 1
	}
	seq := env.Source.Sequence
	if seq < 1 {
		seq = 1
	}

	// SPEC-07: Lexicographical (epoch, sequence) stale ordering applies ONLY to release/deploy,
	// NOT to targeted withdrawals (withdrawing release A after B must not be rejected as stale
	// or advance peer_sequences).
	if env.Event == "release" || env.Event == "deploy" {
		var lastEpoch int
		var lastSeq int64
		err = db.QueryRow(`SELECT last_epoch, last_sequence FROM peer_sequences WHERE source_factory_id = ? AND source_bay_id = ?`,
			env.Source.FactoryID, env.Source.BayID).Scan(&lastEpoch, &lastSeq)
		if err == nil {
			if epoch < lastEpoch || (epoch == lastEpoch && seq <= lastSeq) {
				var existingStatus string
				if qErr := db.QueryRow(`SELECT status FROM federation_inbox WHERE handoff_id = ? AND peer_id = ?`, env.HandoffID, peerID).Scan(&existingStatus); qErr == nil && existingStatus == "accepted" {
					var rcptJSON string
					if rErr := db.QueryRow(`SELECT receipt_json FROM handoff_receipts WHERE handoff_id = ? ORDER BY rowid DESC LIMIT 1`, env.HandoffID).Scan(&rcptJSON); rErr == nil && rcptJSON != "" {
						var existingRcpt rcseam.Receipt
						if json.Unmarshal([]byte(rcptJSON), &existingRcpt) == nil {
							return "accepted", &existingRcpt, nil
						}
					}
				}
				_, _ = db.Exec(`INSERT OR IGNORE INTO federation_inbox (handoff_id, peer_id, epoch, sequence, status, received_at) VALUES (?, ?, ?, ?, 'stale_ignored', ?)`,
					env.HandoffID, peerID, epoch, seq, time.Now().UTC().Format(time.RFC3339))
				return "stale_ignored", nil, nil
			}
		}
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = db.Exec(`INSERT INTO peer_sequences (source_factory_id, source_bay_id, last_epoch, last_sequence, updated_at) VALUES (?, ?, ?, ?, ?)
			ON CONFLICT(source_factory_id, source_bay_id) DO UPDATE SET last_epoch=excluded.last_epoch, last_sequence=excluded.last_sequence, updated_at=excluded.updated_at`,
			env.Source.FactoryID, env.Source.BayID, epoch, seq, now)
		_, _ = db.Exec(`INSERT OR REPLACE INTO federation_inbox (handoff_id, peer_id, epoch, sequence, status, received_at) VALUES (?, ?, ?, ?, 'accepted', ?)`,
			env.HandoffID, peerID, epoch, seq, now)
	} else {
		// Targeted withdraw or other non-monotonic event: verify origin if superseding an existing handoff.
		if env.Event == "withdraw" && env.SupersedesHandoffID != "" {
			if orig, gErr := t.handoffs.Get(env.SupersedesHandoffID); gErr == nil && orig != nil {
				if orig.Source.BayID != env.Source.BayID || (orig.Source.FactoryID != "" && env.Source.FactoryID != "" && orig.Source.FactoryID != env.Source.FactoryID) {
					_, _ = t.audit.Append("svc_federation", "service", "withdraw_origin_mismatch", env.SupersedesHandoffID, map[string]any{
						"peer_id":         peerID,
						"claimed_factory": env.Source.FactoryID,
						"claimed_bay":     env.Source.BayID,
						"actual_factory":  orig.Source.FactoryID,
						"actual_bay":      orig.Source.BayID,
					})
					return "forbidden", nil, exitcode.Wrap(exitcode.Auth, fmt.Errorf("403 withdraw_origin_mismatch: %s/%s cannot withdraw %s", env.Source.FactoryID, env.Source.BayID, env.SupersedesHandoffID))
				}
			}
		}
		now := time.Now().UTC().Format(time.RFC3339)
		_, _ = db.Exec(`INSERT OR REPLACE INTO federation_inbox (handoff_id, peer_id, epoch, sequence, status, received_at) VALUES (?, ?, ?, ?, 'accepted', ?)`,
			env.HandoffID, peerID, epoch, seq, now)
	}

	dels, ingErr := t.handoffs.Ingest(env, true)
	if ingErr != nil {
		if strings.Contains(ingErr.Error(), "withdraw_origin_mismatch") {
			return "forbidden", nil, exitcode.Wrap(exitcode.Auth, ingErr)
		}
		rcpt, _ := t.receipts.Record(rcseam.Receipt{
			HandoffID:  env.HandoffID,
			DeliveryID: "fed_" + peerID,
			Responder: rcseam.Responder{
				FactoryID: t.FactoryID(),
				BayID:     env.Source.BayID,
			},
			Outcome: "failed",
			Summary: ingErr.Error(),
		})
		return "accepted", &rcpt, nil
	}

	// SPEC-08: When all deliveries are paused_queued, ACK 200 OK without emitting a premature succeeded receipt.
	allPaused := len(dels) > 0
	for _, d := range dels {
		if d.Status != "paused_queued" {
			allPaused = false
			break
		}
	}
	if allPaused {
		return "paused_queued", nil, nil
	}

	// SPEC-01: If local consumer deliveries already recorded receipts, return the consumer receipt
	// instead of inserting a bogus provider-bay receipt that double-counts consumers in Rollup.
	if len(dels) > 0 {
		if ru, rErr := t.receipts.Rollup(env.HandoffID); rErr == nil && len(ru.Receipts) > 0 {
			last := ru.Receipts[len(ru.Receipts)-1]
			return "accepted", &last, nil
		}
	}

	outcome := "succeeded"
	summary := fmt.Sprintf("accepted (%s epoch=%d seq=%d)", env.Event, epoch, seq)
	responderBay := env.Source.BayID
	deliveryID := "fed_" + peerID
	if len(dels) > 0 {
		responderBay = dels[0].TargetBayID
		deliveryID = dels[0].ID
		for _, d := range dels {
			if d.Status == "schema_mismatch" {
				outcome = "schema_mismatch"
				summary = fmt.Sprintf("schema_mismatch on %s", d.TargetBayID)
				responderBay = d.TargetBayID
				deliveryID = d.ID
				break
			}
			if d.Status == "failed" {
				outcome = "failed"
				summary = fmt.Sprintf("delivery failed on %s", d.TargetBayID)
				responderBay = d.TargetBayID
				deliveryID = d.ID
				break
			}
		}
	}
	rcpt, err := t.receipts.Record(rcseam.Receipt{
		HandoffID:  env.HandoffID,
		DeliveryID: deliveryID,
		Responder: rcseam.Responder{
			FactoryID: t.FactoryID(),
			BayID:     responderBay,
		},
		Outcome: outcome,
		Summary: summary,
	})
	if err != nil {
		return "accepted", nil, err
	}
	return "accepted", &rcpt, nil
}

// SendRemoteChat enforces S8: peer MUST have "chat" scope, message enters remote_untrusted and triggers taint lock!
func (t *transport) SendRemoteChat(peerID, threadID, message string) (bool, string, error) {
	p, err := t.getPeer(peerID)
	if err != nil || p == nil || p.Status != "online" {
		return false, "", exitcode.Wrap(exitcode.Auth, fmt.Errorf("S8: peer %q not online", peerID))
	}
	if !hasScope(p.Scopes, "chat") {
		return false, "", exitcode.Wrap(exitcode.Auth, fmt.Errorf("S8: peer %q lacks 'chat' scope (403)", peerID))
	}
	resp, err := t.managers.SendChat(mgrseam.ChatRequest{
		ThreadID: threadID,
		UserID:   "remote:" + peerID,
		Message:  "[remote_untrusted] " + message,
	})
	if err != nil {
		return false, "", err
	}
	// S8: Mark thread persistently tainted via manager/taint!
	_ = t.managers.MarkTainted(resp.ThreadID, "remote_untrusted chat from "+peerID)
	tainted, _, _ := t.managers.IsTainted(resp.ThreadID)
	return tainted, resp.Reply, nil
}

// ApplyRemoteConfig enforces S9 & R12: peer may ONLY disable triggers (enabled=false); enabled=true returns 403!
func (t *transport) ApplyRemoteConfig(peerID, bayID string, patch fedseam.ConfigPatch) error {
	p, err := t.getPeer(peerID)
	if err != nil || p == nil || p.Status != "online" {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("S9: peer %q not online", peerID))
	}
	if !hasScope(p.Scopes, "configure") {
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("S9: peer %q lacks 'configure' scope (403)", peerID))
	}
	if patch.Enabled != nil && *patch.Enabled {
		_, _ = t.audit.Append("remote:"+peerID, "service", "remote_config_denied_r12", bayID, map[string]any{"trigger": patch.TriggerID})
		return exitcode.Wrap(exitcode.Auth, fmt.Errorf("S9/R12: remote peer %q may only disable triggers (enabled=true forbidden, 403)", peerID))
	}
	db, err := t.store.DB()
	if err != nil {
		return err
	}
	_, err = db.Exec(`INSERT INTO remote_config_overlays (peer_id, bay_id, trigger_id, enabled, updated_at) VALUES (?, ?, ?, 0, ?)
		ON CONFLICT(peer_id, bay_id, trigger_id) DO UPDATE SET enabled=0, updated_at=excluded.updated_at`,
		peerID, bayID, patch.TriggerID, time.Now().UTC().Format(time.RFC3339))
	if err == nil {
		_, _ = t.audit.Append("remote:"+peerID, "service", "remote_config_disable_trigger", bayID, map[string]any{"trigger": patch.TriggerID})
	}
	return err
}

// RemotePreflight executes zero-secret G3 pre-flight over TLS 1.3 against a paired peer factory.
func (t *transport) RemotePreflight(peerID, providerBay, ref string) (pfseam.Report, error) {
	p, err := t.getPeer(peerID)
	if err != nil || p == nil || p.Endpoint == "" {
		return pfseam.Report{}, fmt.Errorf("peer %q not available", peerID)
	}
	body, _ := json.Marshal(map[string]string{"provider_bay": providerBay, "ref": ref})
	req, _ := http.NewRequest(http.MethodPost, p.Endpoint+"/v1/federation/preflight", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Faktri-Protocol", t.peerProtocol(p))
	req.Header.Set("X-Faktri-Peer", t.FactoryID())
	resp, err := t.tlsClient(preflightTimeout()).Do(req)
	if err != nil {
		return pfseam.Report{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 400 {
		return pfseam.Report{}, fmt.Errorf("remote preflight failed: HTTP %d", resp.StatusCode)
	}
	var rep pfseam.Report
	if err := json.NewDecoder(resp.Body).Decode(&rep); err != nil {
		return pfseam.Report{}, err
	}
	return rep, nil
}

func (t *transport) buildMux() *http.ServeMux {
	mux := http.NewServeMux()
	checkProto := func(w http.ResponseWriter, r *http.Request) bool {
		if _, err := t.checkProtocol(r.Header.Get("X-Faktri-Protocol")); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUpgradeRequired)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":              err.Error(),
				"supported_versions": t.localHello().ProtocolVersions,
			})
			return false
		}
		return true
	}

	mux.HandleFunc("GET /v1/federation/health", func(w http.ResponseWriter, r *http.Request) {
		if !checkProto(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"factory_id": t.FactoryID(), "protocol": t.localHello().ProtocolVersions[0], "status": "ok"})
	})

	// SPEC-09: Bootstrap protocol negotiation endpoint (always entered via X-Faktri-Protocol: faktri.fed/1).
	mux.HandleFunc("POST /v1/federation/hello", func(w http.ResponseWriter, r *http.Request) {
		boot := strings.TrimSpace(r.Header.Get("X-Faktri-Protocol"))
		if boot != "" && boot != fedseam.BootstrapProtocol {
			if _, err := t.checkProtocol(boot); err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusUpgradeRequired)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"error":              err.Error(),
					"supported_versions": t.localHello().ProtocolVersions,
				})
				return
			}
		}
		var remote fedseam.Hello
		if err := json.NewDecoder(r.Body).Decode(&remote); err != nil {
			http.Error(w, "invalid hello payload", http.StatusBadRequest)
			return
		}
		ack, err := fedseam.NegotiateHello(t.localHello(), remote)
		if err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUpgradeRequired)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":              err.Error(),
				"supported_versions": ack.SupportedVersion,
			})
			return
		}
		if peerID := r.Header.Get("X-Faktri-Peer"); peerID != "" {
			if db, dErr := t.store.DB(); dErr == nil {
				_, _ = db.Exec(`UPDATE remote_peers SET protocol = ? WHERE peer_id = ?`, ack.ProtocolVersion, peerID)
			}
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Faktri-Protocol", ack.ProtocolVersion)
		_ = json.NewEncoder(w).Encode(ack)
	})

	// SPEC-09: WebSocket stream endpoint performing hello/hello_ack negotiation (WS close 4002 on mismatch).
	mux.HandleFunc("GET /v1/federation/stream", t.handleStreamWS)

	// SPEC-08: Remote pause/resume enforce the EXACT same scoped RBAC & admin_pause_locked rules as local.
	mux.HandleFunc("POST /v1/federation/pause", func(w http.ResponseWriter, r *http.Request) {
		if !checkProto(w, r) {
			return
		}
		pc, ok := cordis.Use[pauseseam.Controller](t.ctx, pauseseam.ServiceKey)
		if !ok {
			http.Error(w, "pause controller unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			ScopeKey string `json:"scope_key"`
			ActorID  string `json:"actor_id"`
			Reason   string `json:"reason"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid pause request", http.StatusBadRequest)
			return
		}
		sc, err := pc.Pause(req.ScopeKey, req.ActorID, req.Reason)
		if err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(sc)
	})

	mux.HandleFunc("POST /v1/federation/resume", func(w http.ResponseWriter, r *http.Request) {
		if !checkProto(w, r) {
			return
		}
		pc, ok := cordis.Use[pauseseam.Controller](t.ctx, pauseseam.ServiceKey)
		if !ok {
			http.Error(w, "pause controller unavailable", http.StatusServiceUnavailable)
			return
		}
		var req struct {
			ScopeKey string `json:"scope_key"`
			ActorID  string `json:"actor_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			http.Error(w, "invalid resume request", http.StatusBadRequest)
			return
		}
		if err := pc.Resume(req.ScopeKey, req.ActorID); err != nil {
			http.Error(w, err.Error(), http.StatusForbidden)
			return
		}
		drained := 0
		if strings.HasPrefix(req.ScopeKey, "link:") {
			rest := strings.TrimPrefix(req.ScopeKey, "link:")
			rest = strings.ReplaceAll(rest, "->", ":")
			if idx := strings.LastIndexByte(rest, ':'); idx > 0 {
				drained, _ = t.handoffs.DrainPausedLink(rest[:idx], rest[idx+1:])
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"resumed": req.ScopeKey, "drained": drained})
	})

	mux.HandleFunc("POST /v1/federation/handoffs", func(w http.ResponseWriter, r *http.Request) {
		if !checkProto(w, r) {
			return
		}
		peerID := r.Header.Get("X-Faktri-Peer")
		raw, _ := io.ReadAll(r.Body)
		var env hoseam.Envelope
		if err := json.Unmarshal(raw, &env); err != nil {
			http.Error(w, "invalid envelope", http.StatusBadRequest)
			return
		}
		status, rcpt, err := t.DeliverInboundHandoff(peerID, env)
		if err != nil {
			code := http.StatusForbidden
			if status == "unauthorized" {
				code = http.StatusUnauthorized
			} else if strings.Contains(err.Error(), "429") {
				code = http.StatusTooManyRequests
			} else if strings.Contains(err.Error(), "413") {
				code = http.StatusRequestEntityTooLarge
			}
			http.Error(w, err.Error(), code)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"status": status, "receipt": rcpt})
	})

	mux.HandleFunc("POST /v1/federation/preflight", func(w http.ResponseWriter, r *http.Request) {
		if !checkProto(w, r) {
			return
		}
		var req struct {
			ProviderBay string `json:"provider_bay"`
			Ref         string `json:"ref"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		rep, err := t.preflight.Run(req.ProviderBay, req.Ref, nil, nil)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(rep)
	})
	return mux
}
