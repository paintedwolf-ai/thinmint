package query

import (
	"fmt"
	"strings"
	"testing"
)

func evalCostRegistry() Registry {
	return Registry{
		Fields: map[string]map[string]string{
			"test":  {"checks": "[]check"},
			"check": {},
		},
		Scopes: map[string]map[string]string{
			"test": {"test": "test"},
		},
		Facts: map[string][]string{
			"cheap":     {"check"},
			"expensive": {"check"},
			"pair":      {"check", "check"},
		},
		Witnesses: map[string][]string{
			"check_span": {"check"},
		},
		Choices: map[string][]string{
			"severity": {"high"},
		},
	}
}

func TestFactMemoizationPerDeclaration(t *testing.T) {
	src := `schema: thinmint.rules/v1
predicates:
  - name: cost.p1
    params:
      - c: check
    where: { fact: [cheap, c] }
  - name: cost.p2
    params:
      - c: check
    where:
      all:
        - { fact: [cheap, c] }
        - { call: [cost.p1, c] }
rules:
  - id: R1
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where:
        all:
          - { call: [cost.p2, c] }
          - { fact: [cheap, c] }
`
	plan, err := Compile([]Source{{Name: "test.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err != nil {
		t.Fatal(err)
	}
	c1 := &Node{ID: "c1", Type: "check", Fields: map[string]any{}}
	root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": []*Node{c1}}}

	calls := 0
	res := plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		if name == "cheap" {
			calls++
			return False
		}
		return False
	})
	if len(res.Matches) != 0 {
		t.Fatalf("expected 0 matches, got %d", len(res.Matches))
	}
	if calls != 1 {
		t.Fatalf("expected cheap(c1) to be evaluated once per declaration, got %d", calls)
	}

	// Memoization must never cross declarations.
	res2 := plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		if name == "cheap" {
			calls++
			return False
		}
		return False
	})
	if len(res2.Matches) != 0 {
		t.Fatalf("expected 0 matches, got %d", len(res2.Matches))
	}
	if calls != 2 {
		t.Fatalf("expected memoization never to cross declarations (2 total calls), got %d", calls)
	}
}

func TestClauseOrderingShortCircuitsBeforeQuantifier(t *testing.T) {
	src := `schema: thinmint.rules/v1
rules:
  - id: R2
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where:
        all:
          - exists:
              as: other
              from: test.checks
              where: { fact: [pair, c, other] }
          - { fact: [cheap, c] }
`
	plan, err := Compile([]Source{{Name: "order.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err != nil {
		t.Fatal(err)
	}
	checks := make([]*Node, 10)
	for i := range checks {
		checks[i] = &Node{ID: fmt.Sprintf("c%d", i), Type: "check", Fields: map[string]any{}}
	}
	root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": checks}}

	pairCalls := 0
	plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		if name == "cheap" {
			return False
		}
		if name == "pair" {
			pairCalls++
			return True
		}
		return False
	})
	if pairCalls != 0 {
		t.Fatalf("expected cheap clause to short-circuit before exists, but pair was called %d times", pairCalls)
	}
}

func TestProofOrderAndWinningBranchPreservedAcrossCostReordering(t *testing.T) {
	// Author writes an expensive existential branch BEFORE a cheap fact branch in `any`.
	// Non-tracing evaluation may short-circuit via fastArgs, but proof replay MUST
	// evaluate in author-written order and select the first true branch (exists/pair).
	src := `schema: thinmint.rules/v1
rules:
  - id: RAny
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where:
        any:
          - exists:
              as: other
              from: test.checks
              where: { fact: [pair, c, other] }
          - { fact: [cheap, c] }
`
	plan, err := Compile([]Source{{Name: "any.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err != nil {
		t.Fatal(err)
	}
	c1 := &Node{ID: "c1", Type: "check", Fields: map[string]any{}}
	root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": []*Node{c1}}}

	res := plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		return True
	})
	if len(res.Matches) != 1 {
		t.Fatalf("expected 1 match, got %d", len(res.Matches))
	}
	proof := res.Matches[0].Proof
	if len(proof) == 0 || proof[0].Op != "pair" {
		t.Fatalf("expected author-first true branch (pair/exists) in proof, got %+v", proof)
	}
}

func TestWB04TraceRulePreservesAuthorOrderCausality(t *testing.T) {
	// Author writes `exists(pair)` BEFORE `cheap` in `all`. When BOTH fail,
	// WB04 TraceRule must report the author-first failing clause (`exists`),
	// not the cost-reordered `cheap` clause.
	src := `schema: thinmint.rules/v1
rules:
  - id: RWhyNot
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where:
        all:
          - exists:
              as: other
              from: test.checks
              where: { fact: [pair, c, other] }
          - { fact: [cheap, c] }
`
	plan, err := Compile([]Source{{Name: "whynot.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err != nil {
		t.Fatal(err)
	}
	c1 := &Node{ID: "c1", Type: "check", Fields: map[string]any{}}
	root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": []*Node{c1}}}

	tr, err := plan.TraceRule("RWhyNot", "test", map[string]any{"test": root}, func(name string, args []any) Truth {
		return False
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(tr.Bindings) != 1 {
		t.Fatalf("expected 1 traced binding, got %d", len(tr.Bindings))
	}
	if tr.Bindings[0].Decisive == nil || tr.Bindings[0].Decisive.Op != "exists" {
		t.Fatalf("WB04 decisive cause should be author-first failing clause (exists), got %+v", tr.Bindings[0].Decisive)
	}
}

func TestBoundExhaustionReported(t *testing.T) {
	src := `schema: thinmint.rules/v1
rules:
  - id: R3
    title: t
    scope: test
    severity: high
    claim: cannot_fail
    risk: r
    advice: a
    witness: check_span
    select:
      as: c
      from: test.checks
      where:
        exists:
          as: other
          from: test.checks
          where: { fact: [pair, c, other] }
`
	plan, err := Compile([]Source{{Name: "bound.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err != nil {
		t.Fatal(err)
	}
	// 150 * 150 = 22500 > maxVisits (10000)
	checks := make([]*Node, 150)
	for i := range checks {
		checks[i] = &Node{ID: fmt.Sprintf("c%d", i), Type: "check", Fields: map[string]any{}}
	}
	root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": checks}}

	res := plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		return False
	})
	if !res.Bounded {
		t.Fatalf("expected Bounded=true when tuple budget is exhausted")
	}
	if res.Unknown == 0 {
		t.Fatalf("expected Unknown>0 when tuple budget is exhausted")
	}
	foundDiag := false
	for _, d := range res.Diagnostics {
		if strings.Contains(d, "tuple budget exhausted") {
			foundDiag = true
		}
	}
	if !foundDiag {
		t.Fatalf("expected tuple budget exhausted diagnostic, got %v", res.Diagnostics)
	}
}
