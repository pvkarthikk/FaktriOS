// Package attestcloudevents registers the cloudevents-1.0 formatter onto attest.exporter (G9, AC-7.13).
package attestcloudevents

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"github.com/pvkarthikk/FaktriOS/internal/cordis"
	attseam "github.com/pvkarthikk/FaktriOS/internal/seams/attest"
	fedseam "github.com/pvkarthikk/FaktriOS/internal/seams/federation"
	hoseam "github.com/pvkarthikk/FaktriOS/internal/seams/handoff"
)

// Plugin mounts cloudevents-1.0 onto attest.exporter; unloading removes ONLY cloudevents-1.0 (AC-7.13).
var Plugin cordis.Plugin = plugin{}

type plugin struct{}

func (plugin) Name() string { return "attest/cloudevents" }
func (plugin) Inject() []cordis.Dependency {
	return []cordis.Dependency{
		cordis.Require(attseam.ServiceKey),
		cordis.Require(fedseam.KeysKey),
	}
}

func (plugin) Apply(ctx *cordis.Context, _ any) error {
	exp, _ := cordis.MustUse[attseam.Exporter](ctx, attseam.ServiceKey)
	km, _ := cordis.MustUse[fedseam.KeyManager](ctx, fedseam.KeysKey)
	ctx.Effect(exp.RegisterFormat(&ceFormatter{keys: km}))
	return nil
}

type cloudEvent struct {
	SpecVersion     string         `json:"specversion"`
	ID              string         `json:"id"`
	Source          string         `json:"source"`
	Type            string         `json:"type"`
	Time            string         `json:"time"`
	DataContentType string         `json:"datacontenttype"`
	Data            map[string]any `json:"data"`
	FaktriKeyID     string         `json:"faktrikeyid,omitempty"`
	FaktriSig       string         `json:"faktrisig,omitempty"`
}

type ceFormatter struct{ keys fedseam.KeyManager }

func (*ceFormatter) Format() string { return "cloudevents-1.0" }

func (f *ceFormatter) Export(env hoseam.Envelope) ([]byte, error) {
	ce := cloudEvent{
		SpecVersion:     "1.0",
		ID:              env.HandoffID,
		Source:          fmt.Sprintf("urn:faktrios:%s:%s", env.Source.FactoryID, env.Source.BayID),
		Type:            "dev.faktrios.handoff." + env.Event,
		Time:            env.Source.EmittedAt,
		DataContentType: "application/json",
		Data:            env.Payload,
	}
	canon, err := hoseam.CanonicalJSON(ce)
	if err != nil {
		return nil, err
	}
	kr, priv, err := f.keys.ActiveKey()
	if err != nil {
		return nil, err
	}
	ce.FaktriKeyID = kr.KeyID
	ce.FaktriSig = base64.RawURLEncoding.EncodeToString(ed25519.Sign(priv, canon))
	return json.MarshalIndent(ce, "", "  ")
}

func (f *ceFormatter) Verify(doc []byte) (bool, string, error) {
	var ce cloudEvent
	if err := json.Unmarshal(doc, &ce); err != nil {
		return false, "invalid CloudEvents json", err
	}
	if ce.SpecVersion != "1.0" || ce.FaktriKeyID == "" || ce.FaktriSig == "" {
		return false, "missing CloudEvents 1.0 signature metadata", nil
	}
	sigBytes, err := base64.RawURLEncoding.DecodeString(ce.FaktriSig)
	if err != nil {
		return false, "invalid signature encoding", err
	}
	keyID := ce.FaktriKeyID
	ce.FaktriKeyID = ""
	ce.FaktriSig = ""
	canon, err := hoseam.CanonicalJSON(ce)
	if err != nil {
		return false, "canonicalize failed", err
	}
	ok, err := f.keys.VerifySignature(keyID, canon, sigBytes)
	if err != nil || !ok {
		return false, "CloudEvents signature verification failed (tampered)", nil
	}
	return true, "valid cloudevents-1.0 attestation", nil
}
