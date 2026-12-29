// Package auditchain implements the audit.log Cordis plugin: append-only SHA-256
// hash-chained audit_events plus Ed25519-signed checkpoints (S17).
package auditchain

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	redactseam "github.com/pvkarthikk/FaktriOS/internal/seams/redact"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

const (
	genesisHash     = "0000000000000000000000000000000000000000000000000000000000000000"
	factoryKeySlot  = "factory.ed25519.private"
	factoryPubSlot  = "factory.ed25519.public"
	factoryKeyIDKey = "factory.ed25519.key_id"
)

// Plugin provides audit.log.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "audit/chain" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(redactseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, err := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	if err != nil {
		return err
	}
	ks, err := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	if err != nil {
		return err
	}
	_, err = ctx.Provide(auditseam.ServiceKey, &service{ctx: ctx, store: st, ks: ks})
	return err
}

type service struct {
	mu    sync.Mutex
	ctx   *cordis.Context
	store storeseam.Store
	ks    ksseam.Store
}

func computeEventHash(prevHash string, seq int64, ts, actorID, actorRole, action, target, payloadJSON string) string {
	h := sha256.New()
	fmt.Fprintf(h, "%s|%d|%s|%s|%s|%s|%s|%s", prevHash, seq, ts, actorID, actorRole, action, target, payloadJSON)
	return hex.EncodeToString(h.Sum(nil))
}

func (s *service) ensureSigningKey() (ed25519.PrivateKey, ed25519.PublicKey, string, error) {
	if priv, err := s.ks.Get(factoryKeySlot); err == nil && len(priv) == ed25519.PrivateKeySize {
		pub := ed25519.PrivateKey(priv).Public().(ed25519.PublicKey)
		kidBytes, _ := s.ks.Get(factoryKeyIDKey)
		kid := string(kidBytes)
		if kid == "" {
			sum := sha256.Sum256(pub)
			kid = "fk_" + hex.EncodeToString(sum[:8])
			_ = s.ks.Set(factoryKeyIDKey, []byte(kid))
		}
		return ed25519.PrivateKey(priv), pub, kid, nil
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, "", err
	}
	sum := sha256.Sum256(pub)
	kid := "fk_" + hex.EncodeToString(sum[:8])
	if err := s.ks.Set(factoryKeySlot, priv); err != nil {
		return nil, nil, "", err
	}
	_ = s.ks.Set(factoryPubSlot, pub)
	_ = s.ks.Set(factoryKeyIDKey, []byte(kid))
	return priv, pub, kid, nil
}

