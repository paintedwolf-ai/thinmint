package query

import "testing"

func TestVisitsIncludeReplayAcrossRoots(t *testing.T) {
	p := compileTraceRule(t, `        exists:
          from: block.items
          as: item
          where:
            fact: [active, item]`)
	b := &Node{ID: "one", Fields: map[string]any{"items": []*Node{{ID: "item"}}}}
	roots := map[string]any{"program": &Node{Fields: map[string]any{"blocks": []*Node{b}}}}
	calls := 0
	fact := func(string, []any) Truth {
		calls++
		return True
	}
	// One candidate, one item, and one replay of that item.
	left := Visits(5)
	first, ok := p.EvalWithin("unit", roots, fact, &left)
	if !ok || len(first.Matches) != 1 || calls != 2 || left != 2 {
		t.Fatalf("first root: matched=%d calls=%d remaining=%d", len(first.Matches), calls, left)
	}
	second, ok := p.EvalWithin("unit", roots, fact, &left)
	if ok || len(second.Matches) != 0 || calls != 3 || left >= 0 {
		t.Fatalf("exhausted replay: matched=%d calls=%d remaining=%d", len(second.Matches), calls, left)
	}
	left = 3
	if exact, ok := p.EvalWithin("unit", roots, fact, &left); !ok || len(exact.Matches) != 1 || left != 0 {
		t.Fatalf("exact fit: %+v remaining=%d", exact, left)
	}
}
