package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func scanTempFiles(t *testing.T, files map[string]string, rules ...string) *engine.Report {
	t.Helper()
	initFactTestRepo(t, files)
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Rules: rules, Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestFM04FM05FactsInspection(t *testing.T) {
	src := `def compute(x):
    return x + 1

def test_flow_and_unknown():
    seed = 7
    res = compute(seed)
    unknown_consumer(res)
    unrelated = 99
    assert res == 8
`
	initFactTestRepo(t, map[string]string{"test_fm04_fm05.py": src})
	rep, err := engine.InspectFacts(engine.Options{}, "test_fm04_fm05.py::test_flow_and_unknown", "", "")
	if err != nil {
		t.Fatal(err)
	}

	var sawFlowEdge, sawFlowKind, sawUnknownEntity, sawUnknownExtent, sawUnknownReachesTrue, sawUnknownReachesFalse bool
	for _, e := range rep.Entities {
		if e.Kind == "FlowEdge" {
			sawFlowEdge = true
			for _, f := range e.Facts {
				if f.Name == "flow_kind" && f.Truth == query.True {
					sawFlowKind = true
				}
			}
		}
		if e.Kind == "Unknown" {
			sawUnknownEntity = true
			for _, f := range e.Facts {
				if f.Name == "unknown_extent" && f.Arg == "call" && f.Truth == query.True {
					sawUnknownExtent = true
				}
				if f.Name == "unknown_reaches" && f.Truth == query.True {
					sawUnknownReachesTrue = true
				}
				if f.Name == "unknown_reaches" && f.Truth == query.False {
					sawUnknownReachesFalse = true
				}
			}
		}
	}
	if !sawFlowEdge || !sawFlowKind {
		t.Fatalf("expected FlowEdge entity with flow_kind=true in thinmint facts, sawFlowEdge=%v sawFlowKind=%v", sawFlowEdge, sawFlowKind)
	}
	if !sawUnknownEntity || !sawUnknownExtent || !sawUnknownReachesTrue || !sawUnknownReachesFalse {
		t.Fatalf("expected Unknown entity with extent=call and true/false reach in thinmint facts: entity=%v extent=%v true=%v false=%v",
			sawUnknownEntity, sawUnknownExtent, sawUnknownReachesTrue, sawUnknownReachesFalse)
	}
}

func TestFM04T408InertVsUnresolvedConsumer(t *testing.T) {
	files := map[string]string{
		"prod.py": `def compute(x):
    return x + 1
`,
		"test_inert_controls.py": `from prod import compute

def test_inert_positive():
    res = compute(6)
    res == 7

def test_unresolved_consumer_control():
    res = compute(6)
    unknown_consumer(res == 7)

def test_meaningful_consumer_control():
    res = compute(6)
    ok = (res == 7)
    if not ok:
        raise AssertionError("mismatch")

def test_active_check_control():
    res = compute(6)
    assert res == 7
`,
	}
	rep := scanTempFiles(t, files, "T408")
	if rep.Run.Tests != 4 {
		t.Fatalf("expected 4 discovered tests, got %d", rep.Run.Tests)
	}
	flagged := map[string]bool{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T408" {
				flagged[g.Test] = true
			}
		}
	}
	if !flagged["test_inert_positive"] {
		t.Fatalf("expected T408 on test_inert_positive, got %v", flagged)
	}
	if flagged["test_unresolved_consumer_control"] {
		t.Fatalf("T408 must not flag test_unresolved_consumer_control (value flows to unresolved call)")
	}
	if flagged["test_meaningful_consumer_control"] {
		t.Fatalf("T408 must not flag test_meaningful_consumer_control (comparison flows to branch failure)")
	}
	if flagged["test_active_check_control"] {
		t.Fatalf("T408 must not flag test_active_check_control (active assertion)")
	}
}

