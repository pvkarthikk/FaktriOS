package protobuf

import "testing"

func TestP1_19_ProtobufCardinalityChanges(t *testing.T) {
	base := []byte(`
syntax = "proto3";
message Order {
  string id = 1;
  repeated string tags = 2;
}
`)
	candBreak := []byte(`
syntax = "proto3";
message Order {
  optional string id = 1;
  string tags = 2;
}
`)
	rep, err := diffProtoBytes(base, candBreak)
	if err != nil {
		t.Fatalf("diffProtoBytes: %v", err)
	}
	if rep.Compatible || len(rep.Breaking) < 2 {
		t.Fatalf("P1.19 expected breaking cardinality changes, got %+v", rep)
	}
	found := 0
	for _, ch := range rep.Breaking {
		if ch.Kind == "field_cardinality_changed" {
			found++
		}
	}
	if found != 2 {
		t.Fatalf("P1.19 expected 2 field_cardinality_changed findings, got %+v", rep.Breaking)
	}

	candAdd := []byte(`
syntax = "proto3";
message Order {
  string id = 1;
  repeated string tags = 2;
  string note = 3;
}
`)
	repAdd, err := diffProtoBytes(base, candAdd)
	if err != nil || !repAdd.Compatible || len(repAdd.Additive) != 1 {
		t.Fatalf("expected compatible additive change, got %+v (%v)", repAdd, err)
	}
}
