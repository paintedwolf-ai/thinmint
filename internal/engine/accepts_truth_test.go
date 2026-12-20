package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestAcceptsThreeValuedAndNegatedCaller(t *testing.T) {
	reg := Registry()
	negatedYAML := `schema: thinmint.rules/v1
rules:
  - id: NegEmpty
    title: Negated empty acceptance
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.subjects
      as: item
      where:
        not:
          fact: [accepts, test, item, empty]
    witness: source_span
    risk: Test risk.
    advice: Test advice.
  - id: NegArg
    title: Negated argument acceptance
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.subjects
      as: item
      where:
        not:
          fact: [accepts, test, item, argument]
    witness: source_span
    risk: Test risk.
    advice: Test advice.
  - id: NegConst
    title: Negated constant acceptance
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.subjects
      as: item
      where:
        not:
          fact: [accepts, test, item, constant]
    witness: source_span
    risk: Test risk.
    advice: Test advice.
`
	plan, err := query.Compile([]query.Source{{Name: "neg.yaml", Data: []byte(negatedYAML)}}, reg)
	if err != nil {
		t.Fatal(err)
	}

	evalRule := func(t *testing.T, ruleID string, files map[string]string) query.Truth {
		t.Helper()
		idx := &graph.Index{}
		tracked := map[string]bool{}
		var testPath string
		for p, body := range files {
			tracked[p] = true
			if err := idx.Add(p, []byte(body)); err != nil {
				t.Fatalf("idx.Add(%s): %v", p, err)
			}
			if graph.TestFile(p) {
				testPath = p
			}
		}
		tests := idx.Lowerer(tracked)(testPath)
		if len(tests) != 1 {
			t.Fatalf("expected 1 test in %s, got %d", testPath, len(tests))
		}
		a := newArena()
		a.domains = fileDomains(tests)
		a.tracked = tracked
		root := a.wrap(tests[0])
		tr, err := plan.TraceRule(ruleID, "test", fields{"test": root}, a.fact)
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.Bindings) != 1 {
			t.Fatalf("%s: expected 1 binding, got %d", ruleID, len(tr.Bindings))
		}
		return tr.Bindings[0].Truth
	}

	prodTag := "def tag(text):\n    return str(text + '!')\n"

	// Empty mode under negation:
	// 1) Accepted ("bad" not in out -> accepts empty == True -> not(True) == False)
	if got := evalRule(t, "NegEmpty", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": "from prod import tag\ndef test_a():\n    out = tag('a')\n    assert 'bad' not in out\n",
	}); got != query.False {
		t.Fatalf("NegEmpty accepted empty: want false, got %s", got)
	}
	// 2) Definitively rejected ("a" in out -> accepts empty == False -> not(False) == True)
	if got := evalRule(t, "NegEmpty", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": "from prod import tag\ndef test_a():\n    out = tag('a')\n    assert 'a' in out\n",
	}); got != query.True {
		t.Fatalf("NegEmpty rejected empty: want true, got %s", got)
	}
	// 3) Unavailable/unmodeled (unresolved helper reaches out -> accepts empty == Unknown -> not(Unknown) == Unknown)
	if got := evalRule(t, "NegEmpty", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": "from prod import tag\ndef test_a():\n    out = tag('a')\n    assert 'a' in out\n    unknown_helper(out)\n",
	}); got != query.Unknown {
		t.Fatalf("NegEmpty unavailable/unmodeled: want unknown, got %s", got)
	}

	// Argument mode under negation:
	// 1) Accepted ("re" in tag("red") -> accepts arg == True -> not(True) == False)
	if got := evalRule(t, "NegArg", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": "from prod import tag\ndef test_a():\n    assert 're' in tag('red')\n",
	}); got != query.False {
		t.Fatalf("NegArg accepted arg: want false, got %s", got)
	}
	// 2) Definitively rejected ("ed!" in tag("red") -> accepts arg == False -> not(False) == True)
	if got := evalRule(t, "NegArg", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": "from prod import tag\ndef test_a():\n    assert 'ed!' in tag('red')\n",
	}); got != query.True {
		t.Fatalf("NegArg rejected arg: want true, got %s", got)
	}
	// 3) Non-literal argument (tag(x) -> accepts arg == Unknown -> not(Unknown) == Unknown)
	if got := evalRule(t, "NegArg", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": "from prod import tag\ndef test_a(x):\n    assert 'ed!' in tag(x)\n",
	}); got != query.Unknown {
		t.Fatalf("NegArg non-literal arg: want unknown, got %s", got)
	}

	// Budget-bounded constant mode: >4096 bytes of string checks exhausts candidates(d) -> nil,
	// MUST return query.Unknown (never query.False, so not(Unknown) == Unknown).
	var checks strings.Builder
	checks.WriteString("from prod import tag\ndef test_huge():\n    out = tag('a')\n")
	chunk := strings.Repeat("x", 150)
	for i := range 35 {
		fmt.Fprintf(&checks, "    assert '%s_%d' in out\n", chunk, i)
	}
	if got := evalRule(t, "NegConst", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": checks.String(),
	}); got != query.Unknown {
		t.Fatalf("NegConst budget-exhausted candidates: want unknown, got %s", got)
	}
}
