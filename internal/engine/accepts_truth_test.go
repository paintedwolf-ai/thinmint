package engine

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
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
		idx := index.New(nil, nil)
		var testPath string
		for p, body := range files {
			if err := idx.Add(p, []byte(body)); err != nil {
				t.Fatalf("idx.Add(%s): %v", p, err)
			}
		}
		open := idx.Open()
		for p := range files {
			if open.Code(p, true).Tests {
				testPath = p
			}
		}
		tests, readErr := open.Tests(testPath, graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(tests) != 1 {
			t.Fatalf("expected 1 test in %s, got %d", testPath, len(tests))
		}
		a := newArena()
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

	// A failing use outside the checks is a replay gap, not a rejecting assertion.
	if got := evalRule(t, "NegEmpty", map[string]string{
		"prod.py":      prodTag,
		"test_case.py": "from prod import tag\ndef test_a():\n    out = tag('a')\n    out[0]\n    assert 'bad' not in out\n",
	}); got != query.Unknown {
		t.Fatalf("empty candidate with indexed use: want unknown, got %s", got)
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

func TestNonemptyReplay(t *testing.T) {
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
}

func testedOperation(t *testing.T, files map[string]string, testFile, opName string) (*arena, *graph.Test, *graph.Operation) {
	t.Helper()
	idx := index.New(nil, nil)
	for path, src := range files {
		if err := idx.Add(path, []byte(src)); err != nil {
			t.Fatalf("index %s: %v", path, err)
		}
	}
	open := idx.Open()

	tests, readErr := open.Tests(testFile, graph.FileLimit)
	if readErr != nil {
		t.Fatal(readErr)
	}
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
	return a, gt, target
}

func TestReplayWithholdsOpaqueReachAndHandlesNegatedTypes(t *testing.T) {
	replayCase := func(t *testing.T, files map[string]string, testFile, opName string) (answer, bool) {
		t.Helper()
		a, gt, target := testedOperation(t, files, testFile, opName)
		proof, ok := replayAlternativeForTests(a, gt, []*graph.Test{gt}, target.Results[0])
		return proof.first, ok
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
				{Kind: "type", Accepts: graph.TextDomain, Operands: []*graph.Value{subj, {Kind: "text", Raw: `"str"`}}},
				{Kind: "equal", Operands: []*graph.Value{unk, {Kind: "text", Raw: `"n1!"`}}},
			},
			Paths: []*graph.Path{{}},
		}
		a := newArena()
		a.wrap(gt)
		if ans, ok := replayAlternativeForTests(a, gt, []*graph.Test{gt}, subj); ok {
			t.Fatalf("explicit unknown operand must withhold replay witness, got %+v", ans)
		}
	})

	t.Run("unresolved_await_does_not_prove_fulfillment", func(t *testing.T) {
		ans, ok := replayCase(t, map[string]string{
			"case.test.ts": "import { expect, test } from 'vitest';\ntest('t', async () => {\n  const pr = schema.parse(Promise.resolve({ name: 'Bobby' }));\n  expect(pr).toBeInstanceOf(Promise);\n  const result = await pr;\n  expect(typeof result).toBe('object');\n  expect(typeof result.name).toBe('string');\n});\n",
		}, "case.test.ts", "schema.parse")
		if ok {
			t.Fatalf("unresolved producer admitted %+v", ans)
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

func TestCallAndGuardEvidence(t *testing.T) {
	t.Run("fallible_uses_graph_totality_not_purity_alone", func(t *testing.T) {
		a := newArena()
		pureNonTotal := &graph.Operation{Name: "ENV.fetch", Pure: true, Total: false}
		unknownOp := &graph.Operation{Name: "load_config", Unknown: true}
		totalOp := &graph.Operation{Name: "pure_fn", Pure: true, Total: true, Target: "lib.py::pure_fn"}
		mockOp := &graph.Operation{Name: "mock.setup", Setup: true}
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

	t.Run("production_preserves_unknown", func(t *testing.T) {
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
	})
	t.Run("opposite branches require a shared guard", func(t *testing.T) {
		a := newArena()
		guard := &graph.Value{Kind: "id", Raw: "ready"}
		other := *guard
		then := a.wrap(&graph.Path{Guard: guard, TookThen: true})
		for path, want := range map[*graph.Path]query.Truth{
			{Guard: guard}:                 query.True,
			{Guard: guard, TookThen: true}: query.False,
			{Guard: &other}:                query.False,
			{}:                             query.Unknown,
			{GuardIncomplete: true}:        query.Unknown,
			{Guard: guard, Merged: true}:   query.Unknown,
		} {
			item := a.wrap(path)
			if got := a.fact("opposite_branches", []any{then, item}); got != want {
				t.Errorf("guard %v took then %v: got %v, want %v", path.Guard, path.TookThen, got, want)
			}
			decided := query.Unknown
			if path.Guard == nil && !path.GuardIncomplete {
				decided = query.True
			}
			if got := a.fact("branches_decided", []any{item}); got != decided {
				t.Errorf("guard %v incomplete %v: got %v, want %v", path.Guard, path.GuardIncomplete, got, decided)
			}
		}
	})
	t.Run("guard conflict depends on selected side and input", func(t *testing.T) {
		a := newArena()
		x := &graph.Value{Kind: "result"}
		x.Origin = &graph.Operation{Results: []*graph.Value{x}}
		two := &graph.Value{Kind: "number", Raw: "2"}
		guard := &graph.Value{Kind: "expression", Name: "!=", Args: []*graph.Value{x, two}}
		check := &graph.Check{Kind: "equal", Operands: []*graph.Value{two, x}}
		not := &graph.Value{Kind: "expression", Name: "!", Args: []*graph.Value{guard}}
		for path, want := range map[*graph.Path]query.Truth{
			{Guard: guard, TookThen: true}:       query.True,
			{Guard: guard}:                       query.False,
			{Guard: not, TookThen: true}:         query.False,
			{Guard: not}:                         query.True,
			{Guard: &graph.Value{Unknown: true}}: query.Unknown,
			{Guard: guard, Unknown: true}:        query.Unknown,
		} {
			if got := a.fact("guard_conflict", []any{a.wrap(check), a.wrap(path)}); got != want {
				t.Errorf("guard %v, took then %v: got %v, want %v", path.Guard, path.TookThen, got, want)
			}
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
		idxComplete := index.New(nil, nil)
		if err := idxComplete.Add("prod.py", []byte("def a(x):\n    return x + 1\ndef b(x):\n    return x * 2\n")); err != nil {
			t.Fatal(err)
		}
		if err := idxComplete.Add("test_co.py", []byte("from prod import a, b\ndef test_complete():\n    u = a(1)\n    v = b(2)\n    assert v == 4\n")); err != nil {
			t.Fatal(err)
		}
		lowered, readErr := idxComplete.Open().Tests("test_co.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		gtComplete := lowered[0]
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
		idxInc := index.New(nil, nil)
		if err := idxInc.Add("prod.py", []byte("def a(x):\n    return x + 1\ndef b(x):\n    return x * 2\n")); err != nil {
			t.Fatal(err)
		}
		if err := idxInc.Add("test_inc.py", []byte("from prod import a, b\ndef test_incomplete():\n    u = a(1)\n    v = b(2)\n    mystery(u)\n    assert v == 4\n")); err != nil {
			t.Fatal(err)
		}
		lowered, readErr = idxInc.Open().Tests("test_inc.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		gtInc := lowered[0]
		ai := newArena()
		rootI := ai.wrap(gtInc)
		if !rootI.Incomplete("checked_operations") {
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

// A result depends on its input within the same revision only.
func TestRevisionCaseFlow(t *testing.T) {
	const rule = `schema: thinmint.rules/v1
rules:
- id: Flow
  title: Compare call results
  scope: change
  severity: low
  claim: admits
  select:
    from: change.pairs
    as: pair
    where:
      all:
      - fact: [same, before, change.before]
      - fact: [same, after, change.after]
      - exists:
          from: before.operations
          as: op
          where:
            exists:
              from: op.arguments
              as: arg
              where:
                exists:
                  from: %s
                  as: call
                  where:
                    exists:
                      from: call.results
                      as: res
                      where:
                        fact: [flows_to, %s]
  witness: revision_pair
  risk: The checked input changed.
  advice: Review the earlier input.
`
	trial := func(input string) *graph.Test {
		idx := index.New(nil, nil)
		if err := idx.Add("lib.py", []byte("def allowed(n): return n!=0\n")); err != nil {
			t.Fatal(err)
		}
		if err := idx.Add("test_f.py", []byte("from lib import allowed\ndef test_it(): assert allowed("+input+")==True\n")); err != nil {
			t.Fatal(err)
		}
		tests, readErr := idx.Open().Tests("test_f.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(tests) != 1 || len(tests[0].Checks) != 1 {
			t.Fatalf("expected one test with one check, got %v", tests)
		}
		return tests[0]
	}
	before := trial("1")
	for _, tc := range []struct {
		input, source, order string
		want                 int
	}{
		{"2", "before.operations", "arg, res", 1},
		{"1", "after.operations", "arg, res", 0},
		{"2", "before.operations", "res, arg", 0},
		{"2", "after.operations", "arg, res", 0},
	} {
		plan, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(fmt.Sprintf(rule, tc.source, tc.order))}}, Registry())
		if err != nil {
			t.Fatal(err)
		}
		a := newArena()
		result := plan.Eval("change", a.revision(&change{before: before, after: trial(tc.input)}), a.fact)
		if len(result.Matches) != tc.want || result.Unknown != 0 || len(result.Cuts) > 0 {
			t.Errorf("%+v: got %+v", tc, result)
		}
	}
}