func TestFM05ScopedUnknownVsUnseenChecks(t *testing.T) {
	// An unknown confined to an unrelated receiver (free.mutate()) must not reach
	// box, while an unknown on box (box.mutate()) reaches box and withholds T406/T601-class findings.
	src := `class Box {
  size: number = 1;
  mutate() {}
}
function make(): Box { return new Box(); }

test("confined_to_unrelated_receiver", () => {
  const box = make();
  const free = make();
  free.mutate();
  expect(box.size).toBe(1);
});

test("reaches_checked_receiver", () => {
  const box = make();
  const free = make();
  box.mutate();
  expect(box.size).toBe(1);
});
`
	initFactTestRepo(t, map[string]string{"scope.test.ts": src})

	unrelatedRep, err := engine.InspectFacts(engine.Options{}, "scope.test.ts::confined_to_unrelated_receiver", "", "")
	if err != nil {
		t.Fatal(err)
	}
	reachedRep, err := engine.InspectFacts(engine.Options{}, "scope.test.ts::reaches_checked_receiver", "", "")
	if err != nil {
		t.Fatal(err)
	}

	unknownReachesLabel := func(rep *engine.FactReport, substr string) query.Truth {
		var valRef string
		for _, e := range rep.Entities {
			if e.Kind == "Value" && strings.Contains(e.Label, substr) {
				valRef = fmt.Sprintf("%s#%d", e.Kind, e.Index)
				break
			}
		}
		if valRef == "" {
			t.Fatalf("could not find Value matching %q in %s", substr, rep.Test)
		}
		for _, e := range rep.Entities {
			if e.Kind == "Unknown" {
				for _, f := range e.Facts {
					if f.Name == "unknown_reaches" && f.Arg == valRef {
						return f.Truth
					}
				}
			}
		}
		t.Fatalf("missing unknown_reaches for %s (%s) in %s", substr, valRef, rep.Test)
		return query.Unknown
	}

	if got := unknownReachesLabel(unrelatedRep, "box.size"); got != query.False {
		t.Fatalf("free.mutate() must not reach box.size: got %s, want False", got)
	}
	if got := unknownReachesLabel(reachedRep, "box.size"); got != query.True {
		t.Fatalf("box.mutate() must reach box.size: got %s, want True", got)
	}
}

func TestFM04SameOriginInvocationVsTarget(t *testing.T) {
	files := map[string]string{
		"prod.py": `def compute():
    return "ok"
`,
		"test_same_origin.py": `from prod import compute

def test_shared_invocation():
    a = compute()
    b = a
    assert a == b

def test_distinct_invocations_same_target():
    a = compute()
    b = compute()
    assert a == b

def test_literal_self_comparison():
    x = "ok"
    y = x
    assert x == y
`,
	}
	rep := scanTempFiles(t, files, "T406")
	if rep.Run.Tests != 3 {
		t.Fatalf("expected 3 discovered tests, got %d", rep.Run.Tests)
	}
	flagged := map[string]bool{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T406" {
				flagged[g.Test] = true
			}
		}
	}
	if !flagged["test_shared_invocation"] {
		t.Fatalf("expected T406 on test_shared_invocation (same invocation), got %v", flagged)
	}
	if flagged["test_distinct_invocations_same_target"] {
		t.Fatalf("T406 must not flag test_distinct_invocations_same_target (two separate compute() invocations)")
	}
	if !flagged["test_literal_self_comparison"] {
		t.Fatalf("expected T406 on test_literal_self_comparison (same_origin(v, v) holds even with nil Origin), got %v", flagged)
	}
}

