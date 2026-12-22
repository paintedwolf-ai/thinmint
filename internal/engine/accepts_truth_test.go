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

	runJava := func(t *testing.T, files map[string]string) (checkKind string, truth query.Truth, witness *Witness) {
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
			if len(g.Findings) > 0 {
				witness = g.Findings[0].Witness
			}
		}
		return checkKind, truth, witness
	}

	// AssertJ text: when Formatter.format's return type is NOT established in Java,
	// requirements(t) preserves uncertainty (d.kind == "" -> query.Unknown) for isNotNull,
	// while isNotEmpty still lowers to Check.Kind == "nonempty" (never claiming "" passes).
	kindNullUnk, truthNullUnk, witNullUnk := runJava(t, map[string]string{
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
	if kindNullUnk != "present" || truthNullUnk != query.Unknown || witNullUnk != nil {
		t.Fatalf("AssertJ isNotNull(unestablished type): want kind=present truth=unknown nil witness, got kind=%q truth=%s witness=%+v", kindNullUnk, truthNullUnk, witNullUnk)
	}

	kindNonEmptyUnk, truthNonEmptyUnk, witNonEmptyUnk := runJava(t, map[string]string{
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
	if kindNonEmptyUnk != "nonempty" || truthNonEmptyUnk == query.True || witNonEmptyUnk != nil {
		t.Fatalf("AssertJ isNotEmpty(String): want kind=nonempty truth!=true nil witness, got kind=%q truth=%s witness=%+v", kindNonEmptyUnk, truthNonEmptyUnk, witNonEmptyUnk)
	}

	// AssertJ text with established text return type (literal string return):
	// isNotNull -> present (accepts "" with Witness{Type:"text", Value:""}),
	// isNotEmpty -> nonempty (rejects "" with false, nil witness).
	kindNullText, truthNullText, witNullText := runJava(t, map[string]string{
		"FormatterTest.java": `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;
class FormatterTest {
    static String format() { return "hi"; }
    @Test void checksNotNull() {
        String out = format();
        assertThat(out).isNotNull();
    }
}`,
	})
	if kindNullText != "present" || truthNullText != query.True || witNullText == nil || witNullText.Type != "text" || witNullText.Value != "" {
		t.Fatalf("AssertJ isNotNull(established text): want kind=present truth=true Witness{Type:text Value:\"\"}, got kind=%q truth=%s witness=%+v", kindNullText, truthNullText, witNullText)
	}

	kindNonEmptyText, truthNonEmptyText, witNonEmptyText := runJava(t, map[string]string{
		"FormatterTest.java": `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;
class FormatterTest {
    static String format() { return "hi"; }
    @Test void checksNotEmpty() {
        String out = format();
        assertThat(out).isNotEmpty();
    }
}`,
	})
	if kindNonEmptyText != "nonempty" || truthNonEmptyText != query.False || witNonEmptyText != nil {
		t.Fatalf("AssertJ isNotEmpty(established text): want kind=nonempty truth=false nil witness, got kind=%q truth=%s witness=%+v", kindNonEmptyText, truthNonEmptyText, witNonEmptyText)
	}

	// Truth collection: isNotNull -> present, isNotEmpty -> nonempty (never claims [] passes).
	kindListNull, truthListNull, _ := runJava(t, map[string]string{
		"ItemsTest.java": `import java.util.List;
import org.junit.jupiter.api.Test;
import static com.google.common.truth.Truth.assertThat;
class ItemsTest {
    @Test void checksListNotNull() {
        List<String> items = fetch();
        assertThat(items).isNotNull();
    }
}`,
	})
	if kindListNull != "present" {
		t.Fatalf("Truth isNotNull(List): want kind=present, got kind=%q truth=%s", kindListNull, truthListNull)
	}

	kindListNonEmpty, truthListNonEmpty, witListNonEmpty := runJava(t, map[string]string{
		"ItemsTest.java": `import java.util.List;
import org.junit.jupiter.api.Test;
import static com.google.common.truth.Truth.assertThat;
class ItemsTest {
    @Test void checksListNotEmpty() {
        List<String> items = fetch();
        assertThat(items).isNotEmpty();
    }
}`,
	})
	if kindListNonEmpty != "nonempty" || truthListNonEmpty == query.True || witListNonEmpty != nil {
		t.Fatalf("Truth isNotEmpty(List): want kind=nonempty truth!=true nil witness, got kind=%q truth=%s witness=%+v", kindListNonEmpty, truthListNonEmpty, witListNonEmpty)
	}
}

func TestAcceptsSequenceNegationAndOpaqueProducer(t *testing.T) {
	reg := Registry()
	negRuleYAML := `schema: thinmint.rules/v1
rules:
- id: NegSeq01
  title: Negated accepts_sequence test
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.results
    as: item
    where:
      not:
        fact: [accepts_sequence, test, item]
  witness: source_span
  risk: test
  advice: test
`
	plan, err := query.Compile([]query.Source{{Name: "negseq.yaml", Data: []byte(negRuleYAML)}}, reg)
	if err != nil {
		t.Fatalf("compile negated rule: %v", err)
	}

	evalCase := func(t *testing.T, files map[string]string, targetName string) (direct query.Truth, negated query.Truth, witness answer) {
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
			t.Fatalf("expected 1 test, got %d", len(tests))
		}
		a := newArena()
		a.domains = fileDomains(tests)
		a.tracked = tracked
		root := a.wrap(tests[0])
		var targetNode *node
		var targetVal *graph.Value
		results, _ := root.Fields["results"].([]*node)
		for _, rn := range results {
			v, ok := rn.Data.(*graph.Value)
			if ok && v.Kind == "call" && v.Name == targetName {
				targetNode = rn
				targetVal = v
				break
			}
		}
		if targetNode == nil {
			t.Fatalf("target call result %q not found in test.results", targetName)
		}
		witness, direct = sequenceReplacement(tests[0], targetVal)
		tr, err := plan.TraceRule("NegSeq01", "test", fields{"test": root}, a.fact)
		if err != nil {
			t.Fatalf("TraceRule: %v", err)
		}
		foundBinding := false
		for _, tb := range tr.Bindings {
			if tb.Subject != nil && tb.Subject.ID == targetNode.ID {
				negated = tb.Truth
				foundBinding = true
				break
			}
		}
		if !foundBinding {
			t.Fatalf("binding %s (%s) not found in NegSeq01 trace", targetNode.ID, targetName)
		}
		return direct, negated, witness
	}

	t.Run("resolved_sequence_length_only_is_true_negated_false", func(t *testing.T) {
		direct, negated, wit := evalCase(t, map[string]string{
			"prod.py":      "def process(xs):\n    return xs\n",
			"test_case.py": "from prod import process\ndef test_len():\n    r = process([1, 2])\n    assert len(r) == 2\n",
		}, "process")
		if direct != query.True || negated != query.False || wit.Raw != "[1,1]" {
			t.Fatalf("want direct=true negated=false witness=[1,1], got direct=%s negated=%s witness=%+v", direct, negated, wit)
		}
	})

	t.Run("resolved_sequence_modeled_rejection_is_false_negated_true", func(t *testing.T) {
		direct, negated, wit := evalCase(t, map[string]string{
			"prod.py":      "def process(xs):\n    return xs\n",
			"test_case.py": "from prod import process\ndef test_member():\n    r = process([1, 2])\n    assert 2 in r\n",
		}, "process")
		if direct != query.False || negated != query.True || wit.Raw != "" {
			t.Fatalf("want direct=false negated=true empty witness, got direct=%s negated=%s witness=%+v", direct, negated, wit)
		}
	})

	t.Run("resolved_sequence_unlowered_check_stays_unknown_under_negation", func(t *testing.T) {
		direct, negated, wit := evalCase(t, map[string]string{
			"prod.py":      "def process(xs):\n    return xs\n",
			"test_case.py": "from prod import process\ndef test_eq():\n    r = process([1, 2])\n    assert r == [1, 2]\n",
		}, "process")
		if direct != query.Unknown || negated != query.Unknown || wit.Raw != "" {
			t.Fatalf("want direct=unknown negated=unknown empty witness, got direct=%s negated=%s witness=%+v", direct, negated, wit)
		}
	})

	// Hold the check (len(r) == 2) and list argument ([1, 2]) identical,
	// varying only the producer: opaque vs two-character string must stay unknown
	// and never emit a repeated-list witness.
	t.Run("opaque_producer_same_len_check_stays_unknown", func(t *testing.T) {
		direct, negated, wit := evalCase(t, map[string]string{
			"test_case.py": "def test_len():\n    r = opaque([1, 2])\n    assert len(r) == 2\n",
		}, "opaque")
		if direct != query.Unknown || negated != query.Unknown || wit.Raw != "" {
			t.Fatalf("opaque producer taking [1,2] with len(r)==2 must stay unknown, got direct=%s negated=%s witness=%+v", direct, negated, wit)
		}
	})

	t.Run("two_char_string_producer_same_len_check_stays_unknown", func(t *testing.T) {
		direct, negated, wit := evalCase(t, map[string]string{
			"prod.py":      "def render(xs):\n    return \"ab\"\n",
			"test_case.py": "from prod import render\ndef test_len():\n    r = render([1, 2])\n    assert len(r) == 2\n",
		}, "render")
		if direct != query.Unknown || negated != query.Unknown || wit.Raw != "" {
			t.Fatalf("two-char string producer taking [1,2] with len(r)==2 must stay unknown, got direct=%s negated=%s witness=%+v", direct, negated, wit)
		}
	})

	t.Run("two_key_dict_producer_same_len_check_stays_unknown", func(t *testing.T) {
		direct, negated, wit := evalCase(t, map[string]string{
			"prod.py":      "def index(xs):\n    return {\"a\": 1, \"b\": 2}\n",
			"test_case.py": "from prod import index\ndef test_len():\n    r = index([1, 2])\n    assert len(r) == 2\n",
		}, "index")
		if direct != query.Unknown || negated != query.Unknown || wit.Raw != "" {
			t.Fatalf("two-key dict producer taking [1,2] with len(r)==2 must withhold list witness, got direct=%s negated=%s witness=%+v", direct, negated, wit)
		}
	})
}
