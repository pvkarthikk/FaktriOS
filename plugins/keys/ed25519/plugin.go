// Package keysed25519 implements federation.keys with active -> retiring -> revoked lifecycle (S6).
package keysed25519

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	ksseam "github.com/pvkarthikk/FaktriOS/internal/seams/keystore"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// Plugin provides federation.keys enforcing S6 Ed25519 key rotation grace windows and instant revocation.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "keys/ed25519" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(ksseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	ks, _ := cordis.MustUse[ksseam.Store](ctx, ksseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	_, err := ctx.Provide(fedseam.KeysKey, &manager{store: st, ks: ks, audit: aud})
	return err
}

type manager struct {
	store storeseam.Store
	ks    ksseam.Store
	audit auditseam.Service
}

func (m *manager) createKey(actorID string) (fedseam.KeyRecord, ed25519.PrivateKey, error) {
	db, err := m.store.DB()
	if err != nil {
		return fedseam.KeyRecord{}, nil, err
	}
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return fedseam.KeyRecord{}, nil, err
	}
	h := sha256.Sum256(pub)
	kid := "key_" + hex.EncodeToString(h[:8])
	now := time.Now().UTC().Format(time.RFC3339)
	if err := m.ks.Set("fed.key."+kid, []byte(priv)); err != nil {
		return fedseam.KeyRecord{}, nil, err
	}
	// Mirror active signing key for handoff/receipt compatibility.
	_ = m.ks.Set("factory.ed25519.priv", []byte(priv))

	rec := fedseam.KeyRecord{
		KeyID:     kid,
		Status:    "active",
		PublicHex: hex.EncodeToString(pub),
		CreatedAt: now,
	}
	_, err = db.Exec(`INSERT INTO factory_keys (key_id, status, public_hex, created_at) VALUES (?, 'active', ?, ?)`,
		rec.KeyID, rec.PublicHex, rec.CreatedAt)
	if err != nil {
		return fedseam.KeyRecord{}, nil, err
	}
	_, _ = m.audit.Append(actorID, "admin", "key_created", kid, nil)
	return rec, priv, nil
}

func (m *manager) ActiveKey() (fedseam.KeyRecord, ed25519.PrivateKey, error) {
	db, err := m.store.DB()
	if err != nil {
		return fedseam.KeyRecord{}, nil, err
	}
	var rec fedseam.KeyRecord
	err = db.QueryRow(`SELECT key_id, status, public_hex, created_at, rotated_at, revoked_at FROM factory_keys WHERE status = 'active' ORDER BY created_at DESC LIMIT 1`).
		Scan(&rec.KeyID, &rec.Status, &rec.PublicHex, &rec.CreatedAt, &rec.RotatedAt, &rec.RevokedAt)
	if err == sql.ErrNoRows {
		return m.createKey("svc_keys")
	}
	if err != nil {
		return fedseam.KeyRecord{}, nil, err
	}
	raw, err := m.ks.Get("fed.key." + rec.KeyID)
	if err != nil || len(raw) != ed25519.PrivateKeySize {
		return m.createKey("svc_keys")
	}
	return rec, ed25519.PrivateKey(raw), nil
}

// Rotate transitions current active key(s) to "retiring" (grace window) and generates a new "active" key (S6).
func (m *manager) Rotate(actorID string) (fedseam.KeyRecord, error) {
	db, err := m.store.DB()
	if err != nil {
		return fedseam.KeyRecord{}, err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, _ = db.Exec(`UPDATE factory_keys SET status = 'retiring', rotated_at = ? WHERE status = 'active'`, now)
	rec, _, err := m.createKey(actorID)
	if err == nil {
		_, _ = m.audit.Append(actorID, "admin", "key_rotated", rec.KeyID, nil)
	}
	return rec, err
}

// Revoke immediately transitions keyID to "revoked" and wipes its private material (S6).
func (m *manager) Revoke(keyID, actorID string) error {
	db, err := m.store.DB()
	if err != nil {
		return err
	}
	now := time.Now().UTC().Format(time.RFC3339)
	res, err := db.Exec(`UPDATE factory_keys SET status = 'revoked', revoked_at = ? WHERE key_id = ?`, now, keyID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return fmt.Errorf("key %q not found", keyID)
	}
	_ = m.ks.Delete("fed.key." + keyID)
	_, _ = m.audit.Append(actorID, "admin", "key_revoked", keyID, nil)
	return nil
}

func (m *manager) PublicKeyByID(keyID string) (ed25519.PublicKey, string, error) {
	db, err := m.store.DB()
	if err != nil {
		return nil, "", err
	}
	var pubHex, status string
	err = db.QueryRow(`SELECT public_hex, status FROM factory_keys WHERE key_id = ?`, keyID).Scan(&pubHex, &status)
	if err != nil {
		return nil, "", err
	}
	b, err := hex.DecodeString(pubHex)
	if err != nil {
		return nil, status, err
	}
	return ed25519.PublicKey(b), status, nil
}

// VerifySignature accepts BOTH active and retiring keys during grace window, and rejects revoked keys immediately (S6)!
func (m *manager) VerifySignature(keyID string, message, sig []byte) (bool, error) {
	pub, status, err := m.PublicKeyByID(keyID)
	if err != nil {
		return false, err
	}
	if status == "revoked" {
		return false, fmt.Errorf("S6: signing key %q has been revoked", keyID)
	}
	return ed25519.Verify(pub, message, sig), nil
}

func (m *manager) List() ([]fedseam.KeyRecord, error) {
	db, err := m.store.DB()
	if err != nil {
		return nil, err
	}
	rows, err := db.Query(`SELECT key_id, status, public_hex, created_at, rotated_at, revoked_at FROM factory_keys ORDER BY rowid DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []fedseam.KeyRecord
	for rows.Next() {
		var r fedseam.KeyRecord
		if rows.Scan(&r.KeyID, &r.Status, &r.PublicHex, &r.CreatedAt, &r.RotatedAt, &r.RevokedAt) == nil {
			out = append(out, r)
		}
	}
	return out, rows.Err()
}