func TestFM04SameOriginTruthTableAndNegation(t *testing.T) {
	// Verify all 5 cases of value.same_origin(a, b) AND its negation not(value.same_origin(a, b)):
	// 1. same value without origin -> True (not -> False)
	// 2. distinct values with same origin -> True (not -> False)
	// 3. distinct values with different origins -> False (not -> True)
	// 4. distinct values with one origin absent:
	//    - call result vs literal -> False (not -> True)
	//    - call result vs non-literal parameter (origin absent) -> Unknown (not -> Unknown)
	// 5. distinct values with both origins absent:
	//    - two distinct literals -> False (not -> True)
	//    - two distinct non-literal parameters -> Unknown (not -> Unknown)
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	evalPair := func(fileName, src, testName string, negated bool) query.Truth {
		t.Helper()
		ruleYAML := `schema: thinmint.rules/v1
rules:
  - id: X999
    title: probe same_origin
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        call: [value.same_origin, item.subject, item.expected]
    witness: source_span
    risk: probe
    advice: probe
`
		if negated {
			ruleYAML = `schema: thinmint.rules/v1
rules:
  - id: X999
    title: probe not same_origin
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        not:
          call: [value.same_origin, item.subject, item.expected]
    witness: source_span
    risk: probe
    advice: probe
`
		}
		ruleDir := t.TempDir()
		rulePath := filepath.Join(ruleDir, "probe.yaml")
		if err := os.WriteFile(rulePath, []byte(ruleYAML), 0o644); err != nil {
			t.Fatal(err)
		}
		initFactTestRepo(t, map[string]string{fileName: src})
		probePlan, err := compile(rulePath, false)
		if err != nil {
			t.Fatal(err)
		}
		_ = plan
		rep, err := engine.ExplainRule(probePlan, engine.Options{}, "X999", fileName+"::"+testName)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Bindings) != 1 {
			t.Fatalf("%s (neg=%v): expected 1 check binding, got %d", testName, negated, len(rep.Bindings))
		}
		return rep.Bindings[0].Truth
	}

	cases := []struct {
		file    string
		name    string
		src     string
		wantPos query.Truth
		wantNeg query.Truth
	}{
		{
			file:    "test_probe.py",
			name:    "test_same_value_no_origin",
			src:     "def test_same_value_no_origin():\n    x = 'a'\n    y = x\n    assert x == y\n",
			wantPos: query.True,
			wantNeg: query.False,
		},
		{
			file:    "probe_test.go",
			name:    "TestDistinctValuesSameOrigin",
			src:     "package p\nimport \"testing\"\nfunc pair() (string, string) { return \"a\", \"b\" }\nfunc TestDistinctValuesSameOrigin(t *testing.T) {\n\ta, b := pair()\n\tif a != b {\n\t\tt.Fatal(\"mismatch\")\n\t}\n}\n",
			wantPos: query.True,
			wantNeg: query.False,
		},
		{
			file:    "test_probe.py",
			name:    "test_different_origins",
			src:     "def f():\n    return 1\ndef test_different_origins():\n    a = f()\n    b = f()\n    assert a == b\n",
			wantPos: query.False,
			wantNeg: query.True,
		},
		{
			file:    "test_probe.py",
			name:    "test_one_origin_absent_literal",
			src:     "def f():\n    return 1\ndef test_one_origin_absent_literal():\n    a = f()\n    assert a == 1\n",
			wantPos: query.False,
			wantNeg: query.True,
		},
		{
			file:    "test_probe.py",
			name:    "test_one_origin_absent_param",
			src:     "def f():\n    return 1\ndef test_one_origin_absent_param(p):\n    a = f()\n    assert a == p\n",
			wantPos: query.Unknown,
			wantNeg: query.Unknown,
		},
		{
			file:    "test_probe.py",
			name:    "test_both_origins_absent_literals",
			src:     "def test_both_origins_absent_literals():\n    assert 'a' == 'b'\n",
			wantPos: query.False,
			wantNeg: query.True,
		},
		{
			file:    "test_probe.py",
			name:    "test_both_origins_absent_params",
			src:     "def test_both_origins_absent_params(p, q):\n    assert p == q\n",
			wantPos: query.Unknown,
			wantNeg: query.Unknown,
		},
	}

	for _, tc := range cases {
		if got := evalPair(tc.file, tc.src, tc.name, false); got != tc.wantPos {
			t.Errorf("%s: same_origin = %s, want %s", tc.name, got, tc.wantPos)
		}
		if got := evalPair(tc.file, tc.src, tc.name, true); got != tc.wantNeg {
			t.Errorf("%s: not(same_origin) = %s, want %s", tc.name, got, tc.wantNeg)
		}
	}
}

