package tstypes

import "testing"

func TestP1_19_TSExportedFunctionAndConstChanges(t *testing.T) {
	base := []byte(`
export interface Client {
  timeout?: number;
}
export function createClient(url: string): Client;
export function revokeToken(id: string): Promise<void>;
export const SDK_VERSION: string;
`)
	cand := []byte(`
export interface Client {
  timeout?: number;
}
export function createClient(url: string, opts: object): Client;
`)
	rep, err := diffTSBytes(base, cand)
	if err != nil {
		t.Fatalf("diffTSBytes: %v", err)
	}
	if rep.Compatible {
		t.Fatalf("P1.19 expected incompatible TS diff, got %+v", rep)
	}
	kinds := map[string]bool{}
	for _, ch := range rep.Breaking {
		kinds[ch.Kind] = true
	}
	for _, want := range []string{"export_function_removed", "export_function_changed", "export_removed"} {
		if !kinds[want] {
			t.Fatalf("P1.19 missing breaking change %q in %+v", want, rep.Breaking)
		}
	}
}
