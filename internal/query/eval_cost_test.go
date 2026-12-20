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
			"severity":    {"high"},
			"claim_class": {"static"},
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
    claim: static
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

	// During the non-tracing matching pass, cheap(c1) is referenced three times
	// across R1, p2, and p1, yet the fact callback should be invoked once per
	// declaration during matching (plus tracing replay for the winning witness).
	calls := 0
	res := plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		if name == "cheap" {
			calls++
			return False // False skips replay, isolating matching-pass memoization
		}
		return False
	})
	if len(res.Matches) != 0 {
		t.Fatalf("expected 0 matches, got %d", len(res.Matches))
	}
	if calls != 1 {
		t.Fatalf("expected cheap(c1) to be evaluated once via fact cache, got %d", calls)
	}

	// A second Eval on a separate declaration must not reuse the first declaration's cache.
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
    claim: static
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
		t.Fatalf("expected cheap clause to be ordered before exists and short-circuit, but pair was called %d times", pairCalls)
	}
}

func TestBoundExhaustionReported(t *testing.T) {
	src := `schema: thinmint.rules/v1
rules:
  - id: R3
    title: t
    scope: test
    severity: high
    claim: static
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