func TestFM05UnknownReachAlignment(t *testing.T) {
	// Verify Go (Test.Reached / Supports), YAML (test.reached / unknown_reaches),
	// and thinmint facts (entity Unknowns attribution) agree across:
	// 1. shared mutable binding (unknown receives projection box.a, rule checks box.b)
	// 2. independent receiver (free.mutate() vs box.size)
	// 3. shared literal (c = "ok"; unknown(wrap(c)) vs other(c))
	// 4. unrelated call arguments (unknown(a) vs b)
	// 5. construct-wide + narrow unknown (goroutine + narrow call)
	ruleYAML := `schema: thinmint.rules/v1
rules:
  - id: X998
    title: probe test.reached
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        call: [test.reached, test, item.subject]
    witness: source_span
    risk: probe
    advice: probe
`
	ruleDir := t.TempDir()
	rulePath := filepath.Join(ruleDir, "probe_reach.yaml")
	if err := os.WriteFile(rulePath, []byte(ruleYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	probePlan, err := compile(rulePath, false)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name          string
		file          string
		testName      string
		src           string
		wantYAML      query.Truth
		wantFactsAttr bool
		subjectSubstr string
	}{
		{
			name:          "shared_mutable_binding_projection",
			file:          "test_shared.py",
			testName:      "test_shared",
			src:           "def test_shared():\n    box = make()\n    unknown_call(box.a)\n    assert box.b == 1\n",
			wantYAML:      query.True,
			wantFactsAttr: true,
			subjectSubstr: "box.b",
		},
		{
			name:          "independent_receiver",
			file:          "scope.test.ts",
			testName:      "indep",
			src:           "test('indep', () => {\n  const box = make();\n  const free = make();\n  free.mutate();\n  expect(box.size).toBe(1);\n});\n",
			wantYAML:      query.False,
			wantFactsAttr: false,
			subjectSubstr: "box.size",
		},
		{
			name:          "shared_literal",
			file:          "test_lit.py",
			testName:      "test_lit",
			src:           "def wrap(s):\n    return s\ndef other(s):\n    return s\ndef test_lit():\n    c = 'ok'\n    unknown_call(wrap(c))\n    got = other(c)\n    assert got == 'ok'\n",
			wantYAML:      query.False,
			wantFactsAttr: false,
			subjectSubstr: "other(c)",
		},
		{
			name:          "unrelated_call_arguments",
			file:          "test_args.py",
			testName:      "test_args",
			src:           "def test_args():\n    a = make_a()\n    b = make_b()\n    unknown_call(a)\n    assert b == 1\n",
			wantYAML:      query.False,
			wantFactsAttr: false,
			subjectSubstr: "make_b()",
		},
		{
			name:          "construct_plus_narrow_unreached",
			file:          "construct_test.go",
			testName:      "TestConstructPlusNarrow",
			src:           "package p\nimport \"testing\"\nfunc TestConstructPlusNarrow(t *testing.T) {\n\ta := makeA()\n\tb := makeB()\n\tunknownCall(a)\n\tgo func() { _ = a }()\n\tif b != 1 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			wantYAML:      query.Unknown,
			wantFactsAttr: false,
			subjectSubstr: "makeB()",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{tc.file: tc.src})
			why, err := engine.ExplainRule(probePlan, engine.Options{}, "X998", tc.file+"::"+tc.testName)
			if err != nil {
				t.Fatal(err)
			}
			if len(why.Bindings) != 1 {
				t.Fatalf("expected 1 check binding, got %d", len(why.Bindings))
			}
			if got := why.Bindings[0].Truth; got != tc.wantYAML {
				t.Errorf("YAML test.reached = %s, want %s", got, tc.wantYAML)
			}

			frep, err := engine.InspectFacts(engine.Options{}, tc.file+"::"+tc.testName, "", "")
			if err != nil {
				t.Fatal(err)
			}
			var foundVal bool
			var hasNarrowAttr bool
			for _, e := range frep.Entities {
				if e.Kind == "Value" && strings.Contains(e.Label, tc.subjectSubstr) {
					foundVal = true
					for _, u := range e.Unknowns {
						if u.Extent == "call" || u.Extent == "variable" {
							hasNarrowAttr = true
						}
					}
					break
				}
			}
			if !foundVal {
				t.Fatalf("did not find Value %q in facts report", tc.subjectSubstr)
			}
			if hasNarrowAttr != tc.wantFactsAttr {
				t.Errorf("facts narrow unknown attribution for %q = %v, want %v", tc.subjectSubstr, hasNarrowAttr, tc.wantFactsAttr)
			}
		})
	}
}

