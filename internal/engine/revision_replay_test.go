package engine

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRevisionQueriesUnderNegation(t *testing.T) {
	const source = `schema: thinmint.rules/v1
rules:
  - id: Rejects
    title: Rejects this value
    scope: change
    severity: low
    claim: cannot_fail
    select:
      from: before.checks
      as: item
      where:
        not:
          fact: [accepts_after, change, item.expected]
    witness: revision_pair
    risk: A former boundary fails.
    advice: Check the boundary.
  - id: Retained
    title: No removed checks
    scope: change
    severity: low
    claim: cannot_fail
    select:
      from: change.pairs
      as: pair
      where:
        all:
          - complete: before
          - complete: after
          - none:
              from: change.removed
              as: prior
              where: {fact: [same, prior, prior]}
    witness: revision_pair
    risk: An earlier check remains in force.
    advice: Verify that the edit preserves the original constraints.
  - id: NoAlternative
    title: No alternative
    scope: change
    severity: low
    claim: cannot_fail
    select:
      from: before.checks
      as: item
      where:
        all:
          - complete: before
          - complete: after
          - not:
              exists:
                from: change.values
                as: v
                where:
                  fact: [accepts_after, change, v]
    witness: revision_pair
    risk: No newly admitted value.
    advice: Check the boundary.
`
	plan, err := query.Compile([]query.Source{{Name: "revision.yaml", Data: []byte(source)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	read := func(checks string) *graph.Test {
		idx := index.New(nil, nil)
		if err := idx.Add("score.py", []byte("def score(n):\n    return n+1\n")); err != nil {
			t.Fatal(err)
		}
		src := "from score import score\ndef test_value():\n    x = score(1)\n" + checks
		if err := idx.Add("test_score.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		lowered, readErr := idx.Open().Tests("test_score.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return lowered[0]
	}
	for _, tc := range []struct {
		doublings int
		truth     query.Truth
	}{{3, query.True}, {13, query.Unknown}} {
		check := strings.Repeat("    x = x + x\n", tc.doublings) + "    assert x > 0\n"
		a := newArena()
		c, known := a.delta(read(check), read(check))
		if !known || c == nil {
			t.Fatal("lost the revision pair")
		}
		tr, err := plan.TraceRule("Retained", "change", a.revision(c), a.fact)
		if err != nil || len(tr.Bindings) != 1 || tr.Bindings[0].Truth != tc.truth {
			t.Fatalf("after %d doublings: want %v, got %+v (%v)", tc.doublings, tc.truth, tr, err)
		}
	}

	test := func(use, comparison string) *graph.Test {
		return read("    _ = " + use + "\n    assert x " + comparison + " 0\n")
	}
	for _, tc := range []struct {
		use, comparison string
		want            query.Truth
	}{
		{"4 / x", ">=", query.Unknown}, {"x / 2", ">=", query.False}, {"4 / x", ">", query.True},
	} {
		a := newArena()
		c, ok := a.delta(test(tc.use, ">"), test(tc.use, tc.comparison))
		if !ok || c == nil {
			t.Fatal("missing revision")
		}
		fields := a.revision(c)
		for _, rule := range []string{"Rejects", "NoAlternative"} {
			tr, err := plan.TraceRule(rule, "change", fields, a.fact)
			if err != nil {
				t.Fatal(err)
			}
			if len(tr.Bindings) != 1 || tr.Bindings[0].Truth != tc.want {
				t.Fatalf("%s %s %s: want %v, got %+v", rule, tc.use, tc.comparison, tc.want, tr.Bindings)
			}
		}
	}

	for _, tc := range []struct {
		name, before, after string
		want                query.Truth
	}{
		{"independent", "    assert score(2) == 3\n    assert x == 2\n", "    assert score(2) == 3\n    assert x > 0\n", query.Unknown},
		{"unsupported", "    assert x == 2\n", "    assert isinstance(x, int)\n", query.Unknown},
		{"bounded", strings.Repeat("    assert x >= 0\n", 50) + "    assert x == 2\n", "    assert x >= 0\n", query.Unknown},
		{"incomparable", "    assert x == 2\n", "    assert x == 3\n", query.True},
		{"equivalent", "    assert x >= 1\n", "    assert x > 0\n", query.True},
		{"weaker", "    assert x == 2\n", "    assert x > 0\n", query.False},
	} {
		a := newArena()
		before := read(tc.before)
		c, ok := a.delta(before, read(tc.after))
		if !ok || c == nil || len(c.removed) == 0 {
			t.Fatalf("%s lost the removed check", tc.name)
		}
		tr, err := plan.TraceRule("NoAlternative", "change", a.revision(c), a.fact)
		if err != nil {
			t.Fatal(err)
		}
		if len(tr.Bindings) != len(before.Checks) {
			t.Errorf("%s: got %d bindings for %d before checks: %+v", tc.name, len(tr.Bindings), len(before.Checks), tr.Bindings)
		}
		for i, b := range tr.Bindings {
			if b.Truth != tc.want {
				t.Errorf("%s: binding[%d] = %v, want %v", tc.name, i, b.Truth, tc.want)
			}
		}
	}

	// Same-subject distinct-bound checks must preserve per-check identity and
	// distinct verdicts regardless of source order; separate-subject near miss
	// stays Unknown.
	for _, tc := range []struct {
		name      string
		before    string
		after     string
		wantKinds []string
		wantTruth []query.Truth
	}{
		{
			name:      "same_subject_lower_then_upper",
			before:    "    assert x >= 1\n    assert x <= 3\n",
			after:     "    assert x > 1\n",
			wantKinds: []string{"ge", "le"},
			wantTruth: []query.Truth{query.True, query.False},
		},
		{
			name:      "same_subject_upper_then_lower",
			before:    "    assert x <= 3\n    assert x >= 1\n",
			after:     "    assert x > 1\n",
			wantKinds: []string{"le", "ge"},
			wantTruth: []query.Truth{query.False, query.True},
		},
		{
			name:      "separate_subjects_unknown",
			before:    "    y = score(2)\n    assert x >= 1\n    assert y <= 3\n",
			after:     "    assert x > 1\n",
			wantKinds: []string{"ge", "le"},
			wantTruth: []query.Truth{query.Unknown, query.Unknown},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newArena()
			before := read(tc.before)
			after := read(tc.after)
			if len(before.Checks) != 2 || before.Checks[0] == before.Checks[1] {
				t.Fatalf("expected 2 distinct checks, got %d", len(before.Checks))
			}
			c, ok := a.delta(before, after)
			if !ok || c == nil {
				t.Fatal("missing revision")
			}
			tr, err := plan.TraceRule("Rejects", "change", a.revision(c), a.fact)
			if err != nil {
				t.Fatal(err)
			}
			if tr.BindingsTruncated || tr.BudgetExhausted || tr.Incomplete {
				t.Fatalf("unexpected trace limits: truncated=%v budget=%v incomplete=%v", tr.BindingsTruncated, tr.BudgetExhausted, tr.Incomplete)
			}
			if len(tr.Bindings) != 2 {
				t.Fatalf("got %d bindings, want 2", len(tr.Bindings))
			}
			seen := map[*graph.Check]bool{}
			for i, b := range tr.Bindings {
				ck, ok := b.Subject.Data.(*graph.Check)
				if !ok || ck == nil {
					t.Fatalf("binding[%d] subject is not *graph.Check: %T", i, b.Subject.Data)
				}
				if seen[ck] {
					t.Fatalf("duplicate check identity %p across bindings", ck)
				}
				seen[ck] = true
				if ck != before.Checks[i] || ck.Kind != tc.wantKinds[i] {
					t.Errorf("binding[%d]: check=(%p, %q), want (%p, %q)", i, ck, ck.Kind, before.Checks[i], tc.wantKinds[i])
				}
				if b.Truth != tc.wantTruth[i] {
					t.Errorf("binding[%d] (%s): truth=%v, want %v", i, ck.Kind, b.Truth, tc.wantTruth[i])
				}
			}
		})
	}
}

func TestRevisionReceiversAndPolarity(t *testing.T) {
	read := func(assertions string) *graph.Test {
		idx := index.New(nil, nil)
		if err := idx.Add("nodes.py", []byte("class Node:\n    value = 1\n    def __init__(self, key):\n        self.key = key\n        self.parent = self\ndef node(key): return Node(key)\nlevel = -1.0\ndef sample():\n    global level\n    level = -level\n    return level\n")); err != nil {
			t.Fatal(err)
		}
		src := "from nodes import node, sample\ndef test_value():\n    " + assertions + "\n"
		if err := idx.Add("test_nodes.py", []byte(src)); err != nil {
			t.Fatal(err)
		}
		lowered, readErr := idx.Open().Tests("test_nodes.py", graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		return lowered[0]
	}
	for _, d := range []int{2, 32} {
		chain := strings.Repeat(".parent", d) + ".value == 1"
		before, after := read("assert node(1)"+chain), read("assert node(2)"+chain)
		if len(before.Checks) != 1 || len(after.Checks) != 1 || !before.ChecksClosed() || !after.ChecksClosed() {
			t.Fatalf("missing check at depth %d", d)
		}
		c, known := newArena().delta(before, after)
		if !known || c == nil || len(c.removed) != 1 || len(c.added) != 1 {
			t.Fatalf("failed to distinguish receivers at depth %d", d)
		}
	}
	for _, expr := range []string{"n.value - 1", "n.value + 2"} {
		check := func(term string) *graph.Test { return read("n = node(1)\n    assert " + term + " > 0") }
		c, known := newArena().delta(check("n.value + 1"), check(expr))
		if !known || c == nil || len(c.removed) != 1 || len(c.added) != 1 {
			t.Errorf("failed to distinguish operator and literal in %s", expr)
		}
	}
	positive := "assert sample() > 0.0"
	negative := "assert not (sample() > 0.0)"
	for _, before := range []string{positive + "\n    " + negative, "sample()\n    " + negative + "\n    " + positive} {
		c, known := newArena().delta(read(before), read(positive))
		if !known || c == nil || len(c.removed) != 1 || len(c.added) != 0 || c.removed[0].Variant != "negated" {
			t.Fatalf("wrong removal for %q: %+v", before, c)
		}
	}
}

func TestTargetIdentityAcrossRevisions(t *testing.T) {
	const source = `schema: thinmint.rules/v1
rules:
- id: Changed
  title: Changed target
  scope: change
  severity: low
  claim: admits
  select:
    from: change.pairs
    as: pair
    where:
      exists:
        from: before.operations
        as: old
        where:
          exists:
            from: after.operations
            as: new
            where: {not: {fact: [same_target, old, new]}}
  witness: revision_pair
  risk: The test may exercise a different function.
  advice: Check which call the test makes.
`
	plan, err := query.Compile([]query.Source{{Name: "calls.yaml", Data: []byte(source)}}, Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"go", "py"} {
		read := func(prefix, name string) *graph.Test {
			path := "test_read.py"
			decl := "def " + name + "(x): return x+1\n"
			files := map[string]string{"lib.py": prefix + decl, path: "from lib import " + name + "\ndef test_read(): assert " + name + "(1)==2\n"}
			if lang == "go" {
				path = "read_test.go"
				files = map[string]string{"read.go": "package p\n" + prefix + "func " + name + "(x int)int{return x+1}\n", path: "package p\nimport \"testing\"\nfunc TestRead(t *testing.T){ if " + name + "(1)!=2{t.Fatal()} }\n"}
			}
			idx := index.New(nil, nil)
			for file, body := range files {
				if err := idx.Add(file, []byte(body)); err != nil {
					t.Fatal(err)
				}
			}
			tests, readErr := idx.Open().Tests(path, graph.FileLimit)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if len(tests) != 1 || len(tests[0].Operations) != 1 || len(tests[0].Checks) != 1 || tests[0].Operations[0].Target == "" {
				t.Fatalf("%s: expected one resolved call and one check", path)
			}
			return tests[0]
		}
		before := read("", "bump")
		for _, after := range []*graph.Test{read("\n", "bump"), read("", "next")} {
			a := newArena()
			c, ok := a.delta(before, after)
			if !ok || c == nil {
				t.Fatal("missing revision")
			}
			roots := a.revision(c)
			x, y := a.wrap(before.Operations[0]), a.wrap(after.Operations[0])
			if a.fact("same_target", []any{x, x}) != query.True || a.fact("same_target", []any{y, y}) != query.True || a.fact("same_target", []any{x, y}) != query.Unknown {
				t.Errorf("%s: target identity should be known only within each revision", lang)
			}
			tr, err := plan.TraceRule("Changed", "change", roots, a.fact)
			if err != nil || len(tr.Bindings) != 1 || tr.Bindings[0].Truth != query.Unknown {
				t.Fatalf("%s: negated target comparison = %+v (%v)", lang, tr, err)
			}
		}
	}
}

func TestNumericLiteralReplay(t *testing.T) {
	for candidate, want := range map[string]query.Truth{
		"2": query.True, "3": query.False, "2j": query.Unknown, "2.5": query.Unknown,
	} {
		src := "def test_value():\n    x = load()\n    assert x == 2\n    assert x != " + candidate + "\n"
		a, d := traceTest(t, "test_value.py", src)
		if len(d.Checks) != 2 || len(d.Checks[1].Operands) != 2 {
			t.Fatalf("missing comparison with %s", candidate)
		}
		v := a.wrap(d.Checks[1].Operands[1])
		for _, fact := range []string{"literal", "number"} {
			if got := a.fact(fact, []any{v}); got != query.True {
				t.Errorf("%s(%s) = %v", fact, candidate, got)
			}
		}
		if got := a.fact("accepts_literal", []any{a.wrap(d.Checks[0]), v}); got != want {
			t.Errorf("replaying %s against x == 2 gave %v, want %v", candidate, got, want)
		}
	}
}

func TestTypedScalarReplay(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			op, want, input string
			result          query.Truth
		}{
			{"strictEqual", "3", "3n", query.False},
			{"strictEqual", "3n", "3", query.False},
			{"strictEqual", "3n", "3n", query.True},
			{"strictEqual", "3.0", "3", query.True},
			{"strictEqual", "'3'", "3", query.False},
			{"notStrictEqual", "0n", "0", query.True},
			{"notStrictEqual", "0", "0", query.False},
			{"equal", "3", "'3'", query.Unknown},
			{"notEqual", "3", "3n", query.Unknown},
			{"strictEqual", "3", "other()", query.Unknown},
			{"deepStrictEqual", "3n", "3", query.False},
			{"deepStrictEqual", "3", "3n", query.False},
			{"deepStrictEqual", "0n", "0", query.False},
			{"deepStrictEqual", "0", "0n", query.False},
			{"deepStrictEqual", "[3]", "[3n]", query.Unknown},
		} {
			src := "import {assert} from 'chai'; test('x', () => { const got = load(); " +
				"assert." + tc.op + "(got, " + tc.want + "); assert.strictEqual(got, " + tc.input + ") })"
			a, d := traceTest(t, "replay.test."+ext, src)
			if len(d.Checks) != 2 || len(d.Checks[1].Operands) != 2 {
				t.Fatalf("missing comparisons in %s", src)
			}
			got := a.fact("accepts_literal", []any{a.wrap(d.Checks[0]), a.wrap(d.Checks[1].Operands[1])})
			if got != tc.result {
				t.Errorf("%s %s(%s, %s) replayed as %s, want %s", ext, tc.op, tc.input, tc.want, got, tc.result)
			}
		}
	}
}

func TestOrdinaryNumericReplay(t *testing.T) {
	for path, src := range map[string]string{
		"sample_test.go": `package p
import "testing"
func TestSample(t *testing.T) {
	x := load()
	if x != 3 { t.Fatal() }
	if x != 3.0 { t.Fatal() }
}`,
		"test_sample.py": "def test_sample():\n    x = load()\n    assert x == 3\n    assert x == 3.0\n",
	} {
		a, d := traceTest(t, path, src)
		if len(d.Checks) != 2 {
			t.Fatalf("%s: %d checks", path, len(d.Checks))
		}
		for i, c := range d.Checks {
			v := d.Checks[1-i].Operands[1]
			if got := a.fact("accepts_literal", []any{a.wrap(c), a.wrap(v)}); got != query.True {
				t.Errorf("%s: ordinary equality with %s gave %s", path, v.Raw, got)
			}
		}
	}
}

func TestRevisionGuardedCheckCoverage(t *testing.T) {
	read := func(files map[string]string, testFile string) *graph.Test {
		idx := index.New(nil, nil)
		for name, src := range files {
			if err := idx.Add(name, []byte(src)); err != nil {
				t.Fatal(err)
			}
		}
		lowered, readErr := idx.Open().Tests(testFile, graph.FileLimit)
		if readErr != nil {
			t.Fatal(readErr)
		}
		if len(lowered) != 1 {
			t.Fatalf("%s: expected 1 test, got %d", testFile, len(lowered))
		}
		return lowered[0]
	}

	pyFiles := func(body string) map[string]string {
		return map[string]string{
			"score.py":      "import sys\ndef score(n):\n    return n + 1\ndef items():\n    return sys.argv[1:]\ndef others():\n    return sys.argv[2:]\n",
			"test_score.py": "from sys import flags\nfrom score import score, items, others\ndef test_case():\n    res = score(1)\n" + body,
		}
	}

	pyCases := []struct {
		name          string
		before        string
		after         string
		wantUncertain bool
	}{
		{
			name:          "py_guarded_with_sibling",
			before:        "    assert res != 0\n    assert res == 2\n",
			after:         "    assert res != 0\n    if flags.quiet:\n        assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_duplicated_both_branches",
			before:        "    assert res == 2\n",
			after:         "    if flags.quiet:\n        assert res == 2\n    else:\n        assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_always_true_guard",
			before:        "    assert res == 2\n",
			after:         "    if True:\n        assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_dead_bypass_guard",
			before:        "    assert res == 2\n",
			after:         "    if False:\n        return\n    assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_renamed_guard_different_field",
			before:        "    if flags.quiet:\n        assert res == 2\n",
			after:         "    if flags.optimize:\n        assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_true_rename_local_alias",
			before:        "    flag = flags.quiet\n    if flag:\n        assert res == 2\n",
			after:         "    enabled = flags.quiet\n    if enabled:\n        assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_narrowed_guard",
			before:        "    if flags.quiet:\n        assert res == 2\n",
			after:         "    if flags.quiet and flags.optimize:\n        assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_rewritten_guard_before_branch",
			before:        "    flag = flags.quiet\n    if flag:\n        assert res == 2\n",
			after:         "    flag = flags.quiet\n    flag = flags.optimize\n    if flag:\n        assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_unchanged_guard",
			before:        "    if flags.quiet:\n        assert res == 2\n",
			after:         "    if flags.quiet:\n        assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_unchanged_early_return",
			before:        "    if flags.quiet:\n        return\n    assert res == 2\n",
			after:         "    if flags.quiet:\n        return\n    assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_new_early_return_with_sibling_above",
			before:        "    assert res != 0\n    assert res == 2\n",
			after:         "    assert res != 0\n    if flags.quiet:\n        return\n    assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_same_check_twice_one_guarded",
			before:        "    assert res == 2\n    assert res == 2\n",
			after:         "    assert res == 2\n    if flags.quiet:\n        assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_removed_guard",
			before:        "    if flags.quiet:\n        assert res == 2\n",
			after:         "    assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_loop_empty_input",
			before:        "    assert res == 2\n",
			after:         "    for _item in items():\n        assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_loop_empty_input_with_sibling",
			before:        "    assert res != 0\n    assert res == 2\n",
			after:         "    assert res != 0\n    for _item in items():\n        assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_nested_guard_changed_inner",
			before:        "    if flags.quiet:\n        if flags.optimize:\n            pass\n        else:\n            assert res == 2\n",
			after:         "    if flags.quiet:\n        if flags.debug:\n            pass\n        else:\n            assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_guard_then_loop_changed_iterable",
			before:        "    if flags.quiet:\n        for _item in items():\n            assert res == 2\n",
			after:         "    if flags.quiet:\n        for _item in others():\n            assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_negated_guard_else_arm",
			before:        "    if flags.quiet:\n        assert res == 2\n",
			after:         "    if not flags.quiet:\n        pass\n    else:\n        assert res == 2\n",
			wantUncertain: false,
		},
		{
			name:          "py_moved_then_to_else",
			before:        "    if flags.quiet:\n        assert res == 2\n",
			after:         "    if flags.quiet:\n        pass\n    else:\n        assert res == 2\n",
			wantUncertain: true,
		},
		{
			name:          "py_elif_guard_dependency_changed",
			before:        "    if flags.quiet:\n        pass\n    elif flags.optimize:\n        assert res == 2\n",
			after:         "    if flags.debug:\n        pass\n    elif flags.optimize:\n        assert res == 2\n",
			wantUncertain: true,
		},
	}

	type surfaceCase struct {
		name          string
		testFile      string
		before        map[string]string
		after         map[string]string
		wantUncertain bool
	}

	cases := make([]surfaceCase, 0, len(pyCases)+10)
	for _, tc := range pyCases {
		cases = append(cases, surfaceCase{
			name:          tc.name,
			testFile:      "test_score.py",
			before:        pyFiles(tc.before),
			after:         pyFiles(tc.after),
			wantUncertain: tc.wantUncertain,
		})
	}

	goFiles := func(body string) map[string]string {
		return map[string]string{
			"prod.go":      "package p\nvar quiet bool\nfunc score(n int) int { return n + 1 }\n",
			"case_test.go": "package p\nimport \"testing\"\nfunc TestCase(t *testing.T) {\n    res := score(1)\n" + body + "}\n",
		}
	}
	jsFiles := func(body string) map[string]string {
		return map[string]string{
			"prod.js":      "export function score(n) { return n + 1; }\nexport function quiet() { return process.argv.length > 2; }\n",
			"case.test.js": "import { score, quiet } from \"./prod.js\";\ntest(\"case\", () => {\n  const res = score(1);\n" + body + "});\n",
		}
	}
	tsFiles := func(ext, body string) map[string]string {
		return map[string]string{
			"prod.ts":          "export function score(n: number): number { return n + 1; }\nexport function quiet(): boolean { return process.argv.length > 2; }\n",
			"case.test." + ext: "import { score, quiet } from \"./prod\";\ntest(\"case\", () => {\n  const res = score(1);\n" + body + "});\n",
		}
	}
	rsFiles := func(body string) map[string]string {
		return map[string]string{
			"case.rs": "fn score(n: i32) -> i32 { n + 1 }\nfn quiet() -> bool { std::env::args().len() > 1 }\n#[test]\nfn case_test() {\n    let res = score(1);\n" + body + "}\n",
		}
	}

	cases = append(cases,
		surfaceCase{
			name:          "go_guarded_with_sibling",
			testFile:      "case_test.go",
			before:        goFiles("    if res == 0 { t.Fatal(\"zero\") }\n    if res != 2 { t.Fatal(\"bad\") }\n"),
			after:         goFiles("    if res == 0 { t.Fatal(\"zero\") }\n    if quiet { if res != 2 { t.Fatal(\"bad\") } }\n"),
			wantUncertain: true,
		},
		surfaceCase{
			name:          "go_duplicated_both_branches",
			testFile:      "case_test.go",
			before:        goFiles("    if res != 2 { t.Fatal(\"bad\") }\n"),
			after:         goFiles("    if quiet { if res != 2 { t.Fatal(\"bad\") } } else { if res != 2 { t.Fatal(\"bad\") } }\n"),
			wantUncertain: false,
		},
		surfaceCase{
			name:          "js_guarded_with_sibling",
			testFile:      "case.test.js",
			before:        jsFiles("  expect(res).not.toBe(0);\n  expect(res).toBe(2);\n"),
			after:         jsFiles("  expect(res).not.toBe(0);\n  if (quiet()) { expect(res).toBe(2); }\n"),
			wantUncertain: true,
		},
		surfaceCase{
			name:          "js_duplicated_both_branches",
			testFile:      "case.test.js",
			before:        jsFiles("  expect(res).toBe(2);\n"),
			after:         jsFiles("  if (quiet()) { expect(res).toBe(2); } else { expect(res).toBe(2); }\n"),
			wantUncertain: false,
		},
		surfaceCase{
			name:          "ts_guarded_with_sibling",
			testFile:      "case.test.ts",
			before:        tsFiles("ts", "  expect(res).not.toBe(0);\n  expect(res).toBe(2);\n"),
			after:         tsFiles("ts", "  expect(res).not.toBe(0);\n  if (quiet()) { expect(res).toBe(2); }\n"),
			wantUncertain: true,
		},
		surfaceCase{
			name:          "ts_duplicated_both_branches",
			testFile:      "case.test.ts",
			before:        tsFiles("ts", "  expect(res).toBe(2);\n"),
			after:         tsFiles("ts", "  if (quiet()) { expect(res).toBe(2); } else { expect(res).toBe(2); }\n"),
			wantUncertain: false,
		},
		surfaceCase{
			name:          "tsx_guarded_with_sibling",
			testFile:      "case.test.tsx",
			before:        tsFiles("tsx", "  expect(res).not.toBe(0);\n  expect(res).toBe(2);\n"),
			after:         tsFiles("tsx", "  expect(res).not.toBe(0);\n  if (quiet()) { expect(res).toBe(2); }\n"),
			wantUncertain: true,
		},
		surfaceCase{
			name:          "tsx_duplicated_both_branches",
			testFile:      "case.test.tsx",
			before:        tsFiles("tsx", "  expect(res).toBe(2);\n"),
			after:         tsFiles("tsx", "  if (quiet()) { expect(res).toBe(2); } else { expect(res).toBe(2); }\n"),
			wantUncertain: false,
		},
		surfaceCase{
			name:          "rs_guarded_with_sibling",
			testFile:      "case.rs",
			before:        rsFiles("    assert_ne!(res, 0);\n    assert_eq!(res, 2);\n"),
			after:         rsFiles("    assert_ne!(res, 0);\n    if quiet() { assert_eq!(res, 2); }\n"),
			wantUncertain: true,
		},
		surfaceCase{
			name:          "rs_duplicated_both_branches",
			testFile:      "case.rs",
			before:        rsFiles("    assert_eq!(res, 2);\n"),
			after:         rsFiles("    if quiet() { assert_eq!(res, 2); } else { assert_eq!(res, 2); }\n"),
			wantUncertain: false,
		},
	)

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newArena()
			before := read(tc.before, tc.testFile)
			after := read(tc.after, tc.testFile)
			c, known := a.delta(before, after)
			if !known || c == nil || c.uncertainChecks {
				t.Fatalf("expected known closed revision delta, got known=%v change=%+v", known, c)
			}
			if len(c.removed) != 0 {
				t.Fatalf("expected no removed checks, got %d", len(c.removed))
			}
			if c.uncertainValues != tc.wantUncertain {
				t.Fatalf("uncertainValues=%v, want %v", c.uncertainValues, tc.wantUncertain)
			}
			if len(after.Paths) == 0 {
				t.Fatalf("expected at least one path in after test")
			}
		})
	}

	t.Run("path_check_counts_and_t501_report", func(t *testing.T) {
		pathCounts := func(paths []*graph.Path) []int {
			out := make([]int, len(paths))
			for i, p := range paths {
				out[i] = len(p.Checks)
			}
			slices.Sort(out)
			return out
		}
		for _, tc := range []struct {
			name       string
			before     string
			after      string
			wantBefore []int
			wantAfter  []int
		}{
			{
				name:       "guarded_with_sibling",
				before:     "    assert res != 0\n    assert res == 2\n",
				after:      "    assert res != 0\n    if flags.quiet:\n        assert res == 2\n",
				wantBefore: []int{2},
				wantAfter:  []int{1, 2},
			},
			{
				name:       "duplicated_both_branches",
				before:     "    assert res == 2\n",
				after:      "    if flags.quiet:\n        assert res == 2\n    else:\n        assert res == 2\n",
				wantBefore: []int{1},
				wantAfter:  []int{1, 1},
			},
			{
				name:       "loop_empty_input",
				before:     "    assert res == 2\n",
				after:      "    for _item in items():\n        assert res == 2\n",
				wantBefore: []int{1},
				wantAfter:  []int{0, 1},
			},
		} {
			before := read(pyFiles(tc.before), "test_score.py")
			after := read(pyFiles(tc.after), "test_score.py")
			if got := pathCounts(before.Paths); !slices.Equal(got, tc.wantBefore) {
				t.Errorf("%s before path check counts = %v, want %v", tc.name, got, tc.wantBefore)
			}
			if got := pathCounts(after.Paths); !slices.Equal(got, tc.wantAfter) {
				t.Errorf("%s after path check counts = %v, want %v", tc.name, got, tc.wantAfter)
			}
		}

		// Carry the guarded case through to the T501 report and verify T501 does not
		// fire when a check moves under a guard beside a sibling assertion.
		plan := loadRevisionPlan(t)
		dir := t.TempDir()
		t.Chdir(dir)
		t.Setenv("GIT_DIR", filepath.Join(dir, ".git"))
		t.Setenv("GIT_WORK_TREE", dir)
		t.Setenv("GIT_INDEX_FILE", filepath.Join(dir, ".git", "index"))
		t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
		t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
		writeFiles := func(files map[string]string) {
			t.Helper()
			for name, body := range files {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
			}
		}
		git := func(args ...string) {
			t.Helper()
			cmd := exec.Command("git", args...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		writeFiles(pyFiles("    assert res != 0\n    assert res == 2\n"))
		git("init", "-q")
		git("config", "user.email", "test@example.com")
		git("config", "user.name", "Test")
		git("add", ".")
		git("commit", "-qm", "base")

		writeFiles(pyFiles("    assert res != 0\n    if flags.quiet:\n        assert res == 2\n"))
		report, err := Scan(plan, Options{Base: "HEAD", Severity: "low", Rules: []string{"T501"}})
		if err != nil {
			t.Fatalf("Scan(T501) on guarded case: %v", err)
		}
		if report.Run.Tests != 1 || report.Run.Checks != 2 || report.Run.Unresolved != 0 {
			t.Fatalf("guarded T501 report run = %+v, want 1 test, 2 checks, 0 unresolved", report.Run)
		}
		for _, g := range report.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T501" {
					t.Fatalf("unexpected T501 finding on guarded case: %+v", f)
				}
			}
		}
	})
}
