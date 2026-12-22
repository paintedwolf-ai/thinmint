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

func TestReplayWithholdsOpaqueReachAndHandlesNegatedTypes(t *testing.T) {
	replayCase := func(t *testing.T, files map[string]string, testFile, opName string) (answer, bool) {
		t.Helper()
		idx := &graph.Index{}
		for path, src := range files {
			if err := idx.Add(path, []byte(src)); err != nil {
				t.Fatalf("index %s: %v", path, err)
			}
		}
		tests := idx.Lowerer(nil)(testFile)
		if len(tests) != 1 {
			t.Fatalf("expected 1 test in %s, got %d", testFile, len(tests))
		}
		gt := tests[0]
		a := newArena()
		a.fileTests = tests
		a.wrap(gt)
		var target *graph.Operation
		for _, op := range gt.Operations {
			if op.Name == opName {
				target = op
				break
			}
		}
		if target == nil || len(target.Results) == 0 {
			t.Fatalf("operation %q with result not found in %+v", opName, gt.Operations)
		}
		return replayAlternativeForSubject(a, gt, target.Results[0])
	}

	t.Run("plain_type_check_emits_text_witness", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.py":      "def compute():\n    return 'n1'\n",
			"test_case.py": "from prod import compute\ndef test_t():\n    r = compute()\n    assert isinstance(r, str)\n",
		}, "test_case.py", "compute")
		if !ok || ans.Kind != "text" {
			t.Fatalf("plain isinstance(r, str) expected validated text witness, got ok=%v ans=%+v", ok, ans)
		}
	})

	t.Run("plain_literal_marker_text_does_not_falsely_withhold", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.py":      "def compute():\n    return 'n1'\n",
			"test_case.py": "from prod import compute\ndef test_t():\n    r = compute()\n    assert isinstance(r, str)\n    assert '{r}' == '{r}'\n    assert '${r}' == '${r}'\n",
		}, "test_case.py", "compute")
		if !ok || ans.Kind != "text" {
			t.Fatalf("plain literal marker text must not trigger false abstention, got ok=%v ans=%+v", ok, ans)
		}
	})

	t.Run("explicit_unknown_operand_withholds_witness", func(t *testing.T) {
		subj := &graph.Value{Kind: "call", Name: "compute", Type: "text"}
		unk := &graph.Value{Kind: "", Raw: "opaque", Unknown: true}
		gt := &graph.Test{
			Name: "test_opaque",
			Values: []*graph.Value{
				subj,
				unk,
				{Kind: "text", Raw: `"str"`},
				{Kind: "text", Raw: `"n1!"`},
			},
			Checks: []*graph.Check{
				{Kind: "type", Operands: []*graph.Value{subj, {Kind: "text", Raw: `"str"`}}},
				{Kind: "equal", Operands: []*graph.Value{unk, {Kind: "text", Raw: `"n1!"`}}},
			},
			Paths: []*graph.Path{{}},
		}
		a := newArena()
		a.wrap(gt)
		if ans, ok := replayAlternativeForSubject(a, gt, subj); ok {
			t.Fatalf("explicit unknown operand must withhold replay witness, got %+v", ans)
		}
	})

	t.Run("independent_prior_opaque_use_does_not_withhold", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"case.test.ts": "import { expect, test } from 'vitest';\ntest('t', async () => {\n  const pr = schema.parse(Promise.resolve({ name: 'Bobby' }));\n  expect(pr).toBeInstanceOf(Promise);\n  const result = await pr;\n  expect(typeof result).toBe('object');\n  expect(typeof result.name).toBe('string');\n});\n",
		}, "case.test.ts", "await")
		if !ok || ans.Kind != "object" || ans.Raw != `{"name":""}` {
			t.Fatalf("independent prior opaque check before await must not withhold, got ok=%v ans=%+v", ok, ans)
		}
	})

	t.Run("later_opaque_call_in_check_withholds_witness", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.js":      "export function compute() { return 'n1'; }\n",
			"case.test.js": "import { compute } from './prod';\ntest('t', () => {\n  const r = compute();\n  expect(typeof r).toBe('string');\n  expect(externalCheck()).toBe(true);\n});\n",
		}, "case.test.js", "compute")
		if ok {
			t.Fatalf("later opaque call that could observe subject must withhold replay witness, got %+v", ans)
		}
	})

	t.Run("closure_defined_before_subject_invoked_later_withholds_witness", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.py":      "def compute():\n    return 'n1'\n",
			"test_case.py": "from prod import compute\ndef test_t():\n    fn = lambda: r\n    r = compute()\n    assert isinstance(r, str)\n    assert fn() == 'n1'\n",
		}, "test_case.py", "compute")
		if ok {
			t.Fatalf("closure defined before subject and invoked later must withhold replay witness, got %+v", ans)
		}
	})

	t.Run("helper_defined_before_subject_called_later_withholds_witness", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.py":      "def compute():\n    return 'n1'\n",
			"test_case.py": "from prod import compute\ndef test_t():\n    def read_r():\n        return r\n    r = compute()\n    assert isinstance(r, str)\n    assert read_r() == 'n1'\n",
		}, "test_case.py", "compute")
		if ok {
			t.Fatalf("helper defined before subject and called later must withhold replay witness, got %+v", ans)
		}
	})

	t.Run("closure_reading_subject_withholds_witness", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.py":      "def compute():\n    return 'n1'\n",
			"test_case.py": "from prod import compute\ndef test_t():\n    r = compute()\n    assert isinstance(r, str)\n    fn = lambda: r\n    assert fn() == 'n1'\n",
		}, "test_case.py", "compute")
		if ok {
			t.Fatalf("closure check must withhold replay witness, got %+v", ans)
		}
	})

	t.Run("negated_type_check_contradicting_positive_rejects_candidate", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.js":      "export function compute() { return 'n1'; }\n",
			"case.test.js": "import { compute } from './prod';\ntest('t', () => {\n  const r = compute();\n  expect(typeof r).toBe('string');\n  expect(typeof r).not.toBe('string');\n});\n",
		}, "case.test.js", "compute")
		if ok {
			t.Fatalf("contradictory negated type check must reject witness, got %+v", ans)
		}
	})

	t.Run("negated_type_check_compatible_with_positive_accepts_candidate", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.js":      "export function compute() { return 'n1'; }\n",
			"case.test.js": "import { compute } from './prod';\ntest('t', () => {\n  const r = compute();\n  expect(typeof r).toBe('string');\n  expect(typeof r).not.toBe('number');\n});\n",
		}, "case.test.js", "compute")
		if !ok || ans.Kind != "text" {
			t.Fatalf("compatible negated type check expected text witness, got ok=%v ans=%+v", ok, ans)
		}
	})

	t.Run("negated_type_check_alone_on_known_return_type_passes_when_compatible", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.js":      "export function compute() { return 'n1'; }\n",
			"case.test.js": "import { compute } from './prod';\ntest('t', () => {\n  const r = compute();\n  expect(typeof r).not.toBe('number');\n});\n",
		}, "case.test.js", "compute")
		if !ok || ans.Kind != "text" {
			t.Fatalf("known string return with not-number check expected validated text witness, got ok=%v ans=%+v", ok, ans)
		}
	})

	t.Run("negated_type_check_alone_withholds_unresolved_type", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.js":      "export function compute(x) { return x; }\n",
			"case.test.js": "import { compute } from './prod';\ntest('t', () => {\n  const r = compute(input());\n  expect(typeof r).not.toBe('number');\n});\n",
		}, "case.test.js", "compute")
		if ok {
			t.Fatalf("negated type check alone on unresolved type must withhold rather than replay as positive, got %+v", ans)
		}
	})

	t.Run("negated_type_check_rejects_known_return_type", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"prod.js":      "export function compute() { return 'n1'; }\n",
			"case.test.js": "import { compute } from './prod';\ntest('t', () => {\n  const r = compute();\n  expect(typeof r).not.toBe('string');\n});\n",
		}, "case.test.js", "compute")
		if ok {
			t.Fatalf("negated type check matching known return type must reject candidate, got %+v", ans)
		}
	})

	t.Run("not_field_type_three_valued_outcomes", func(t *testing.T) {
		p := constraint{op: "not_field_type", field: "age", want: answer{Kind: "number"}}
		if got := p.eval(answer{Kind: "object", Raw: `{"other":1}`}); got != query.Unknown {
			t.Fatalf("not_field_type on missing field = %s, want Unknown", got)
		}
		if got := p.eval(answer{Kind: "object", Raw: `{"age":"x"}`}); got != query.True {
			t.Fatalf("not_field_type on present wrong-type field = %s, want True", got)
		}
		if got := p.eval(answer{Kind: "object", Raw: `{"age":0}`}); got != query.False {
			t.Fatalf("not_field_type on present matching-type field = %s, want False", got)
		}
	})
}