func TestFM05ClosedChecksControls(t *testing.T) {
	// Verify test.closed_checks across:
	// (a) handle alone (note(t, "ok")) -> True
	// (b) handle + tested value (helper(t, got)) -> False (proven failure)
	// (c) unrelated receiver (free.mutate()) -> False (non-handle unknown may hold checks)
	// (d) construct unknown (goroutine) -> False (proven failure)
	ruleYAML := `schema: thinmint.rules/v1
rules:
  - id: X997
    title: probe test.closed_checks
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        call: [test.closed_checks, test]
    witness: source_span
    risk: probe
    advice: probe
`
	ruleDir := t.TempDir()
	rulePath := filepath.Join(ruleDir, "probe_closed.yaml")
	if err := os.WriteFile(rulePath, []byte(ruleYAML), 0o644); err != nil {
		t.Fatal(err)
	}
	probePlan, err := compile(rulePath, false)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name     string
		file     string
		testName string
		src      string
		want     query.Truth
	}{
		{
			name:     "handle_alone",
			file:     "handle_test.go",
			testName: "TestHandleAlone",
			src:      "package p\nimport \"testing\"\nfunc TestHandleAlone(t *testing.T) {\n\tgot := compute(1)\n\tnote(t, \"ok\")\n\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			want:     query.True,
		},
		{
			name:     "handle_plus_tested_value",
			file:     "handle_val_test.go",
			testName: "TestHandlePlusValue",
			src:      "package p\nimport \"testing\"\nfunc TestHandlePlusValue(t *testing.T) {\n\tgot := compute(1)\n\thelper(t, got)\n\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			want:     query.False,
		},
		{
			name:     "unrelated_receiver",
			file:     "unrelated_recv.test.ts",
			testName: "unrelated_recv",
			src:      "test('unrelated_recv', () => {\n  const box = make();\n  const free = make();\n  free.mutate();\n  expect(box.size).toBe(1);\n});\n",
			want:     query.False,
		},
		{
			name:     "construct_unknown",
			file:     "construct_closed_test.go",
			testName: "TestConstructClosed",
			src:      "package p\nimport \"testing\"\nfunc TestConstructClosed(t *testing.T) {\n\tgot := compute(1)\n\tgo func() { _ = got }()\n\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			want:     query.False,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			initFactTestRepo(t, map[string]string{tc.file: tc.src})
			why, err := engine.ExplainRule(probePlan, engine.Options{}, "X997", tc.file+"::"+tc.testName)
			if err != nil {
				t.Fatal(err)
			}
			if len(why.Bindings) != 1 {
				t.Fatalf("expected 1 check binding, got %d", len(why.Bindings))
			}
			if got := why.Bindings[0].Truth; got != tc.want {
				t.Errorf("%s: test.closed_checks = %s, want %s", tc.name, got, tc.want)
			}
		})
	}
}

