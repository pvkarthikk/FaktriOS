// Package attestintoto provides attest.exporter and registers the in-toto-slsa-v1 DSSE formatter (G9, AC-7.4).
package attestintoto

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"sort"
	"sync"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	attseam "github.com/pvkarthikk/FaktriOS/internal/seams/attest"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
)

// Plugin provides attest.exporter and registers in-toto-slsa-v1 (DSSE).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "attest/intoto" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(hoseam.ServiceKey),
		cordis.Require(fedseam.KeysKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	hb, _ := cordis.MustUse[hoseam.Bus](ctx, hoseam.ServiceKey)
	km, _ := cordis.MustUse[fedseam.KeyManager](ctx, fedseam.KeysKey)

	exp := &exporter{
		handoffs:   hb,
		formatters: map[string]attseam.Formatter{},
	}
	if _, err := ctx.Provide(attseam.ServiceKey, exp); err != nil {
		return err
	}
	ctx.Effect(exp.RegisterFormat(&inTotoFormatter{keys: km}))
	return nil
}

type exporter struct {
	handoffs   hoseam.Bus
	mu         sync.RWMutex
	formatters map[string]attseam.Formatter
}

func (e *exporter) RegisterFormat(f attseam.Formatter) cordis.Disposer {
	k := f.Format()
	e.mu.Lock()
	e.formatters[k] = f
	e.mu.Unlock()
	var once sync.Once
	return func() {
		once.Do(func() {
			e.mu.Lock()
			delete(e.formatters, k)
			e.mu.Unlock()
		})
	}
}

func (e *exporter) Formats() []string {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]string, 0, len(e.formatters))
	for k := range e.formatters {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (e *exporter) Export(format, handoffID string) ([]byte, error) {
	e.mu.RLock()
	f, ok := e.formatters[format]
	e.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("unknown attestation format %q", format)
	}
	env, err := e.handoffs.Get(handoffID)
	if err != nil || env == nil {
		return nil, fmt.Errorf("handoff %q not found", handoffID)
	}
	return f.Export(*env)
}

func (e *exporter) Verify(format string, doc []byte) (bool, string, error) {
	e.mu.RLock()
	f, ok := e.formatters[format]
	e.mu.RUnlock()
	if !ok {
		return false, "unknown format", fmt.Errorf("unknown attestation format %q", format)
	}
	return f.Verify(doc)
}

type dsseEnvelope struct {
	PayloadType string `json:"payloadType"`
	Payload     string `json:"payload"` // base64
	Signatures  []struct {
		KeyID string `json:"keyid"`
		Sig   string `json:"sig"` // base64
	} `json:"signatures"`
}

type inTotoFormatter struct{ keys fedseam.KeyManager }

func (*inTotoFormatter) Format() string { return "in-toto-slsa-v1" }

func (f *inTotoFormatter) Export(env hoseam.Envelope) ([]byte, error) {
	stmt := map[string]any{
		"_type":         "https://in-toto.io/Statement/v1",
		"predicateType": "https://slsa.dev/provenance/v1",
		"subject": []map[string]any{{
			"name":   fmt.Sprintf("%s/%s:%s", env.Source.FactoryID, env.Source.BayID, env.HandoffID),
			"digest": map[string]string{"sha256": env.Contract.PayloadSHA256},
		}},
		"predicate": map[string]any{
			"buildDefinition": map[string]any{"buildType": "https://faktrios.dev/handoff/v1", "externalParameters": env.Source},
			"runDetails":      map[string]any{"builder": map[string]string{"id": "https://faktrios.dev/daemon"}, "metadata": map[string]string{"invocationId": env.Source.RunID}},
		},
	}
	stmtBytes, err := hoseam.CanonicalJSON(stmt)
	if err != nil {
		return nil, err
	}
	kr, priv, err := f.keys.ActiveKey()
	if err != nil {
		return nil, err
	}
	pae := fmt.Sprintf("DSSEv1 %d %s %d ", len("application/vnd.in-toto+json"), "application/vnd.in-toto+json", len(stmtBytes)) + string(stmtBytes)
	sig := ed25519.Sign(priv, []byte(pae))

	dsse := dsseEnvelope{
		PayloadType: "application/vnd.in-toto+json",
		Payload:     base64.StdEncoding.EncodeToString(stmtBytes),
	}
	dsse.Signatures = append(dsse.Signatures, struct {
		KeyID string `json:"keyid"`
		Sig   string `json:"sig"`
	}{
		KeyID: kr.KeyID,
		Sig:   base64.StdEncoding.EncodeToString(sig),
	})
	return json.MarshalIndent(dsse, "", "  ")
}

func (f *inTotoFormatter) Verify(doc []byte) (bool, string, error) {
	var dsse dsseEnvelope
	if err := json.Unmarshal(doc, &dsse); err != nil {
		return false, "invalid DSSE json", err
	}
	if len(dsse.Signatures) == 0 {
		return false, "missing DSSE signature", nil
	}
	stmtBytes, err := base64.StdEncoding.DecodeString(dsse.Payload)
	if err != nil {
		return false, "invalid base64 payload", err
	}
	pae := fmt.Sprintf("DSSEv1 %d %s %d ", len(dsse.PayloadType), dsse.PayloadType, len(stmtBytes)) + string(stmtBytes)
	s := dsse.Signatures[0]
	sigBytes, err := base64.StdEncoding.DecodeString(s.Sig)
	if err != nil {
		return false, "invalid signature encoding", err
	}
	ok, err := f.keys.VerifySignature(s.KeyID, []byte(pae), sigBytes)
	if err != nil || !ok {
		return false, "DSSE Ed25519 signature verification failed (tampered or revoked key)", nil
	}
	return true, "valid in-toto-slsa-v1 DSSE attestation", nil
}
