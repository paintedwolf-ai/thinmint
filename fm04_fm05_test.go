package main

import (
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
	plan := bundledPlanForTests(t)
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
		t.Fatalf("expected T406 on test_literal_self_comparison, got %v", flagged)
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
			src:           "def make_a():\n    return 1\ndef make_b():\n    return 2\ndef test_args():\n    a = make_a()\n    b = make_b()\n    unknown_call(a)\n    assert b == 1\n",
			wantYAML:      query.False,
			wantFactsAttr: false,
			subjectSubstr: "make_b()",
		},
		{
			name:          "construct_plus_narrow_unreached",
			file:          "construct_test.go",
			testName:      "TestConstructPlusNarrow",
			src:           "package p\nimport \"testing\"\nfunc makeA() int { return 1 }\nfunc makeB() int { return 2 }\nfunc TestConstructPlusNarrow(t *testing.T) {\n\ta := makeA()\n\tb := makeB()\n\tunknownCall(a)\n\tif a == 0 { goto done }\ndone:\n\tif b != 1 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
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
	// Only a call given nothing but the testing handle leaves the checks
	// closed. Any other unknown may hold a check, so completeness is unknown.
	ruleYAML := `schema: thinmint.rules/v1
rules:
  - id: X997
    title: probe complete
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        complete: test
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
			name:     "literal_alone",
			file:     "literal_test.go",
			testName: "TestLiteralAlone",
			src:      "package p\nimport \"testing\"\nfunc compute(n int) int { return n + 1 }\nfunc TestLiteralAlone(t *testing.T) {\n\tgot := compute(1)\n\tnote(\"ok\")\n\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			want:     query.True,
		},
		{
			name:     "handle_alone",
			file:     "handle_test.go",
			testName: "TestHandleAlone",
			src:      "package p\nimport \"testing\"\nfunc compute(n int) int { return n + 1 }\nfunc TestHandleAlone(t *testing.T) {\n\tgot := compute(1)\n\tnote(t, \"ok\")\n\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			want:     query.Unknown,
		},
		{
			name:     "handle_plus_tested_value",
			file:     "handle_val_test.go",
			testName: "TestHandlePlusValue",
			src:      "package p\nimport \"testing\"\nfunc compute(n int) int { return n + 1 }\nfunc TestHandlePlusValue(t *testing.T) {\n\tgot := compute(1)\n\thelper(t, got)\n\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			want:     query.Unknown,
		},
		{
			name:     "construct_unknown",
			file:     "construct_closed_test.go",
			testName: "TestConstructClosed",
			src:      "package p\nimport \"testing\"\nfunc compute(n int) int { return n + 1 }\nfunc TestConstructClosed(t *testing.T) {\n\tgot := compute(1)\n\tif got == 0 { goto done }\ndone:\n\tif got != 2 {\n\t\tt.Fatal(\"bad\")\n\t}\n}\n",
			want:     query.Unknown,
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
				t.Errorf("%s: complete = %s, want %s (decisive=%+v blocking=%+v)", tc.name, got, tc.want, why.Bindings[0].Decisive, why.Bindings[0].Blocking)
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
