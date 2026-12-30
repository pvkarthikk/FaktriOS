package graphql

import "testing"

func TestP1_19_GraphQLArgumentsAndRequiredInputs(t *testing.T) {
	base := []byte(`
type Query {
  order(id: ID!, verbose: Boolean): Order
}
input CreateOrderInput {
  amount: Int!
}
type Order {
  id: ID!
}
`)
	cand := []byte(`
type Query {
  order(id: String!, tenant: ID!): Order
}
input CreateOrderInput {
  amount: Int!
  currency: String!
}
type Order {
  id: ID!
}
`)
	rep, err := diffGQLBytes(base, cand)
	if err != nil {
		t.Fatalf("diffGQLBytes: %v", err)
	}
	if rep.Compatible {
		t.Fatalf("P1.19 expected incompatible GraphQL diff, got %+v", rep)
	}
	kinds := map[string]bool{}
	for _, ch := range rep.Breaking {
		kinds[ch.Kind] = true
	}
	for _, want := range []string{"argument_removed", "argument_type_changed", "required_argument_added", "required_input_field_added"} {
		if !kinds[want] {
			t.Fatalf("P1.19 missing breaking change %q in %+v", want, rep.Breaking)
		}
	}

	candOK := []byte(`
type Query {
  order(id: ID!, verbose: Boolean, format: String): Order
}
input CreateOrderInput {
  amount: Int!
  note: String
}
type Order {
  id: ID!
}
`)
	repOK, err := diffGQLBytes(base, candOK)
	if err != nil || !repOK.Compatible {
		t.Fatalf("expected compatible optional additions, got %+v (%v)", repOK, err)
	}
}
