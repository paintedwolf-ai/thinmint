package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestFlowEdgesAndUnknownEntities(t *testing.T) {
	v1 := &graph.Value{Kind: "call", Name: "f", Raw: "f(1)"}
	v2 := &graph.Value{Kind: "op", Name: "+", Raw: "x + 1", Deps: []*graph.Value{v1}}
	v3 := &graph.Value{Kind: "op", Name: "*", Raw: "y * 2", Deps: []*graph.Value{v2}}
	unrelated := &graph.Value{Kind: "number", Raw: "42"}

	uCall := &graph.Unknown{Reason: "unmodeled call", Extent: graph.CallExtent, Reach: []*graph.Value{v1}}
	test := &graph.Test{
		Name:     "test_flow",
		Lang:     "py",
		Values:   []*graph.Value{v1, v2, v3, unrelated},
		Flows:    []*graph.FlowEdge{{From: v1, To: v2, Kind: "def_use"}, {From: v2, To: v3, Kind: "def_use"}},
		Unknowns: []*graph.Unknown{uCall},
	}

	a := newArena()
	tn := a.wrap(test)
	if len(tn.Fields["flows"].([]*node)) != 2 {
		t.Fatalf("expected 2 flow nodes on Test, got %d", len(tn.Fields["flows"].([]*node)))
	}
	if len(tn.Fields["unknowns"].([]*node)) != 1 {
		t.Fatalf("expected 1 unknown node on Test, got %d", len(tn.Fields["unknowns"].([]*node)))
	}

	// flows_to transitive closure: v1 -> v2 -> v3
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(v3)}); got != query.True {
		t.Fatalf("expected flows_to(v1, v3) == True, got %s", got)
	}
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(unrelated)}); got != query.False {
		t.Fatalf("expected flows_to(v1, unrelated) == False, got %s", got)
	}

	// flow_kind on FlowEdge
	fe := tn.Fields["flows"].([]*node)[0]
	if got := a.fact("flow_kind", []any{fe, "def_use"}); got != query.True {
		t.Fatalf("expected flow_kind(fe, def_use) == True, got %s", got)
	}

	// Unknown extent and reach
	un := tn.Fields["unknowns"].([]*node)[0]
	if got := a.fact("unknown_extent", []any{un, "call"}); got != query.True {
		t.Fatalf("expected unknown_extent(un, call) == True, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{un, a.wrap(v3)}); got != query.True {
		t.Fatalf("expected unknown_reaches(un, v3) == True, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{un, a.wrap(unrelated)}); got != query.False {
		t.Fatalf("expected unknown_reaches(un, unrelated) == False, got %s", got)
	}
}
