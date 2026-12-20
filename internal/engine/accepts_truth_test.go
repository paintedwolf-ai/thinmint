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

func TestIsNotEmptyVsIsNotNullReplayAndWitness(t *testing.T) {
	// Direct constraint replay: nonempty rejects "" and "[]" while accepting non-empty text/collection,
	// and abstains (Unknown) on ambiguous kinds like number.
	pNonEmpty := constraint{op: "nonempty"}
	if got := pNonEmpty.eval(answer{"text", ""}); got != query.False {
		t.Fatalf("nonempty(\"\"): want false, got %s", got)
	}
	if got := pNonEmpty.eval(answer{"text", "ok"}); got != query.True {
		t.Fatalf("nonempty(\"ok\"): want true, got %s", got)
	}
	if got := pNonEmpty.eval(answer{"collection", "[]"}); got != query.False {
		t.Fatalf("nonempty(\"[]\"): want false, got %s", got)
	}
	if got := pNonEmpty.eval(answer{"collection", `["a"]`}); got != query.True {
		t.Fatalf("nonempty([\"a\"]): want true, got %s", got)
	}
	if got := pNonEmpty.eval(number(0)); got != query.Unknown {
		t.Fatalf("nonempty(0): want unknown (ambiguous kind), got %s", got)
	}

	// Paired AssertJ text and Truth collection checks through production lowering + admits witness replay.
	emptyRuleYAML := `schema: thinmint.rules/v1
rules:
  - id: AdmitsEmpty
    title: Accepts empty replacement
    scope: test
    severity: medium
    claim: admits
    select:
      from: test.subjects
      as: item
      where:
        fact: [accepts, test, item, empty]
    witness: typed_value
    risk: Empty value satisfies modeled checks.
    advice: Assert non-empty content.
`
	plan, err := query.Compile([]query.Source{{Name: "empty.yaml", Data: []byte(emptyRuleYAML)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}

	runJava := func(t *testing.T, files map[string]string) (checkKind string, truth query.Truth, witness string) {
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
		if len(tests[0].Checks) == 0 {
			t.Fatalf("expected at least 1 check in %s", testPath)
		}
		checkKind = tests[0].Checks[0].Kind
		a := newArena()
		a.domains = fileDomains(tests)
		a.tracked = tracked
		root := a.wrap(tests[0])
		tr, err := plan.TraceRule("AdmitsEmpty", "test", fields{"test": root}, a.fact)
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.Bindings) != 1 {
			t.Fatalf("expected 1 subject binding, got %d", len(tr.Bindings))
		}
		truth = tr.Bindings[0].Truth
		if truth == query.True {
			rep := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
			g := &Group{Declaration: tests[0].Span, Test: tests[0].Name}
			rep.collect(g, a, query.Result{Matches: []query.Match{{Rule: plan.Rules[0], Subject: tr.Bindings[0].Subject, Proof: tr.Bindings[0].Steps}}})
			if len(g.Findings) > 0 && g.Findings[0].Witness != nil {
				witness = g.Findings[0].Witness.Value
			}
		}
		return checkKind, truth, witness
	}

	// AssertJ text: isNotNull -> present (accepts ""), isNotEmpty -> nonempty (rejects "").
	kindNull, truthNull, witNull := runJava(t, map[string]string{
		"Formatter.java": `public class Formatter { public static String format(String s) { return s + "!"; } }`,
		"FormatterTest.java": `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;
class FormatterTest {
    @Test void checksNotNull() {
        String out = Formatter.format("hi");
        assertThat(out).isNotNull();
    }
}`,
	})
	if kindNull != "present" || truthNull != query.True || witNull == "" {
		t.Fatalf("AssertJ isNotNull(String): want kind=present truth=true with witness, got kind=%q truth=%s witness=%q", kindNull, truthNull, witNull)
	}

	kindNonEmpty, truthNonEmpty, witNonEmpty := runJava(t, map[string]string{
		"Formatter.java": `public class Formatter { public static String format(String s) { return s + "!"; } }`,
		"FormatterTest.java": `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;
class FormatterTest {
    @Test void checksNotEmpty() {
        String out = Formatter.format("hi");
        assertThat(out).isNotEmpty();
    }
}`,
	})
	if kindNonEmpty != "nonempty" || truthNonEmpty != query.False || witNonEmpty != "" {
		t.Fatalf("AssertJ isNotEmpty(String): want kind=nonempty truth=false no witness, got kind=%q truth=%s witness=%q", kindNonEmpty, truthNonEmpty, witNonEmpty)
	}

	// Truth collection: isNotNull -> present (accepts []), isNotEmpty -> nonempty (rejects []).
	kindListNull, truthListNull, witListNull := runJava(t, map[string]string{
		"Items.java": `import java.util.List;
public class Items { public static List<String> build() { return List.of("a"); } }`,
		"ItemsTest.java": `import java.util.List;
import org.junit.jupiter.api.Test;
import static com.google.common.truth.Truth.assertThat;
class ItemsTest {
    @Test void checksListNotNull() {
        List<String> items = Items.build();
        assertThat(items).isNotNull();
    }
}`,
	})
	if kindListNull != "present" || truthListNull != query.True || witListNull == "" {
		t.Fatalf("Truth isNotNull(List): want kind=present truth=true with witness, got kind=%q truth=%s witness=%q", kindListNull, truthListNull, witListNull)
	}

	kindListNonEmpty, truthListNonEmpty, witListNonEmpty := runJava(t, map[string]string{
		"Items.java": `import java.util.List;
public class Items { public static List<String> build() { return List.of("a"); } }`,
		"ItemsTest.java": `import java.util.List;
import org.junit.jupiter.api.Test;
import static com.google.common.truth.Truth.assertThat;
class ItemsTest {
    @Test void checksListNotEmpty() {
        List<String> items = Items.build();
        assertThat(items).isNotEmpty();
    }
}`,
	})
	if kindListNonEmpty != "nonempty" || truthListNonEmpty != query.False || witListNonEmpty != "" {
		t.Fatalf("Truth isNotEmpty(List): want kind=nonempty truth=false no witness, got kind=%q truth=%s witness=%q", kindListNonEmpty, truthListNonEmpty, witListNonEmpty)
	}
}
