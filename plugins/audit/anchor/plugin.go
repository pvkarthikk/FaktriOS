// Package auditanchor implements R15 external audit checkpoint export & anchor verification.
package auditanchor

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	auditseam "github.com/pvkarthikk/FaktriOS/internal/seams/audit"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
	storeseam "github.com/pvkarthikk/FaktriOS/internal/seams/store"
)

// ServiceKey names the external audit anchor exporter & verifier inside a Cordis Context.
const ServiceKey cordis.ServiceKey = "audit.anchor"

// Anchor represents an externally stored Ed25519-signed audit chain head checkpoint (R15).
type Anchor struct {
	Seq       int64  `json:"seq"`
	EventHash string `json:"event_hash"`
	KeyID     string `json:"key_id"`
	Signature string `json:"signature"`
	CreatedAt string `json:"created_at"`
}

// Service exports audit checkpoints externally and verifies local SQLite audit logs against them (R15).
type Service interface {
	ExportAnchor(outPath string) (Anchor, error)
	VerifyAgainstAnchor(anchorPath string) (valid bool, reason string, err error)
}

// Plugin provides audit.anchor.
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "audit/anchor" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(storeseam.ServiceKey),
		cordis.Require(auditseam.ServiceKey),
		cordis.Require(fedseam.KeysKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	st, _ := cordis.MustUse[storeseam.Store](ctx, storeseam.ServiceKey)
	aud, _ := cordis.MustUse[auditseam.Service](ctx, auditseam.ServiceKey)
	km, _ := cordis.MustUse[fedseam.KeyManager](ctx, fedseam.KeysKey)
	_, err := ctx.Provide(ServiceKey, &svc{store: st, audit: aud, keys: km})
	return err
}

type svc struct {
	store storeseam.Store
	audit auditseam.Service
	keys  fedseam.KeyManager
}

func (s *svc) ExportAnchor(outPath string) (Anchor, error) {
	cp, err := s.audit.CreateCheckpoint()
	if err != nil {
		return Anchor{}, err
	}
	kr, priv, err := s.keys.ActiveKey()
	if err != nil {
		return Anchor{}, err
	}
	a := Anchor{
		Seq:       cp.Seq,
		EventHash: cp.EventHash,
		KeyID:     kr.KeyID,
		CreatedAt: cp.CreatedAt,
	}
	canon, _ := hoseam.CanonicalJSON(a)
	a.Signature = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, canon))
	b, _ := json.MarshalIndent(a, "", "  ")
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return Anchor{}, err
	}
	return a, os.WriteFile(outPath, b, 0o600)
}

// VerifyAgainstAnchor verifies BOTH the external anchor's signature AND that local audit_events[seq].hash matches!
// Catches a local attacker who rewrote and re-signed the local SQLite audit chain (R15, AC-7.5).
func (s *svc) VerifyAgainstAnchor(anchorPath string) (bool, string, error) {
	raw, err := os.ReadFile(anchorPath)
	if err != nil {
		return false, "cannot read anchor file", err
	}
	var a Anchor
	if err := json.Unmarshal(raw, &a); err != nil {
		return false, "invalid anchor json", err
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(a.Signature)
	if err != nil {
		return false, "invalid anchor signature", err
	}
	unsigned := a
	unsigned.Signature = ""
	canon, _ := hoseam.CanonicalJSON(unsigned)
	ok, err := s.keys.VerifySignature(a.KeyID, canon, sigBytes)
	if err != nil || !ok {
		return false, "external anchor Ed25519 signature invalid", nil
	}

	// Verify local chain integrity AND compare hash at anchored seq!
	vr, err := s.audit.Verify()
	if err != nil || !vr.Valid {
		return false, fmt.Sprintf("local audit chain invalid at seq %d", vr.BrokenSeq), nil
	}
	db, err := s.store.DB()
	if err != nil {
		return false, "db error", err
	}
	var localHash string
	if err := db.QueryRow(`SELECT hash FROM audit_events WHERE seq = ?`, a.Seq).Scan(&localHash); err != nil {
		return false, fmt.Sprintf("R15: anchored seq %d missing from local audit log (truncated/rewritten)", a.Seq), nil
	}
	if localHash != a.EventHash {
		return false, fmt.Sprintf("R15: local audit chain rewritten! seq %d hash %s != external anchor %s", a.Seq, localHash, a.EventHash), nil
	}
	return true, fmt.Sprintf("local audit chain matches external anchor at seq %d", a.Seq), nil
}
