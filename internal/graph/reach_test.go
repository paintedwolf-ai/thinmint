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
	reach := newReach(unknowns)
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

// A test whose unknowns are settled answers as it did before, for each unknown and
// for all of them, and two tests that differ only in what was asked are the same.
func TestSettledUnknownsAnswerAsBefore(t *testing.T) {
	build := func() (*Test, []*Value) {
		x := &Test{Name: "TestA"}
		var asked []*Value
		for i := range 70 {
			input := &Value{Kind: "call", Name: "load", Unknown: i == 5}
			x.Unknowns = append(x.Unknowns, &Unknown{Extent: CallExtent, Reach: []*Value{input}})
			asked = append(asked, &Value{Kind: "call", Name: "use", Deps: []*Value{input}}, &Value{Kind: "call", Name: "free"})
		}
		x.Values = asked
		return x, asked
	}
	plain, asked := build()
	settled, same := build()
	Settle(settled.Unknowns)
	for i, v := range asked {
		reached, uncertain := plain.ReachedState(v)
		if is, perhaps := settled.ReachedState(same[i]); is != reached || perhaps != uncertain {
			t.Fatalf("value %d: %v %v, want %v %v", i, is, perhaps, reached, uncertain)
		}
		for j, u := range plain.Unknowns {
			reached, uncertain, bounded := u.ReachesDetail(v)
			if is, perhaps, ends := settled.Unknowns[j].ReachesDetail(same[i]); is != reached || perhaps != uncertain || ends != bounded {
				t.Fatalf("unknown %d, value %d: %v %v %v, want %v %v %v", j, i, is, perhaps, ends, reached, uncertain, bounded)
			}
		}
	}
	if !SameFacts(plain, settled) {
		t.Error("asking changed the facts of the test")
	}
	settled.Unknowns = settled.Unknowns[:1]
	if reached, _ := settled.ReachedState(same[2]); reached {
		t.Error("an unknown that the test no longer has still counts")
	}
}
