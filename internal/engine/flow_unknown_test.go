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
	unknownMid := &graph.Value{Kind: "ident", Name: "u", Unknown: true}
	afterUnknown := &graph.Value{Kind: "op", Name: "+", Raw: "u + 1", Deps: []*graph.Value{unknownMid}}

	uCall := &graph.Unknown{Reason: "unmodeled call", Extent: graph.CallExtent, Reach: []*graph.Value{v1}}
	uConstruct := &graph.Unknown{Reason: "dynamic loop", Extent: graph.ConstructExtent}
	uDecl := &graph.Unknown{Reason: "parse error", Extent: graph.DeclarationExtent}
	test := &graph.Test{
		Name:     "test_flow",
		Lang:     "py",
		Values:   []*graph.Value{v1, v2, v3, unrelated, unknownMid, afterUnknown},
		Flows:    []*graph.FlowEdge{{From: v1, To: v2, Kind: "def_use"}, {From: v2, To: v3, Kind: "def_use"}},
		Unknowns: []*graph.Unknown{uCall, uConstruct, uDecl},
	}

	a := newArena()
	tn := a.wrap(test)
	if len(tn.Fields["flows"].([]*node)) != 2 {
		t.Fatalf("expected 2 flow nodes on Test, got %d", len(tn.Fields["flows"].([]*node)))
	}
	if len(tn.Fields["unknowns"].([]*node)) != 3 {
		t.Fatalf("expected 3 unknown nodes on Test, got %d", len(tn.Fields["unknowns"].([]*node)))
	}

	// flows_to transitive closure: positive, negative, and unknown intermediate.
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(v3)}); got != query.True {
		t.Fatalf("expected flows_to(v1, v3) == True, got %s", got)
	}
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(unrelated)}); got != query.False {
		t.Fatalf("expected flows_to(v1, unrelated) == False, got %s", got)
	}
	if got := a.fact("flows_to", []any{a.wrap(v1), a.wrap(afterUnknown)}); got != query.Unknown {
		t.Fatalf("expected flows_to(v1, afterUnknown) == Unknown, got %s", got)
	}

	// flows_to bound exhaustion (>4096 nodes) must return Unknown, not False.
	head := &graph.Value{Kind: "ident", Name: "n0"}
	cur := head
	for i := 0; i < 4100; i++ {
		cur = &graph.Value{Kind: "op", Name: "+", Deps: []*graph.Value{cur}}
	}
	if got := a.fact("flows_to", []any{a.wrap(head), a.wrap(cur)}); got != query.Unknown {
		t.Fatalf("expected flows_to over 4100-node chain == Unknown, got %s", got)
	}

	// flow_kind on FlowEdge.
	fe := tn.Fields["flows"].([]*node)[0]
	if got := a.fact("flow_kind", []any{fe, "def_use"}); got != query.True {
		t.Fatalf("expected flow_kind(fe, def_use) == True, got %s", got)
	}
	if got := a.fact("flow_kind", []any{fe, "arg_param"}); got != query.False {
		t.Fatalf("expected flow_kind(fe, arg_param) == False, got %s", got)
	}

	// Unknown extent and reach: direct, transitive, unrelated, unknown intermediate, and wide extents.
	unodes := tn.Fields["unknowns"].([]*node)
	unCall, unConstruct, unDecl := unodes[0], unodes[1], unodes[2]
	if got := a.fact("unknown_extent", []any{unCall, "call"}); got != query.True {
		t.Fatalf("expected unknown_extent(uCall, call) == True, got %s", got)
	}
	if got := a.fact("unknown_extent", []any{unConstruct, "construct"}); got != query.True {
		t.Fatalf("expected unknown_extent(uConstruct, construct) == True, got %s", got)
	}
	if got := a.fact("unknown_extent", []any{unDecl, "declaration"}); got != query.True {
		t.Fatalf("expected unknown_extent(uDecl, declaration) == True, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unCall, a.wrap(v3)}); got != query.True {
		t.Fatalf("expected unknown_reaches(uCall, v3) == True, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unCall, a.wrap(unrelated)}); got != query.False {
		t.Fatalf("expected unknown_reaches(uCall, unrelated) == False, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unCall, a.wrap(afterUnknown)}); got != query.Unknown {
		t.Fatalf("expected unknown_reaches(uCall, afterUnknown) == Unknown, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unConstruct, a.wrap(unrelated)}); got != query.Unknown {
		t.Fatalf("expected unknown_reaches(uConstruct, unrelated) == Unknown, got %s", got)
	}
	if got := a.fact("unknown_reaches", []any{unDecl, a.wrap(unrelated)}); got != query.Unknown {
		t.Fatalf("expected unknown_reaches(uDecl, unrelated) == Unknown, got %s", got)
	}
}

func TestFlowAndUnknownFactsClassifiedAndDocumented(t *testing.T) {
	r := Registry()
	if err := ValidateRegistryClasses(r); err != nil {
		t.Fatalf("ValidateRegistryClasses failed: %v", err)
	}
	for _, name := range []string{"flow_kind", "flows_to", "unknown_extent", "unknown_reaches"} {
		meta, ok := r.FactDocs[name]
		if !ok {
			t.Fatalf("missing FactDocs for %q", name)
		}
		if meta.Class != FactClassPrimitive {
			t.Fatalf("fact %q class = %q, want %q", name, meta.Class, FactClassPrimitive)
		}
		if meta.Description == "" || meta.UnknownWhen == "" || len(meta.Surfaces) == 0 {
			t.Fatalf("fact %q missing WB06 metadata: %+v", name, meta)
		}
	}
}