func TestFallibleAndFM05TruthAndFamilyFlows(t *testing.T) {
	t.Run("fallible_uses_graph_totality_not_purity_alone", func(t *testing.T) {
		a := newArena()
		pureNonTotal := &graph.Operation{Name: "ENV.fetch", Pure: true, Total: false}
		unknownOp := &graph.Operation{Name: "load_config", Unknown: true}
		totalOp := &graph.Operation{Name: "pure_fn", Pure: true, Total: true, Target: "lib.py::pure_fn"}
		mockOp := &graph.Operation{Name: "mock.setup", MockSetup: true}
		if got := a.fact("fallible", []any{a.wrap(pureNonTotal)}); got != query.True {
			t.Fatalf("fallible(pureNonTotal) = %s, want True (purity alone does not establish totality)", got)
		}
		if got := a.fact("fallible", []any{a.wrap(unknownOp)}); got != query.True {
			t.Fatalf("fallible(unknownOp) = %s, want True", got)
		}
		if got := a.fact("fallible", []any{a.wrap(totalOp)}); got != query.False {
			t.Fatalf("fallible(totalOp) = %s, want False", got)
		}
		if got := a.fact("fallible", []any{a.wrap(mockOp)}); got != query.False {
			t.Fatalf("fallible(mockOp) = %s, want False", got)
		}
	})

	t.Run("fm05_production_replaces_complementary_preserve_unknown", func(t *testing.T) {
		a := newArena()
		prodOp := &graph.Operation{Name: "prod", Production: true, Target: "prod.py::prod"}
		helperOp := &graph.Operation{Name: "helper", Production: false, Target: "test.py::helper"}
		unresolvedOp := &graph.Operation{Name: "mystery", Unknown: true}
		if got := a.fact("production", []any{a.wrap(prodOp)}); got != query.True {
			t.Fatalf("production(prodOp) = %s, want True", got)
		}
		if got := a.fact("production", []any{a.wrap(helperOp)}); got != query.False {
			t.Fatalf("production(helperOp) = %s, want False", got)
		}
		if got := a.fact("production", []any{a.wrap(unresolvedOp)}); got != query.Unknown {
			t.Fatalf("production(unresolvedOp) = %s, want Unknown", got)
		}

		patchOp := &graph.Operation{Name: "patch", PatchTarget: "prod.py::prod"}
		nonPatch := &graph.Operation{Name: "call"}
		if got := a.fact("replaces", []any{a.wrap(patchOp), a.wrap(prodOp)}); got != query.True {
			t.Fatalf("replaces(patch, prod) = %s, want True", got)
		}
		if got := a.fact("replaces", []any{a.wrap(patchOp), a.wrap(helperOp)}); got != query.False {
			t.Fatalf("replaces(patch, helper) = %s, want False", got)
		}
		if got := a.fact("replaces", []any{a.wrap(patchOp), a.wrap(unresolvedOp)}); got != query.Unknown {
			t.Fatalf("replaces(patch, unresolved) = %s, want Unknown", got)
		}
		if got := a.fact("replaces", []any{a.wrap(nonPatch), a.wrap(unresolvedOp)}); got != query.False {
			t.Fatalf("replaces(nonPatch, unresolved) = %s, want False", got)
		}

		x := &graph.Value{Kind: "id", Raw: "x"}
		nullVal := &graph.Value{Kind: "null", Raw: "None"}
		unkVal := &graph.Value{Kind: "", Unknown: true}
		eqNull := &graph.Check{Kind: "equal", Operands: []*graph.Value{x, nullVal}}
		neNullGuard := &graph.Value{Kind: "expression", Name: "!=", Args: []*graph.Value{x, nullVal}}
		eqTwoGuard := &graph.Value{Kind: "expression", Name: "!=", Args: []*graph.Value{x, {Kind: "number", Raw: "2"}}}
		unkGuard := &graph.Value{Kind: "expression", Name: "!=", Args: []*graph.Value{x, unkVal}}
		condCheck := &graph.Check{Kind: "condition", Operands: []*graph.Value{x}}
		if got := a.fact("complementary", []any{a.wrap(eqNull), a.wrap(neNullGuard)}); got != query.True {
			t.Fatalf("complementary(eqNull, neNullGuard) = %s, want True", got)
		}
		if got := a.fact("complementary", []any{a.wrap(eqNull), a.wrap(eqTwoGuard)}); got != query.False {
			t.Fatalf("complementary(eqNull, eqTwoGuard) = %s, want False", got)
		}
		if got := a.fact("complementary", []any{a.wrap(eqNull), a.wrap(unkGuard)}); got != query.Unknown {
			t.Fatalf("complementary(eqNull, unkGuard) = %s, want Unknown", got)
		}
		if got := a.fact("complementary", []any{a.wrap(condCheck), a.wrap(neNullGuard)}); got != query.Unknown {
			t.Fatalf("complementary(condCheck, neNullGuard) = %s, want Unknown", got)
		}
	})

	t.Run("flows_to_custom_rules_in_family_and_table_scopes", func(t *testing.T) {
		ruleYAML := func(scope, rootField string) string {
			return `schema: thinmint.rules/v1
rules:
- id: F_POS
  title: Positive flows_to in ` + scope + `
  scope: ` + scope + `
  severity: low
  claim: cannot_fail
  select:
    from: ` + rootField + `
    as: group
    where:
      exists:
        from: group.cases
        as: item
        where:
          exists:
            from: item.operations
            as: op
            where:
              exists:
                from: op.arguments
                as: arg
                where:
                  exists:
                    from: op.results
                    as: res
                    where:
                      fact: [flows_to, arg, res]
  witness: case_matrix
  risk: Positive flow probe.
  advice: None.
- id: F_REV
  title: Reverse flows_to in ` + scope + `
  scope: ` + scope + `
  severity: low
  claim: cannot_fail
  select:
    from: ` + rootField + `
    as: group
    where:
      exists:
        from: group.cases
        as: item
        where:
          exists:
            from: item.operations
            as: op
            where:
              exists:
                from: op.arguments
                as: arg
                where:
                  exists:
                    from: op.results
                    as: res
                    where:
                      fact: [flows_to, res, arg]
  witness: case_matrix
  risk: Reverse flow probe.
  advice: None.
- id: F_CROSS
  title: Cross-case flows_to in ` + scope + `
  scope: ` + scope + `
  severity: low
  claim: cannot_fail
  select:
    from: ` + rootField + `
    as: group
    where:
      exists:
        from: group.pairs
        as: pair
        where:
          exists:
            from: pair.left.operations
            as: lop
            where:
              exists:
                from: pair.right.operations
                as: rop
                where:
                  exists:
                    from: lop.arguments
                    as: arg
                    where:
                      exists:
                        from: rop.results
                        as: res
                        where:
                          fact: [flows_to, arg, res]
  witness: case_matrix
  risk: Cross-case flow probe.
  advice: None.
`
		}

		// 1. Family scope: two sibling tests in the same file.
		famPlan, err := query.Compile([]query.Source{{Name: "fam.yaml", Data: []byte(ruleYAML("family", "families"))}}, Registry())
		if err != nil {
			t.Fatalf("compile family rules: %v", err)
		}
		famIdx := &graph.Index{}
		if err := famIdx.Add("test_fam.py", []byte("def f(v):\n    return v + 1\n\ndef test_a():\n    x = 1\n    y = f(x)\n    assert y == 2\ndef test_b():\n    x = 3\n    y = f(x)\n    assert y == 4\n")); err != nil {
			t.Fatal(err)
		}
		famTests := famIdx.Lowerer(nil)("test_fam.py")
		if len(famTests) != 2 {
			t.Fatalf("expected 2 family tests, got %d", len(famTests))
		}
		fa := newArena()
		famNode := fa.family(famTests)
		famRes := famPlan.Eval("family", fields{"families": []*node{famNode}}, fa.fact)
		gotFam := map[string]int{}
		for _, m := range famRes.Matches {
			gotFam[m.Rule.ID]++
		}
		if gotFam["F_POS"] != 1 || gotFam["F_REV"] != 0 || gotFam["F_CROSS"] != 0 {
			t.Fatalf("family scope flows_to matches = %v, want F_POS=1 F_REV=0 F_CROSS=0", gotFam)
		}

		// 2. Table scope: parametrized test rows sharing one declaration span.
		tblPlan, err := query.Compile([]query.Source{{Name: "tbl.yaml", Data: []byte(ruleYAML("table", "tables"))}}, Registry())
		if err != nil {
			t.Fatalf("compile table rules: %v", err)
		}
		tblIdx := &graph.Index{}
		tblSrc := "import pytest\n\ndef f(v):\n    return v + 1\n\n@pytest.mark.parametrize('x,want', [(1, 2), (3, 4)])\ndef test_row(x, want):\n    y = f(x)\n    assert y == want\n"
		if err := tblIdx.Add("test_tbl.py", []byte(tblSrc)); err != nil {
			t.Fatal(err)
		}
		tblTests := tblIdx.Lowerer(nil)("test_tbl.py")
		if len(tblTests) < 2 {
			t.Fatalf("expected >=2 table rows, got %d", len(tblTests))
		}
		ta := newArena()
		tblNode := ta.family(tblTests)
		tblRes := tblPlan.Eval("table", fields{"tables": []*node{tblNode}}, ta.fact)
		gotTbl := map[string]int{}
		for _, m := range tblRes.Matches {
			gotTbl[m.Rule.ID]++
		}
		if gotTbl["F_POS"] != 1 || gotTbl["F_REV"] != 0 || gotTbl["F_CROSS"] != 0 {
			t.Fatalf("table scope flows_to matches = %v, want F_POS=1 F_REV=0 F_CROSS=0", gotTbl)
		}
	})

	t.Run("isolated_result_eager_prior_ancestor_vs_deferred_capture", func(t *testing.T) {
		evalIsolated := func(t *testing.T, path, src, opName string) query.Truth {
			t.Helper()
			idx := &graph.Index{}
			if err := idx.Add(path, []byte(src)); err != nil {
				t.Fatal(err)
			}
			tests := idx.Lowerer(nil)(path)
			if len(tests) != 1 {
				t.Fatalf("expected 1 test, got %d", len(tests))
			}
			gt := tests[0]
			a := newArena()
			a.wrap(gt)
			var target *graph.Value
			for _, op := range gt.Operations {
				if op.Name == opName && len(op.Results) > 0 {
					target = op.Results[0]
					break
				}
			}
			if target == nil {
				t.Fatalf("operation %q not found in %+v", opName, gt.Operations)
			}
			return a.isolatedResult(&observation{test: gt, result: target})
		}

		// Eager prior check on a proven dataflow ancestor of v (pr -> await pr):
		// isolatedResult stays True (independent of v).
		if got := evalIsolated(t, "eager.test.ts",
			"import { expect, test } from 'vitest';\ntest('t', async () => {\n  const pr = schema.parse(Promise.resolve('a'));\n  expect(pr).toBeInstanceOf(Promise);\n  const r = await pr;\n  expect(r).toContain('a');\n});\n",
			"await",
		); got != query.True {
			t.Fatalf("eager prior ancestor check isolatedResult = %s, want True", got)
		}

		// Unrelated lambda elsewhere in the test must NOT cause an unrelated
		// check to withhold isolatedResult.
		if got := evalIsolated(t, "test_unrelated_lambda.py",
			"def test_t():\n    unused = lambda: 1\n    assert parse(2) == 4\n    r = compute('a')\n    assert 'a' in r\n",
			"compute",
		); got != query.True {
			t.Fatalf("unrelated lambda check isolatedResult = %s, want True", got)
		}

		// Deferred lambda defined BEFORE r and invoked AFTER membership:
		// callee binding flows into fn(), so isolatedResult stays Unknown.
		if got := evalIsolated(t, "test_deferred_lambda.py",
			"def test_t():\n    fn = lambda: r\n    r = compute('a')\n    assert 'a' in r\n    assert fn() == 'a!'\n",
			"compute",
		); got != query.Unknown {
			t.Fatalf("deferred lambda check isolatedResult = %s, want Unknown", got)
		}

		// Nested def (Kind == "closure") defined BEFORE r and invoked AFTER membership:
		// callee binding flows into read_r(), so isolatedResult stays Unknown.
		if got := evalIsolated(t, "test_deferred_def.py",
			"def test_t():\n    def read_r():\n        return r\n    r = compute('a')\n    assert 'a' in r\n    assert read_r() == 'a!'\n",
			"compute",
		); got != query.Unknown {
			t.Fatalf("deferred nested def check isolatedResult = %s, want Unknown", got)
		}

		// Inline deferred capture passed into a check operand: isolatedResult stays Unknown.
		if got := evalIsolated(t, "test_deferred_inline.py",
			"def test_t():\n    r = compute('a')\n    assert 'a' in r\n    assert check(lambda: r) == 'a!'\n",
			"compute",
		); got != query.Unknown {
			t.Fatalf("inline deferred capture check isolatedResult = %s, want Unknown", got)
		}

		// Verify through the public observe(..., "membership") path:
		// unrelated lambda emits a witness; deferred capture withholds.
		checkObserve := func(t *testing.T, path, src string) (answer, bool) {
			t.Helper()
			idx := &graph.Index{}
			if err := idx.Add(path, []byte(src)); err != nil {
				t.Fatal(err)
			}
			gt := idx.Lowerer(nil)(path)[0]
			a := newArena()
			a.wrap(gt)
			var obs *observation
			for _, op := range gt.Operations {
				if op.Name == "compute" && len(op.Results) > 0 {
					var checks []*graph.Check
					for _, c := range gt.Checks {
						if len(c.Operands) > 0 && graph.SameView(c.Operands[0], op.Results[0]) {
							checks = append(checks, c)
						}
					}
					obs = &observation{test: gt, result: op.Results[0], checks: checks}
					break
				}
			}
			if obs == nil {
				t.Fatalf("observation for compute not found")
			}
			return a.observe(obs, "membership")
		}
		if _, ok := checkObserve(t, "test_obs_unrelated.py",
			"def test_t():\n    unused = lambda: 1\n    assert parse(2) == 4\n    r = compute('a')\n    assert 'a' in r\n",
		); !ok {
			t.Fatalf("public observation path with unrelated lambda must still emit membership witness")
		}
		if wit, ok := checkObserve(t, "test_obs_deferred.py",
			"def test_t():\n    fn = lambda: r\n    r = compute('a')\n    assert 'a' in r\n    assert fn() == 'a!'\n",
		); ok {
			t.Fatalf("public observation path with deferred capture must withhold witness, got %+v", wit)
		}
	})

	t.Run("checked_operations_matches_slice_union_and_preserves_incomplete_three_valued_truth", func(t *testing.T) {
		probeYAML := `schema: thinmint.rules/v1
rules:
- id: CO_IN
  title: Operation in checked_operations
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.operations
    as: op
    where:
      fact: [contains, test.checked_operations, op]
  witness: source_span
  risk: Probe.
  advice: None.
- id: CO_OUT
  title: Operation absent from checked_operations
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.operations
    as: op
    where:
      not:
        fact: [contains, test.checked_operations, op]
  witness: source_span
  risk: Probe.
  advice: None.
`
		plan, err := query.Compile([]query.Source{{Name: "co.yaml", Data: []byte(probeYAML)}}, Registry())
		if err != nil {
			t.Fatalf("compile probe: %v", err)
		}

		// 1. Complete source: checked_operations equals the exact union of check slices;
		// present op matches CO_IN (True), absent op matches CO_OUT (not False == True).
		idxComplete := &graph.Index{}
		if err := idxComplete.Add("prod.py", []byte("def a(x):\n    return x + 1\ndef b(x):\n    return x * 2\n")); err != nil {
			t.Fatal(err)
		}
		if err := idxComplete.Add("test_co.py", []byte("from prod import a, b\ndef test_complete():\n    u = a(1)\n    v = b(2)\n    assert v == 4\n")); err != nil {
			t.Fatal(err)
		}
		gtComplete := idxComplete.Lowerer(nil)("test_co.py")[0]
		ac := newArena()
		rootC := ac.wrap(gtComplete)
		unionSet := map[*node]bool{}
		for _, cn := range rootC.Fields["checks"].([]*node) {
			for _, opn := range cn.Fields["slice"].(*node).Fields["operations"].([]*node) {
				unionSet[opn] = true
			}
		}
		gotChecked := rootC.Fields["checked_operations"].([]*node)
		if len(gotChecked) != len(unionSet) {
			t.Fatalf("complete checked_operations len=%d, want union len=%d", len(gotChecked), len(unionSet))
		}
		for _, opn := range gotChecked {
			if !unionSet[opn] {
				t.Fatalf("unexpected op %v in checked_operations not in check slice union", opn)
			}
		}
		resC := plan.Eval("test", fields{"test": rootC}, ac.fact)
		gotIn, gotOut := 0, 0
		for _, m := range resC.Matches {
			switch m.Rule.ID {
			case "CO_IN":
				gotIn++
			case "CO_OUT":
				gotOut++
			}
		}
		if gotIn != 1 || gotOut != 1 {
			t.Fatalf("complete source CO_IN=%d CO_OUT=%d, want 1 and 1", gotIn, gotOut)
		}

		// 2. Incomplete coverage (!ChecksClosed via unresolved call):
		// known member still evaluates True (CO_IN matches), while absent member
		// evaluates Unknown (neither CO_IN nor CO_OUT matches!).
		idxInc := &graph.Index{}
		if err := idxInc.Add("prod.py", []byte("def a(x):\n    return x + 1\ndef b(x):\n    return x * 2\n")); err != nil {
			t.Fatal(err)
		}
		if err := idxInc.Add("test_inc.py", []byte("from prod import a, b\ndef test_incomplete():\n    u = a(1)\n    v = b(2)\n    mystery(u)\n    assert v == 4\n")); err != nil {
			t.Fatal(err)
		}
		gtInc := idxInc.Lowerer(nil)("test_inc.py")[0]
		ai := newArena()
		rootI := ai.wrap(gtInc)
		if !rootI.Incomplete["checked_operations"] {
			t.Fatalf("expected checked_operations to be marked incomplete when checks are not closed")
		}
		resI := plan.Eval("test", fields{"test": rootI}, ai.fact)
		incIn, incOut := 0, 0
		for _, m := range resI.Matches {
			switch m.Rule.ID {
			case "CO_IN":
				incIn++
			case "CO_OUT":
				incOut++
			}
		}
		if incIn != 1 || incOut != 0 {
			t.Fatalf("incomplete source CO_IN=%d CO_OUT=%d, want CO_IN=1 (known member True) and CO_OUT=0 (absent member Unknown)", incIn, incOut)
		}
	})
}
