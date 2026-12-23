package graph

import "testing"

// Many unknowns asked at once answer as each does alone: what one of them reaches
// says nothing about another, also past the 64th.
func TestReachKeepsUnknownsApart(t *testing.T) {
	var unknowns []*Unknown
	var results []*Value
	for i := range 130 {
		input := &Value{Kind: "call", Name: "load"}
		extent := CallExtent
		if i%7 == 3 {
			extent = ConstructExtent
		}
		unknowns = append(unknowns, &Unknown{Extent: extent, Reach: []*Value{input}})
		results = append(results, &Value{Kind: "call", Name: "use", Deps: []*Value{input, {Kind: "text", Raw: "'a'"}}})
	}
	unknowns[70].Reach[0].Unknown = true
	open := &Value{Kind: "call", Name: "open", Unknown: true}
	reach := NewReach(unknowns)
	for i, u := range unknowns {
		for j, v := range append(results, open) {
			reached, uncertain, bounded := reach.At(v).Of(i)
			calls := u.Extent == CallExtent
			wantReached := calls && i == j
			wantUncertain := calls && !wantReached && (i == 70 || j == 70 || v == open)
			if reached != wantReached || uncertain != wantUncertain || bounded {
				t.Fatalf("unknown %d, value %d: %v %v %v, want %v %v false", i, j, reached, uncertain, bounded, wantReached, wantUncertain)
			}
		}
	}
	long := &Value{Kind: "call"}
	for range maxReach {
		long = &Value{Kind: "call", Deps: []*Value{long}}
	}
	if reached, uncertain, bounded := reach.At(long).Of(0); reached || !uncertain || !bounded {
		t.Fatalf("a walk that ends at the bound: %v %v %v", reached, uncertain, bounded)
	}
}
