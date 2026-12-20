package query

import (
	"fmt"
	"strings"
	"testing"
)

var traceToy = Registry{
	Fields: map[string]map[string]string{
		"Program": {"blocks": "[]Block"},
		"Block":   {"items": "[]Item", "primary": "Item", "limit": "Count"},
		"Item":    {},
	},
	Scopes: map[string]map[string]string{"unit": {"program": "Program"}},
	Facts: map[string][]string{
		"flag_a": {"Block"},
		"flag_b": {"Block"},
		"active": {"Item"},
		"has":    {"Item"},
	},
	Witnesses: map[string][]string{"trace": {"Block"}},
}

func compileTraceRule(t *testing.T, where string) *Plan {
	t.Helper()
	src := Source{
		Name: "trace.yaml",
		Data: []byte(`schema: thinmint.rules/v1
rules:
  - id: R1
    title: Trace test rule
    scope: unit
    severity: low
    claim: cannot_fail
    risk: Test risk.
    advice: Test advice.
    witness: trace
    select:
      from: program.blocks
      as: block
      where:
` + where + "\n"),
	}
	p, err := Compile([]Source{src}, traceToy)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestTraceRuleNotFalseIsNotDecisive(t *testing.T) {
	// not(flag_a) succeeds when flag_a is false; decisive cause must be flag_b=false,
	// never flag_a or not.
	p := compileTraceRule(t, `        all:
          - not:
              fact: [flag_a, block]
          - fact: [flag_b, block]`)
	b := &Node{Type: "Block", ID: "b1", Fields: map[string]any{}}
	roots := map[string]any{"program": &Node{Type: "Program", ID: "p1", Fields: map[string]any{"blocks": []*Node{b}}}}

	t.Run("not(false) succeeds and second clause fails", func(t *testing.T) {
		res, err := p.TraceRule("R1", "unit", roots, func(name string, _ []any) Truth {
			if name == "flag_a" {
				return False
			}
			return False
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Bindings) != 1 {
			t.Fatalf("expected 1 binding, got %d", len(res.Bindings))
		}
		got := res.Bindings[0]
		if got.Truth != False {
			t.Fatalf("expected False, got %s", got.Truth)
		}
		if got.Decisive == nil || got.Decisive.Op != "flag_b" || got.Decisive.Truth != False {
			t.Fatalf("expected decisive flag_b=false, got %+v (steps=%+v)", got.Decisive, got.Steps)
		}
	})

	t.Run("not(true) fails at negation", func(t *testing.T) {
		res, err := p.TraceRule("R1", "unit", roots, func(name string, _ []any) Truth {
			return True
		})
		if err != nil {
			t.Fatal(err)
		}
		got := res.Bindings[0]
		if got.Truth != False {
			t.Fatalf("expected False, got %s", got.Truth)
		}
		if got.Decisive == nil || got.Decisive.Op != "not" || got.Decisive.Truth != False {
			t.Fatalf("expected decisive not=false, got %+v", got.Decisive)
		}
	})

	t.Run("not(unknown) surfaces inner unknown", func(t *testing.T) {
		res, err := p.TraceRule("R1", "unit", roots, func(name string, _ []any) Truth {
			if name == "flag_a" {
				return Unknown
			}
			return True
		})
		if err != nil {
			t.Fatal(err)
		}
		got := res.Bindings[0]
		if got.Truth != Unknown {
			t.Fatalf("expected Unknown, got %s", got.Truth)
		}
		if got.Decisive == nil || got.Decisive.Op != "flag_a" || got.Decisive.Truth != Unknown {
			t.Fatalf("expected decisive flag_a=unknown, got %+v", got.Decisive)
		}
	})
}

func TestTraceRuleUnknownDisjunctionSkipsFalseSibling(t *testing.T) {
	p := compileTraceRule(t, `        any:
          - fact: [flag_a, block]
          - fact: [flag_b, block]`)
	b := &Node{Type: "Block", ID: "b1", Fields: map[string]any{}}
	roots := map[string]any{"program": &Node{Type: "Program", ID: "p1", Fields: map[string]any{"blocks": []*Node{b}}}}

	res, err := p.TraceRule("R1", "unit", roots, func(name string, _ []any) Truth {
		if name == "flag_a" {
			return False
		}
		return Unknown
	})
	if err != nil {
		t.Fatal(err)
	}
	got := res.Bindings[0]
	if got.Truth != Unknown {
		t.Fatalf("expected Unknown, got %s", got.Truth)
	}
	if got.Decisive == nil || got.Decisive.Op != "flag_b" || got.Decisive.Truth != Unknown {
		t.Fatalf("expected decisive flag_b=unknown (not false sibling flag_a), got %+v", got.Decisive)
	}
}

func TestTraceRuleMissingReference(t *testing.T) {
	t.Run("missing node field in fact", func(t *testing.T) {
		p := compileTraceRule(t, `        fact: [has, block.primary]`)
		b := &Node{Type: "Block", ID: "b1", Fields: map[string]any{}}
		roots := map[string]any{"program": &Node{Type: "Program", ID: "p1", Fields: map[string]any{"blocks": []*Node{b}}}}

		res, err := p.TraceRule("R1", "unit", roots, func(string, []any) Truth { return True })
		if err != nil {
			t.Fatal(err)
		}
		got := res.Bindings[0]
		if got.Truth != Unknown {
			t.Fatalf("expected Unknown, got %s", got.Truth)
		}
		if got.Decisive == nil || got.Decisive.Op != "ref" || got.Decisive.Truth != Unknown || got.Decisive.Span.Line == 0 {
			t.Fatalf("expected decisive ref=unknown with source span, got %+v", got.Decisive)
		}
	})

	t.Run("missing collection field in quantifier", func(t *testing.T) {
		p := compileTraceRule(t, `        exists:
          from: block.items
          as: item
          where:
            fact: [active, item]`)
		b := &Node{Type: "Block", ID: "b1", Fields: map[string]any{}}
		roots := map[string]any{"program": &Node{Type: "Program", ID: "p1", Fields: map[string]any{"blocks": []*Node{b}}}}

		res, err := p.TraceRule("R1", "unit", roots, func(string, []any) Truth { return True })
		if err != nil {
			t.Fatal(err)
		}
		got := res.Bindings[0]
		if got.Truth != Unknown {
			t.Fatalf("expected Unknown, got %s", got.Truth)
		}
		if got.Decisive == nil || got.Decisive.Op != "ref" || got.Decisive.Truth != Unknown || got.Decisive.Span.Line == 0 {
			t.Fatalf("expected decisive ref=unknown with source span, got %+v", got.Decisive)
		}
	})
}

func TestTraceRuleSharedBudgetMatchesEval(t *testing.T) {
	p := compileTraceRule(t, `        exists:
          from: block.items
          as: item
          where:
            fact: [active, item]`)
	// 20 candidate blocks, each with 600 items (12,000 total > maxVisits=10,000),
	// whereas a single candidate alone only needs ~600 visits.
	blocks := make([]*Node, 20)
	for i := range blocks {
		items := make([]*Node, 600)
		for j := range items {
			items[j] = &Node{Type: "Item", ID: fmt.Sprintf("b%d_i%d", i, j)}
		}
		blocks[i] = &Node{Type: "Block", ID: fmt.Sprintf("b%d", i), Fields: map[string]any{"items": items}}
	}
	roots := map[string]any{"program": &Node{Type: "Program", ID: "p1", Fields: map[string]any{"blocks": blocks}}}
	factFn := func(string, []any) Truth { return False }

	evalRes := p.Eval("unit", roots, factFn)
	evalExhausted := false
	for _, d := range evalRes.Diagnostics {
		if strings.Contains(d, "tuple budget exhausted") {
			evalExhausted = true
		}
	}
	if !evalExhausted {
		t.Fatalf("expected Eval to exhaust shared rule budget, diagnostics=%v", evalRes.Diagnostics)
	}

	traceRes, err := p.TraceRule("R1", "unit", roots, factFn)
	if err != nil {
		t.Fatal(err)
	}
	if !traceRes.BudgetExhausted {
		t.Fatalf("expected TraceRule to exhaust shared rule budget just like Eval, got %+v", traceRes)
	}
	if len(traceRes.Bindings) == 0 || len(traceRes.Bindings) >= len(blocks) {
		t.Fatalf("expected shared budget to stop mid-candidates, got %d of %d bindings", len(traceRes.Bindings), len(blocks))
	}
	last := traceRes.Bindings[len(traceRes.Bindings)-1]
	if !last.BudgetExhausted || last.ProofTruncated {
		t.Fatalf("expected last binding BudgetExhausted=true ProofTruncated=false, got %+v", last)
	}
	if last.Truth != Unknown || last.Decisive == nil || last.Decisive.Op != "budget" {
		t.Fatalf("expected decisive budget=unknown on exhausted binding, got %+v", last)
	}
}

func TestTraceRuleProofTruncationDistinctFromBudget(t *testing.T) {
	p := compileTraceRule(t, `        exists:
          from: block.items
          as: item
          where:
            fact: [active, item]`)
	// 1 candidate with 300 items: ~300 visits (well below maxVisits=10,000),
	// but > maxSteps=256 proof steps.
	items := make([]*Node, 300)
	for j := range items {
		items[j] = &Node{Type: "Item", ID: fmt.Sprintf("i%d", j)}
	}
	b := &Node{Type: "Block", ID: "b1", Fields: map[string]any{"items": items}}
	roots := map[string]any{"program": &Node{Type: "Program", ID: "p1", Fields: map[string]any{"blocks": []*Node{b}}}}

	traceRes, err := p.TraceRule("R1", "unit", roots, func(string, []any) Truth { return False })
	if err != nil {
		t.Fatal(err)
	}
	if traceRes.BudgetExhausted {
		t.Fatalf("did not expect evaluation budget exhaustion on 300 items")
	}
	if len(traceRes.Bindings) != 1 {
		t.Fatalf("expected 1 binding, got %d", len(traceRes.Bindings))
	}
	got := traceRes.Bindings[0]
	if got.Truth != False {
		t.Fatalf("expected False, got %s", got.Truth)
	}
	if !got.ProofTruncated {
		t.Fatalf("expected ProofTruncated=true when > maxSteps proof steps recorded")
	}
	if got.BudgetExhausted {
		t.Fatalf("expected BudgetExhausted=false when evaluation budget was not exhausted")
	}
	if got.Decisive == nil || got.Decisive.Op != "exists" || got.Decisive.Truth != False {
		t.Fatalf("expected decisive exists=false even when proof display was truncated, got %+v", got.Decisive)
	}
}