func TestFM05ObservationsCompleteAttributionAndNegation(t *testing.T) {
	// Verify:
	// 1. observations_complete(op) returns Unknown when an opaque helper consumes op's result,
	//    AND not(observations_complete(op)) also returns Unknown (Kleene negation preserved).
	// 2. Clean control returns True (and not -> False).
	// 3. thinmint facts attributes the responsible opaque helper's Unknown (with source line)
	//    directly to the affected Operation entity.
	posRule := `schema: thinmint.rules/v1
rules:
  - id: X996
    title: probe observations_complete
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.operations
      as: op
      where:
        all:
          - fact: [production, op]
          - fact: [observations_complete, op]
    witness: effect_trace
    risk: probe
    advice: probe
`
	negRule := `schema: thinmint.rules/v1
rules:
  - id: X995
    title: probe not observations_complete
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.operations
      as: op
      where:
        all:
          - fact: [production, op]
          - not:
              fact: [observations_complete, op]
    witness: effect_trace
    risk: probe
    advice: probe
`
	ruleDir := t.TempDir()
	posPath := filepath.Join(ruleDir, "pos.yaml")
	negPath := filepath.Join(ruleDir, "neg.yaml")
	if err := os.WriteFile(posPath, []byte(posRule), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(negPath, []byte(negRule), 0o644); err != nil {
		t.Fatal(err)
	}
	posPlan, err := compile(posPath, false)
	if err != nil {
		t.Fatal(err)
	}
	negPlan, err := compile(negPath, false)
	if err != nil {
		t.Fatal(err)
	}

	files := map[string]string{
		"prod.py": `def compute(x):
    return x + 1
`,
		"test_obs_complete.py": `from prod import compute

def test_opaque_consumer():
    res = compute(1)
    opaque_check(res)
    assert res is not None

def test_clean_consumer():
    res = compute(1)
    assert res == 2
`,
	}
	initFactTestRepo(t, files)

	findOpTruth := func(rep *engine.WhyNotReport, label string) query.Truth {
		for _, b := range rep.Bindings {
			if strings.Contains(b.Label, label) {
				return b.Truth
			}
		}
		t.Fatalf("operation %q not found in WhyNotReport bindings for %s", label, rep.Test)
		return query.False
	}

	posOpaque, err := engine.ExplainRule(posPlan, engine.Options{}, "X996", "test_obs_complete.py::test_opaque_consumer")
	if err != nil {
		t.Fatal(err)
	}
	negOpaque, err := engine.ExplainRule(negPlan, engine.Options{}, "X995", "test_obs_complete.py::test_opaque_consumer")
	if err != nil {
		t.Fatal(err)
	}
	if got := findOpTruth(posOpaque, "compute"); got != query.Unknown {
		t.Fatalf("opaque consumer: observations_complete(compute) = %s, want Unknown", got)
	}
	if got := findOpTruth(negOpaque, "compute"); got != query.Unknown {
		t.Fatalf("opaque consumer: not(observations_complete(compute)) = %s, want Unknown", got)
	}

	posClean, err := engine.ExplainRule(posPlan, engine.Options{}, "X996", "test_obs_complete.py::test_clean_consumer")
	if err != nil {
		t.Fatal(err)
	}
	negClean, err := engine.ExplainRule(negPlan, engine.Options{}, "X995", "test_obs_complete.py::test_clean_consumer")
	if err != nil {
		t.Fatal(err)
	}
	if got := findOpTruth(posClean, "compute"); got != query.True {
		t.Fatalf("clean consumer: observations_complete(compute) = %s, want True", got)
	}
	if got := findOpTruth(negClean, "compute"); got != query.False {
		t.Fatalf("clean consumer: not(observations_complete(compute)) = %s, want False", got)
	}

	// Verify thinmint facts shows the responsible opaque_check Unknown site (line 5) on Operation compute.
	frep, err := engine.InspectFacts(engine.Options{}, "test_obs_complete.py::test_opaque_consumer", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var attributed bool
	for _, e := range frep.Entities {
		if e.Kind == "Operation" && strings.Contains(e.Label, "compute") {
			for _, u := range e.Unknowns {
				if u.Span.Line == 5 && u.Reason != "" {
					attributed = true
				}
			}
		}
	}
	if !attributed {
		t.Fatalf("expected thinmint facts to attribute opaque_check (line 5) unknown to Operation compute, entities=%+v", frep.Entities)
	}
}

func TestFM05CapturedWriteVsStableRepeatedCheck(t *testing.T) {
	csSrc := `using System;
using Shouldly;
using Xunit;

public class CapturedStateTests {
    [Fact]
    public void StableRepeatedLiteral() {
        int count = 0;
        count.ShouldBe(0);
        count.ShouldBe(0);
    }

    [Fact]
    public void WriteToOtherBindingLeavesSubjectStable() {
        int count = 0;
        int other = 0;
        Action bump = () => other++;
        Trigger(bump);
        count.ShouldBe(0);
        count.ShouldBe(0);
    }

    [Fact]
    public void EscapingCallbackMutatesCapturedSubject() {
        int count = 0;
        Action bump = () => count++;
        Trigger(bump);
        count.ShouldBe(0);
        Trigger(bump);
        count.ShouldBe(0);
    }

    [Fact]
    public void DirectCallCallbackMutatesCapturedSubject() {
        int count = 0;
        Register(() => count++);
        Trigger();
        count.ShouldBe(0);
        count.ShouldBe(0);
    }
}
`
	tsAmbiguous := `test('genuine_alias_ambiguity', () => {
  const client = makeClient();
  touch(client);
  const markup = render(<Provider value={client} />);
  expect(markup).toContain('a');
  expect(markup).toContain('b');
});

test('independent_object_literal_options', () => {
  build({ configFile: false, logLevel: 'silent' });
  const output = readOutput('dist/entry.js');
  expect(output).toContain('alpha');
  expect(output).toContain('beta');
});

test('shadowed_callback_param_keeps_outer_stable', () => {
  let count = 0;
  register(count => count++);
  expect(count).toBe(0);
  expect(count).toBe(0);
});

test('shadowed_callback_local_keeps_outer_stable', () => {
  let count = 0;
  register(() => {
    let count = 0;
    count++;
  });
  expect(count).toBe(0);
  expect(count).toBe(0);
});

test('captured_callback_write_withholds_outer_pair', () => {
  let count = 0;
  register(() => count++);
  expect(count).toBe(0);
  expect(count).toBe(0);
});

test('default_param_write_withholds_outer_pair', () => {
  let count = 0;
  register((x = count++) => x);
  expect(count).toBe(0);
  expect(count).toBe(0);
});

test('default_param_read_keeps_outer_stable', () => {
  let count = 0;
  register((x = count) => x);
  expect(count).toBe(0);
  expect(count).toBe(0);
});

test('loop_local_shadow_does_not_hide_trailing_outer_write', () => {
  let count = 0;
  register(() => {
    for (let count = 0; count < 2; count++) {}
    count++;
  });
  expect(count).toBe(0);
  expect(count).toBe(0);
});

test('loop_local_shadow_without_trailing_write_keeps_outer_stable', () => {
  let count = 0;
  register(() => {
    for (let count = 0; count < 2; count++) {}
  });
  expect(count).toBe(0);
  expect(count).toBe(0);
});
`
	phpSrc := `<?php
use PHPUnit\Framework\TestCase;

final class PhpClosureCaptureTest extends TestCase {
    private function registerCallback($cb): void {}

    public function testLocalClosureVarKeepsOuterStable(): void {
        $x = 0;
        register(function () {
            $x++;
        });
        $this->assertEquals(0, $x);
        $this->assertEquals(0, $x);
    }

    public function testByValueUseKeepsOuterStable(): void {
        $x = 0;
        register(function () use ($x) {
            $x++;
        });
        $this->assertEquals(0, $x);
        $this->assertEquals(0, $x);
    }

    public function testByRefUseWithholdsOuterPair(): void {
        $x = 0;
        register(function () use (&$x) {
            $x++;
        });
        $this->assertEquals(0, $x);
        $this->assertEquals(0, $x);
    }

    public function testByValueObjectMemberWriteWithholdsOuterPair(): void {
        $box = makeBox();
        $fn = function () use ($box) {
            $box->count++;
        };
        $this->registerCallback($fn);
        $this->assertEquals(0, $box->count);
        $this->assertEquals(0, $box->count);
    }

    public function testByValueObjectMemberReadKeepsOuterStable(): void {
        $box = makeBox();
        $fn = function () use ($box) {
            return $box->count;
        };
        $this->registerCallback($fn);
        $this->assertEquals(0, $box->count);
        $this->assertEquals(0, $box->count);
    }

    public function testNestedByValueThenByRefObjectMemberWriteWithholdsOuterPair(): void {
        $box = makeBox();
        $outer = function () use ($box) {
            $inner = function () use (&$box) {
                $box->count++;
            };
            $this->registerCallback($inner);
        };
        $this->registerCallback($outer);
        $this->assertEquals(0, $box->count);
        $this->assertEquals(0, $box->count);
    }
}
`
	initFactTestRepo(t, map[string]string{
		"CapturedStateTests.cs":     csSrc,
		"ambiguity.test.tsx":        tsAmbiguous,
		"PhpClosureCaptureTest.php": phpSrc,
	})

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	wantTests := []string{
		"CapturedStateTests.cs::CapturedStateTests.StableRepeatedLiteral",
		"CapturedStateTests.cs::CapturedStateTests.WriteToOtherBindingLeavesSubjectStable",
		"CapturedStateTests.cs::CapturedStateTests.EscapingCallbackMutatesCapturedSubject",
		"CapturedStateTests.cs::CapturedStateTests.DirectCallCallbackMutatesCapturedSubject",
		"ambiguity.test.tsx::genuine_alias_ambiguity",
		"ambiguity.test.tsx::independent_object_literal_options",
		"ambiguity.test.tsx::shadowed_callback_param_keeps_outer_stable",
		"ambiguity.test.tsx::shadowed_callback_local_keeps_outer_stable",
		"ambiguity.test.tsx::captured_callback_write_withholds_outer_pair",
		"ambiguity.test.tsx::default_param_write_withholds_outer_pair",
		"ambiguity.test.tsx::default_param_read_keeps_outer_stable",
		"ambiguity.test.tsx::loop_local_shadow_does_not_hide_trailing_outer_write",
		"ambiguity.test.tsx::loop_local_shadow_without_trailing_write_keeps_outer_stable",
		"PhpClosureCaptureTest.php::PhpClosureCaptureTest::testLocalClosureVarKeepsOuterStable",
		"PhpClosureCaptureTest.php::PhpClosureCaptureTest::testByValueUseKeepsOuterStable",
		"PhpClosureCaptureTest.php::PhpClosureCaptureTest::testByRefUseWithholdsOuterPair",
		"PhpClosureCaptureTest.php::PhpClosureCaptureTest::testByValueObjectMemberWriteWithholdsOuterPair",
		"PhpClosureCaptureTest.php::PhpClosureCaptureTest::testByValueObjectMemberReadKeepsOuterStable",
		"PhpClosureCaptureTest.php::PhpClosureCaptureTest::testNestedByValueThenByRefObjectMemberWriteWithholdsOuterPair",
	}
	if rep.Run.Tests != len(wantTests) {
		t.Fatalf("expected exactly %d test declarations discovered, got %d", len(wantTests), rep.Run.Tests)
	}
	for _, selector := range wantTests {
		frep, err := engine.InspectFacts(engine.Options{}, selector, "", "")
		if err != nil {
			t.Fatalf("expected declaration %q to be discovered by InspectFacts: %v", selector, err)
		}
		if len(frep.Entities) == 0 {
			t.Fatalf("expected non-empty entities for discovered declaration %q", selector)
		}
	}
	hasRule := func(testSubstr, ruleID string) bool {
		for _, g := range rep.Groups {
			if !strings.Contains(g.Test, testSubstr) {
				continue
			}
			for _, f := range g.Findings {
				if f.Rule.ID == ruleID {
					return true
				}
			}
		}
		return false
	}

	if !hasRule("StableRepeatedLiteral", "T631") {
		t.Fatalf("expected T631 on unmutated repeated literal check; groups=%+v", rep.Groups)
	}
	if !hasRule("WriteToOtherBindingLeavesSubjectStable", "T631") {
		t.Fatalf("expected T631 when escaping callback mutates a different binding; groups=%+v", rep.Groups)
	}
	if hasRule("EscapingCallbackMutatesCapturedSubject", "T631") {
		t.Fatalf("T631 must be withheld when an escaping callback mutates the captured subject")
	}
	if hasRule("DirectCallCallbackMutatesCapturedSubject", "T631") {
		t.Fatalf("T631 must be withheld when a callback argument mutates the captured subject")
	}
	if hasRule("genuine_alias_ambiguity", "T690") {
		t.Fatalf("T690 must be withheld when the checked result depends on an unmodeled JSX expression alongside a non-empty unknown call")
	}
	if !hasRule("independent_object_literal_options", "T690") {
		t.Fatalf("expected T690 when an earlier unresolved call only passes static object-literal keys unrelated to output; groups=%+v", rep.Groups)
	}
	if !hasRule("shadowed_callback_param_keeps_outer_stable", "T631") {
		t.Fatalf("expected T631 when callback parameter shadows outer count; groups=%+v", rep.Groups)
	}
	if !hasRule("shadowed_callback_local_keeps_outer_stable", "T631") {
		t.Fatalf("expected T631 when callback local shadows outer count; groups=%+v", rep.Groups)
	}
	if hasRule("captured_callback_write_withholds_outer_pair", "T631") {
		t.Fatalf("T631 must be withheld when callback mutates captured outer count")
	}
	if hasRule("default_param_write_withholds_outer_pair", "T631") {
		t.Fatalf("T631 must be withheld when callback default initializer mutates captured outer count")
	}
	if !hasRule("default_param_read_keeps_outer_stable", "T631") {
		t.Fatalf("expected T631 when callback default initializer only reads outer count; groups=%+v", rep.Groups)
	}
	if hasRule("loop_local_shadow_does_not_hide_trailing_outer_write", "T631") {
		t.Fatalf("T631 must be withheld when a trailing outer write follows a loop-local shadow")
	}
	if !hasRule("loop_local_shadow_without_trailing_write_keeps_outer_stable", "T631") {
		t.Fatalf("expected T631 when only a loop-local binding is mutated inside the callback; groups=%+v", rep.Groups)
	}
	if !hasRule("testLocalClosureVarKeepsOuterStable", "T631") {
		t.Fatalf("expected T631 when PHP anonymous_function writes an uncaptured local $x; groups=%+v", rep.Groups)
	}
	if !hasRule("testByValueUseKeepsOuterStable", "T631") {
		t.Fatalf("expected T631 when PHP anonymous_function captures $x by value; groups=%+v", rep.Groups)
	}
	if hasRule("testByRefUseWithholdsOuterPair", "T631") {
		t.Fatalf("T631 must be withheld when PHP anonymous_function captures &$x by reference and mutates it")
	}
	if hasRule("testByValueObjectMemberWriteWithholdsOuterPair", "T631") {
		t.Fatalf("T631 must be withheld when PHP anonymous_function mutates a property on a by-value captured object handle")
	}
	if !hasRule("testByValueObjectMemberReadKeepsOuterStable", "T631") {
		t.Fatalf("expected T631 when PHP anonymous_function only reads a property on a by-value captured object handle; groups=%+v", rep.Groups)
	}
	if hasRule("testNestedByValueThenByRefObjectMemberWriteWithholdsOuterPair", "T631") {
		t.Fatalf("T631 must be withheld when nested use (&$box) mutates a property on an outer by-value use ($box) object handle")
	}
}
