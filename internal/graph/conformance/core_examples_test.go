package conformance_test

import (
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// exemplified runs one example of a rule through the common tree.
func exemplified(plan query.Plan, rule query.Rule, ex query.Example) (got, detail string) {
	defer func() {
		if at := recover(); at != nil {
			got, detail = "panic", fmt.Sprint(at)
		}
	}()
	rule.Examples = []query.Example{ex}
	plan.Rules = []query.Rule{rule}
	rep, err := engine.TestRuleExamples(&plan, engine.Options{})
	switch {
	case err != nil:
		return "error", err.Error()
	case len(rep.Failures) == 0:
		return ex.Expect, ""
	}
	return rep.Failures[0].Got, rep.Failures[0].Detail
}

// TestExamplesThroughCommonTree runs the examples of every rule through the
// common tree. All of them must hold on a finished surface. Set
// THINMINT_CORE_SURFACE to list what does not hold on another one.
func TestExamplesThroughCommonTree(t *testing.T) {
	plan := *pairPlan(t)
	only := os.Getenv("THINMINT_CORE_SURFACE")
	type sum struct{ holds, unknown, wrong int }
	totals := map[string]*sum{}
	var lines []string
	for _, rule := range plan.Rules {
		for _, ex := range rule.Examples {
			if only != "" && ex.Surface != only || only == "" && !finished[ex.Surface] {
				continue
			}
			key := ex.Surface + " " + rule.ID
			if totals[key] == nil {
				totals[key] = &sum{}
			}
			got, detail := exemplified(plan, rule, ex)
			kind := "wrong"
			switch {
			case detail == "" && got == ex.Expect:
				settle(t, rule.ID+" "+ex.Name, true, false, "")
				totals[key].holds++
				continue
			case got == "unknown":
				kind = "unknown"
				totals[key].unknown++
			default:
				totals[key].wrong++
			}
			lines = append(lines, fmt.Sprintf("%s %s %s: got %s, want %s; %s", kind, key, ex.Name, got, ex.Expect, detail))
			if finished[ex.Surface] {
				settle(t, rule.ID+" "+ex.Name, false, got == "unknown", lines[len(lines)-1])
			}
		}
	}
	all := sum{}
	for _, key := range slices.Sorted(maps.Keys(totals)) {
		n := totals[key]
		all = sum{all.holds + n.holds, all.unknown + n.unknown, all.wrong + n.wrong}
		if n.unknown+n.wrong > 0 {
			t.Logf("%s: %d hold, %d unknown, %d wrong", key, n.holds, n.unknown, n.wrong)
		}
	}
	slices.Sort(lines)
	t.Logf("%s examples: %d hold, %d are unknown, %d are wrong\n%s", only, all.holds, all.unknown, all.wrong, strings.Join(lines, "\n"))
}

// waiting lists cases that the analyzer currently leaves open, with the
// concrete unresolved behavior. It excuses no wrong answer, and it ends when
// the answer holds.
var waiting = map[string]string{
	"T307 py_boundary_match":                         "unresolved return type of a function without a declared type",
	"T307 py_boundary_control":                       "unresolved return type of a function without a declared type",
	"T307 py_suffix_match":                           "unresolved return type of a function without a declared type",
	"T405 py_nonempty_prefix_control":                "unresolved return type of a function without a declared type",
	"T602 py_other_value_control":                    "module-scoped test double created outside the test body",
	"T602 py_swapped_match":                          "module-scoped test double created outside the test body",
	"T621 py_call_match":                             "method call on an unknown value",
	"go reaches no longer a member":                  "prior value of a struct member after reassignment",
	"go/T409/behind a call that panics":              "missing semantic: modeling recover() return value in deferred panic handlers",
	"py/T608/set where a type fixes the members":     "fixed member set declared by a type",
	"go/T610/a call that may come":                   "expected calls of testify/mock",
	"go/T610/an expected call that nothing verifies": "expected calls of testify/mock",
	"go/T610/one argument of a call":                 "expected calls of testify/mock",
	"go/T702/generated, verified by its maker":       "expected calls of generated test doubles",
	"py/T702/check without what it compares with":    "check missing its compared argument",
	"py/T702/check of an awaited call":               "awaited calls of a test double",
	"py/T610/any argument of an awaited call":        "awaited calls of a test double",
}

// settle fails for a case that does not hold, except for one that waits and that
// the answer leaves open, and for one that holds and is still said to wait.
func settle(t *testing.T, id string, holds, open bool, message string) {
	t.Helper()
	switch why := waiting[id]; {
	case holds && why != "":
		t.Errorf("%s holds now, so remove what it waits for: %s", id, why)
	case !holds && (why == "" || !open):
		t.Error(message)
	}
}

// TestUnmetSupportedExampleFailsVerification verifies that breaking a bundled
// example on a live surface fails TestRuleExamples rather than silently
// degrading reported support.
func TestUnmetSupportedExampleFailsVerification(t *testing.T) {
	plan := *pairPlan(t)
	var broken query.Rule
	found := false
	for _, r := range plan.Rules {
		for _, ex := range r.Examples {
			if finished[ex.Surface] && ex.Expect == "match" {
				broken = r
				bad := ex
				bad.Expect = "clear"
				broken.Examples = []query.Example{bad}
				found = true
				break
			}
		}
		if found {
			break
		}
	}
	if !found {
		t.Fatal("no live-surface match example found in bundled rules")
	}
	plan.Rules = []query.Rule{broken}
	rep, err := engine.TestRuleExamples(&plan, engine.Options{})
	if err != nil {
		t.Fatalf("TestRuleExamples failed: %v", err)
	}
	if len(rep.Failures) == 0 {
		t.Fatalf("expected unmet supported example %s/%s to fail verification, got 0 failures", broken.ID, broken.Examples[0].Name)
	}
}

// TestUnknownRemainsUnknownUnderNegation verifies end-to-end that an unknown
// fact evaluates to unknown under both a positive rule and its negation.
func TestUnknownRemainsUnknownUnderNegation(t *testing.T) {
	const rulesYAML = `schema: thinmint.rules/v1
rules:
- id: P_POS_OP
  title: Positive operator probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [check_operator, c, equal]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: unmodeled_check
    surface: py
    expect: unknown
    files:
      test_u.py: |
        def test_u(x):
            assert check_custom(x)
- id: P_NEG_OP
  title: Negated operator probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [check_operator, c, equal]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: unmodeled_check
    surface: py
    expect: unknown
    files:
      test_u.py: |
        def test_u(x):
            assert check_custom(x)
- id: P_POS_ROOT
  title: Positive root failure probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [root_failure, c]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: unresolved_exception
    surface: py
    expect: unknown
    files:
      test_u.py: |
        import pytest
        import pkg
        def test_u():
            with pytest.raises(pkg.CustomError):
                work()
- id: P_NEG_ROOT
  title: Negated root failure probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [root_failure, c]
  witness: source_span
  risk: probe
  advice: probe
  examples:
  - name: unresolved_exception
    surface: py
    expect: unknown
    files:
      test_u.py: |
        import pytest
        import pkg
        def test_u():
            with pytest.raises(pkg.CustomError):
                work()
`
	plan, err := query.Compile([]query.Source{{Name: "negation_probe.yaml", Data: []byte(rulesYAML)}}, engine.Registry())
	if err != nil {
		t.Fatalf("compile negation probes: %v", err)
	}
	rep, err := engine.TestRuleExamples(plan, engine.Options{})
	if err != nil {
		t.Fatalf("TestRuleExamples: %v", err)
	}
	if len(rep.Failures) > 0 {
		t.Fatalf("unknown-under-negation probes failed: %+v", rep.Failures)
	}
}