func (s *service) Append(actorID, actorRole, action, target string, detail map[string]any) (auditseam.Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if detail == nil {
		detail = map[string]any{}
	}
	rawJSON, err := json.Marshal(detail)
	if err != nil {
		return auditseam.Event{}, err
	}

	ev := &auditseam.Event{
		Timestamp:   time.Now().UTC().Format(time.RFC3339Nano),
		ActorID:     actorID,
		ActorRole:   actorRole,
		Action:      action,
		Target:      target,
		PayloadJSON: string(rawJSON),
	}

	// Pass through audit/append waterfall (Sealed redact/default scrubs secrets here).
	res, err := s.ctx.DispatchWaterfall(auditseam.EventAppend, ev, func(p any) (any, error) {
		return p, nil
	})
	if err != nil {
		return auditseam.Event{}, err
	}
	if updated, ok := res.(*auditseam.Event); ok && updated != nil {
		ev = updated
	}

	db, err := s.store.DB()
	if err != nil {
		return auditseam.Event{}, err
	}

	tx, err := db.Begin()
	if err != nil {
		return auditseam.Event{}, err
	}
	defer func() { _ = tx.Rollback() }()

	var lastSeq int64
	prev := genesisHash
	err = tx.QueryRow(`SELECT seq, hash FROM audit_events ORDER BY seq DESC LIMIT 1`).Scan(&lastSeq, &prev)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return auditseam.Event{}, err
	}

	nextSeq := lastSeq + 1
	ev.Seq = nextSeq
	ev.PrevHash = prev
	ev.Hash = computeEventHash(ev.PrevHash, ev.Seq, ev.Timestamp, ev.ActorID, ev.ActorRole, ev.Action, ev.Target, ev.PayloadJSON)

	if _, err := tx.Exec(
		`INSERT INTO audit_events(seq, ts, actor_id, actor_role, action, target, payload_json, prev_hash, hash) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.Seq, ev.Timestamp, ev.ActorID, ev.ActorRole, ev.Action, ev.Target, ev.PayloadJSON, ev.PrevHash, ev.Hash,
	); err != nil {
		return auditseam.Event{}, fmt.Errorf("insert audit_event: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return auditseam.Event{}, err
	}
	return *ev, nil
}

func (s *service) List(f auditseam.Filter) ([]auditseam.Event, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	var conds []string
	var args []any
	if f.ActorID != "" {
		conds = append(conds, "actor_id = ?")
		args = append(args, f.ActorID)
	}
	if f.Action != "" {
		conds = append(conds, "action = ?")
		args = append(args, f.Action)
	}
	if !f.Since.IsZero() {
		conds = append(conds, "ts >= ?")
		args = append(args, f.Since.UTC().Format(time.RFC3339Nano))
	}
	q := `SELECT seq, ts, actor_id, actor_role, action, target, payload_json, prev_hash, hash FROM audit_events`
	if len(conds) > 0 {
		q += " WHERE " + strings.Join(conds, " AND ")
	}
	q += " ORDER BY seq ASC"
	if f.Limit > 0 {
		q += fmt.Sprintf(" LIMIT %d", f.Limit)
	}
	rows, err := db.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []auditseam.Event{}
	for rows.Next() {
		var e auditseam.Event
		if err := rows.Scan(&e.Seq, &e.Timestamp, &e.ActorID, &e.ActorRole, &e.Action, &e.Target, &e.PayloadJSON, &e.PrevHash, &e.Hash); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *service) CreateCheckpoint() (auditseam.Checkpoint, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	db, err := s.store.DB()
	if err != nil {
		return auditseam.Checkpoint{}, err
	}
	var seq int64
	var hash string
	err = db.QueryRow(`SELECT seq, hash FROM audit_events ORDER BY seq DESC LIMIT 1`).Scan(&seq, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		seq = 0
		hash = genesisHash
	} else if err != nil {
		return auditseam.Checkpoint{}, err
	}

	priv, _, kid, err := s.ensureSigningKey()
	if err != nil {
		return auditseam.Checkpoint{}, err
	}
	msg := fmt.Sprintf("faktri-checkpoint|%d|%s|%s", seq, hash, kid)
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, []byte(msg)))
	now := time.Now().UTC().Format(time.RFC3339Nano)
	res, err := db.Exec(`INSERT INTO audit_checkpoints(seq, event_hash, key_id, signature, created_at) VALUES(?, ?, ?, ?, ?)`, seq, hash, kid, sig, now)
	if err != nil {
		return auditseam.Checkpoint{}, err
	}
	id, _ := res.LastInsertId()
	return auditseam.Checkpoint{ID: id, Seq: seq, EventHash: hash, KeyID: kid, Signature: sig, CreatedAt: now}, nil
}

func (s *service) LatestCheckpoint() (*auditseam.Checkpoint, error) {
	db, err := s.store.DB()
	if err != nil {
		return nil, err
	}
	var cp auditseam.Checkpoint
	err = db.QueryRow(`SELECT id, seq, event_hash, key_id, signature, created_at FROM audit_checkpoints ORDER BY id DESC LIMIT 1`).
		Scan(&cp.ID, &cp.Seq, &cp.EventHash, &cp.KeyID, &cp.Signature, &cp.CreatedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cp, nil
}

func (s *service) Verify() (auditseam.VerifyResult, error) {
	db, err := s.store.DB()
	if err != nil {
		return auditseam.VerifyResult{}, err
	}
	rows, err := db.Query(`SELECT seq, ts, actor_id, actor_role, action, target, payload_json, prev_hash, hash FROM audit_events ORDER BY seq ASC`)
	if err != nil {
		return auditseam.VerifyResult{}, err
	}
	defer rows.Close()

	var expectedSeq int64 = 1
	prevHash := genesisHash
	hashesBySeq := map[int64]string{0: genesisHash}
	count := 0
	for rows.Next() {
		var e auditseam.Event
		if err := rows.Scan(&e.Seq, &e.Timestamp, &e.ActorID, &e.ActorRole, &e.Action, &e.Target, &e.PayloadJSON, &e.PrevHash, &e.Hash); err != nil {
			return auditseam.VerifyResult{}, err
		}
		if e.Seq != expectedSeq {
			return auditseam.VerifyResult{
				Valid:         false,
				EventsChecked: count,
				BrokenSeq:     expectedSeq,
				FailureReason: fmt.Sprintf("missing or reordered audit sequence: expected seq %d, found %d", expectedSeq, e.Seq),
			}, nil
		}
		if e.PrevHash != prevHash {
			return auditseam.VerifyResult{
				Valid:         false,
				EventsChecked: count,
				BrokenSeq:     e.Seq,
				FailureReason: fmt.Sprintf("broken prev_hash link at seq %d", e.Seq),
			}, nil
		}
		want := computeEventHash(e.PrevHash, e.Seq, e.Timestamp, e.ActorID, e.ActorRole, e.Action, e.Target, e.PayloadJSON)
		if e.Hash != want {
			return auditseam.VerifyResult{
				Valid:         false,
				EventsChecked: count,
				BrokenSeq:     e.Seq,
				FailureReason: fmt.Sprintf("hash mismatch (tampered row) at seq %d", e.Seq),
			}, nil
		}
		hashesBySeq[e.Seq] = e.Hash
		prevHash = e.Hash
		expectedSeq++
		count++
	}
	if err := rows.Err(); err != nil {
		return auditseam.VerifyResult{}, err
	}

	// Verify Ed25519 signatures on all checkpoints.
	cpRows, err := db.Query(`SELECT id, seq, event_hash, key_id, signature FROM audit_checkpoints ORDER BY id ASC`)
	if err != nil {
		return auditseam.VerifyResult{}, err
	}
	defer cpRows.Close()

	cpOK := 0
	var pub ed25519.PublicKey
	if rawPub, err := s.ks.Get(factoryPubSlot); err == nil && len(rawPub) == ed25519.PublicKeySize {
		pub = ed25519.PublicKey(rawPub)
	}
	for cpRows.Next() {
		var id, seq int64
		var evHash, kid, sigB64 string
		if err := cpRows.Scan(&id, &seq, &evHash, &kid, &sigB64); err != nil {
			return auditseam.VerifyResult{}, err
		}
		if got, ok := hashesBySeq[seq]; !ok || got != evHash {
			return auditseam.VerifyResult{
				Valid:         false,
				EventsChecked: count,
				BrokenSeq:     seq,
				FailureReason: fmt.Sprintf("checkpoint %d references seq %d hash %s which does not match chain", id, seq, evHash),
			}, nil
		}
		if len(pub) == ed25519.PublicKeySize {
			sig, err := base64.StdEncoding.DecodeString(sigB64)
			msg := fmt.Sprintf("faktri-checkpoint|%d|%s|%s", seq, evHash, kid)
			if err != nil || !ed25519.Verify(pub, []byte(msg), sig) {
				return auditseam.VerifyResult{
					Valid:         false,
					EventsChecked: count,
					BrokenSeq:     seq,
					FailureReason: fmt.Sprintf("checkpoint %d Ed25519 signature verification failed", id),
				}, nil
			}
		}
		cpOK++
	}

	return auditseam.VerifyResult{
		Valid:         true,
		EventsChecked: count,
		CheckpointsOK: cpOK,
		HeadHash:      prevHash,
	}, nil
}
