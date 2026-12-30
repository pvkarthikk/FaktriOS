package handoff

import "testing"

func TestULIDAndLegacyHelpers(t *testing.T) {
	id := NewULID()
	if !IsValidULID(id) {
		t.Fatalf("NewULID() produced invalid ULID %q", id)
	}
	valid := []string{
		id,
		"01JGF9A8M3K2Q7W9X5Z1B4C6D8",
		"7ZZZZZZZZZZZZZZZZZZZZZZZZZ",
	}
	for _, v := range valid {
		if !IsValidULID(v) {
			t.Errorf("expected valid ULID: %q", v)
		}
	}
	malformed := []string{
		"",
		"ho_abc123",
		"01jgf9a8m3k2q7w9x5z1b4c6d8", // lowercase
		"01JGF9A8M3K2Q7W9X5Z1B4C6DI", // forbidden char I
		"01JGF9A8M3K2Q7W9X5Z1B4C6DL", // forbidden char L
		"01JGF9A8M3K2Q7W9X5Z1B4C6DO", // forbidden char O
		"01JGF9A8M3K2Q7W9X5Z1B4C6DU", // forbidden char U
		"01JGF9A8M3K2Q7W9X5Z1B4C6D",  // 25 chars
		"01JGF9A8M3K2Q7W9X5Z1B4C6D89", // 27 chars
		"81JGF9A8M3K2Q7W9X5Z1B4C6D8", // overflow leading 8
	}
	for _, m := range malformed {
		if IsValidULID(m) {
			t.Errorf("expected malformed ULID rejected: %q", m)
		}
	}
	if !IsLegacyHandoffID("ho_legacy123") || !IsLegacyHandoffID("ho_1_50") {
		t.Error("expected historical ho_* ids recognized as legacy")
	}
	if IsLegacyHandoffID(id) || IsLegacyHandoffID("") {
		t.Error("did not expect ULID or empty string recognized as legacy")
	}
}
