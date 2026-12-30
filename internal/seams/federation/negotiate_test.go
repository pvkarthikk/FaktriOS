package federation

import (
	"errors"
	"testing"
)

func TestNegotiateHello(t *testing.T) {
	// Highest numeric shared version wins (faktri.fed/10 > faktri.fed/2 > faktri.fed/1).
	local := Hello{
		FactoryID:        "a",
		ProtocolVersions: []string{"faktri.fed/1", "faktri.fed/2", "faktri.fed/10"},
		EnvelopeVersions: []string{"faktri.handoff/v1", "faktri.handoff/v2"},
		ReceiptVersions:  []string{"faktri.receipt/v1"},
		Capabilities:     []string{"handoff", "chat", "pause"},
	}
	remote := Hello{
		FactoryID:        "b",
		ProtocolVersions: []string{"faktri.fed/1", "faktri.fed/10", "faktri.fed/99"},
		EnvelopeVersions: []string{"faktri.handoff/v1"},
		ReceiptVersions:  []string{"faktri.receipt/v1"},
		Capabilities:     []string{"handoff", "pause", "unknown"},
	}
	ack, err := NegotiateHello(local, remote)
	if err != nil {
		t.Fatalf("NegotiateHello unexpected err: %v", err)
	}
	if ack.ProtocolVersion != "faktri.fed/10" {
		t.Fatalf("want faktri.fed/10, got %q", ack.ProtocolVersion)
	}
	if ack.EnvelopeVersion != "faktri.handoff/v1" || ack.ReceiptVersion != "faktri.receipt/v1" {
		t.Fatalf("unexpected envelope/receipt negotiated: %+v", ack)
	}
	if len(ack.Capabilities) != 2 || ack.Capabilities[0] != "handoff" || ack.Capabilities[1] != "pause" {
		t.Fatalf("unexpected capabilities: %v", ack.Capabilities)
	}

	// Prefix trap: faktri.fed/1 must NOT match faktri.fed/10.
	_, err = NegotiateHello(
		Hello{ProtocolVersions: []string{"faktri.fed/1"}},
		Hello{ProtocolVersions: []string{"faktri.fed/10"}},
	)
	if !errors.Is(err, ErrIncompatibleProtocol) {
		t.Fatalf("expected ErrIncompatibleProtocol for 1 vs 10, got %v", err)
	}
}
