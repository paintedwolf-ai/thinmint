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

func TestPredicateMemoizationPerDeclaration(t *testing.T) {
	src := `schema: thinmint.rules/v1
predicates:
  - name: cost.p1
    params:
      - c: check
    where: { fact: [cheap, c] }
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
          - { call: [cost.p1, c] }
          - { call: [cost.p1, c] }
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
			return Unknown
		}
		return False
	})
	if len(res.Matches) != 0 || res.Unknown != 1 {
		t.Fatalf("expected 0 matches and 1 unknown, got matches=%d unknown=%d", len(res.Matches), res.Unknown)
	}
	if calls != 1 {
		t.Fatalf("expected cost.p1(c1) to be memoized within one declaration, got %d fact calls", calls)
	}

	// Memoization must never cross declarations.
	res2 := plan.Eval("test", map[string]any{"test": root}, func(name string, args []any) Truth {
		if name == "cheap" {
			calls++
			return Unknown
		}
		return False
	})
	if len(res2.Matches) != 0 || res2.Unknown != 1 {
		t.Fatalf("expected 0 matches and 1 unknown on second declaration, got matches=%d unknown=%d", len(res2.Matches), res2.Unknown)
	}
	if calls != 2 {
		t.Fatalf("expected memoization never to cross declarations (2 total calls), got %d", calls)
	}
}

func TestProofOrderAndWinningBranchPreserved(t *testing.T) {
	// Author writes an existential branch BEFORE a cheap fact branch in `any`.
	// Proof replay MUST preserve author-written order and select the first true branch.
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

func TestBoundedDisjunctionConsistencyAcrossEvalAndTraceRule(t *testing.T) {
	// Author writes an expensive nested quantifier BEFORE a cheap true fact in `any`.
	// Both Eval and TraceRule must agree on bounded exhaustion vs finite matching.
	src := `schema: thinmint.rules/v1
rules:
  - id: RBoundedAny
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
              as: a
              from: test.checks
              where:
                exists:
                  as: b
                  from: test.checks
                  where: { fact: [pair, a, b] }
          - { fact: [cheap, c] }
`
	plan, err := Compile([]Source{{Name: "bounded_any.yaml", Data: []byte(src)}}, evalCostRegistry())
	if err != nil {
		t.Fatal(err)
	}
	factFn := func(name string, args []any) Truth {
		if name == "cheap" {
			return True
		}
		return False
	}

	t.Run("bounded exhaustion agrees across Eval and TraceRule", func(t *testing.T) {
		// 120 * 120 = 14400 > maxVisits (10000) before settling the first disjunct.
		checks := make([]*Node, 120)
		for i := range checks {
			checks[i] = &Node{ID: fmt.Sprintf("c%d", i), Type: "check", Fields: map[string]any{}}
		}
		root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": checks}}

		evalRes := plan.Eval("test", map[string]any{"test": root}, factFn)
		if !evalRes.Bounded || evalRes.Unknown == 0 || len(evalRes.Matches) != 0 {
			t.Fatalf("Eval: expected Bounded=true, Unknown>0, 0 matches; got %+v", evalRes)
		}
		if !strings.Contains(strings.Join(evalRes.Diagnostics, ";"), "tuple budget exhausted") {
			t.Fatalf("Eval: expected tuple budget exhausted diagnostic, got %v", evalRes.Diagnostics)
		}
		ruleRes, err := plan.EvalRule("RBoundedAny", "test", map[string]any{"test": root}, factFn)
		if err != nil {
			t.Fatal(err)
		}
		if !ruleRes.Bounded || ruleRes.Unknown != evalRes.Unknown || len(ruleRes.Matches) != 0 {
			t.Fatalf("EvalRule: expected same bounded result as Eval, got %+v vs %+v", ruleRes, evalRes)
		}

		tr, err := plan.TraceRule("RBoundedAny", "test", map[string]any{"test": root}, factFn)
		if err != nil {
			t.Fatal(err)
		}
		if !tr.BudgetExhausted {
			t.Fatalf("TraceRule: expected BudgetExhausted=true matching Eval, got %+v", tr)
		}
		if len(tr.Bindings) == 0 || tr.Bindings[0].Truth != Unknown || !tr.Bindings[0].BudgetExhausted || tr.Bindings[0].ProofTruncated {
			t.Fatalf("TraceRule: expected Unknown + BudgetExhausted (distinct from ProofTruncated), got %+v", tr.Bindings)
		}
	})

	t.Run("finite counterpart matches and replays consistently", func(t *testing.T) {
		// 5 * 5 = 25 << maxVisits: first disjunct settles False, second disjunct (cheap) settles True.
		checks := make([]*Node, 5)
		for i := range checks {
			checks[i] = &Node{ID: fmt.Sprintf("c%d", i), Type: "check", Fields: map[string]any{}}
		}
		root := &Node{ID: "t1", Type: "test", Fields: map[string]any{"checks": checks}}

		evalRes := plan.Eval("test", map[string]any{"test": root}, factFn)
		if evalRes.Bounded || evalRes.Unknown != 0 || len(evalRes.Matches) != 5 {
			t.Fatalf("Eval finite: expected Bounded=false, Unknown=0, 5 matches; got %+v", evalRes)
		}
		ruleRes, err := plan.EvalRule("RBoundedAny", "test", map[string]any{"test": root}, factFn)
		if err != nil {
			t.Fatal(err)
		}
		if ruleRes.Bounded || ruleRes.Unknown != 0 || len(ruleRes.Matches) != 5 {
			t.Fatalf("EvalRule finite: expected Bounded=false, Unknown=0, 5 matches; got %+v", ruleRes)
		}
		if len(evalRes.Matches[0].Proof) == 0 || evalRes.Matches[0].Proof[0].Op != "cheap" {
			t.Fatalf("Eval finite: expected winning proof step cheap, got %+v", evalRes.Matches[0].Proof)
		}

		tr, err := plan.TraceRule("RBoundedAny", "test", map[string]any{"test": root}, factFn)
		if err != nil {
			t.Fatal(err)
		}
		if tr.BudgetExhausted || len(tr.Bindings) != 5 {
			t.Fatalf("TraceRule finite: expected BudgetExhausted=false and 5 bindings, got %+v", tr)
		}
		for i, b := range tr.Bindings {
			if b.Truth != True || b.BudgetExhausted || b.ProofTruncated {
				t.Fatalf("TraceRule finite binding[%d]: expected True and unbounded, got %+v", i, b)
			}
		}
	})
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
