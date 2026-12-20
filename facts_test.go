package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func initFactTestRepo(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, content := range files {
		full := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
}

func findEntityFact(rep *engine.FactReport, kind, factName, arg string) (query.Truth, bool) {
	for _, e := range rep.Entities {
		if e.Kind != kind {
			continue
		}
		for _, f := range e.Facts {
			if f.Name == factName && (arg == "" || f.Arg == arg) {
				return f.Truth, true
			}
		}
	}
	return "", false
}

func hasDiff(diff *engine.FactDiff, kind, factName, arg string, left, right query.Truth) bool {
	for _, row := range diff.Diffs {
		if kind != "" && row.EntityKind != kind {
			continue
		}
		if row.Fact != factName {
			continue
		}
		if arg != "" && row.Arg != arg {
			continue
		}
		if row.Left == left && row.Right == right {
			return true
		}
	}
	return false
}

func TestFactsBrowserCompleteCoverage(t *testing.T) {
	supportSrc := `def compute():
    return [1, 2]

def mutate_box(box):
    box.value = 42
`
	testSrc := `from helper import compute, mutate_box

class Box:
    def __init__(self):
        self.value = 0

def test_type_only():
    x = compute()
    assert isinstance(x, list)

def test_effect_and_relations():
    b = Box()
    mutate_box(b)
    y = b
    assert y.value == 42

def test_unresolved():
    x = compute()
    missing_helper(x)
    assert len(x) == 2
`
	initFactTestRepo(t, map[string]string{
		"helper.py":     supportSrc,
		"test_facts.py": testSrc,
	})

	// 1. Cross-file support parity + full choice facts (false choices NOT suppressed).
	typeRep, err := engine.InspectFacts(engine.Options{}, "test_facts.py::test_type_only", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(typeRep.Unknowns) != 0 {
		t.Fatalf("expected cross-file helper.compute to resolve cleanly with 0 unknowns, got %+v", typeRep.Unknowns)
	}
	if tr, ok := findEntityFact(typeRep, "Test", "closed_checks", ""); !ok || tr != query.True {
		t.Fatalf("expected closed_checks=true, got %q (%v)", tr, ok)
	}
	if tr, ok := findEntityFact(typeRep, "Test", "complete", ""); !ok || tr != query.True {
		t.Fatalf("expected complete=true, got %q (%v)", tr, ok)
	}
	if tr, ok := findEntityFact(typeRep, "Check", "check_kind", "type"); !ok || tr != query.True {
		t.Fatalf("expected check_kind(type)=true, got %q (%v)", tr, ok)
	}
	// Verify false choice facts are explicitly reported (not suppressed).
	if tr, ok := findEntityFact(typeRep, "Check", "check_kind", "equality"); !ok || tr != query.False {
		t.Fatalf("expected false choice check_kind(equality)=false to be reported, got %q (%v)", tr, ok)
	}
	if tr, ok := findEntityFact(typeRep, "Check", "check_kind", "cardinality"); !ok || tr != query.False {
		t.Fatalf("expected false choice check_kind(cardinality)=false to be reported, got %q (%v)", tr, ok)
	}
	// Verify binary relational facts are evaluated (e.g., independently_constrains on Check->Operation).
	if tr, ok := findEntityFact(typeRep, "Check", "independently_constrains", "Operation#0"); !ok || tr != query.True {
		t.Fatalf("expected relational fact independently_constrains(Operation#0)=true, got %q (%v)", tr, ok)
	}

	// 2. Effect entities enumerated and relational value facts (depends_on / same_origin / projects_from).
	effRep, err := engine.InspectFacts(engine.Options{}, "test_facts.py::test_effect_and_relations", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var sawEffect, sawObservable, sawDependsOn bool
	for _, e := range effRep.Entities {
		if e.Kind == "Effect" {
			sawEffect = true
			for _, f := range e.Facts {
				if f.Name == "observable" {
					sawObservable = true
				}
			}
		}
		if e.Kind == "Value" {
			for _, f := range e.Facts {
				if f.Name == "depends_on" && f.Truth == query.True {
					sawDependsOn = true
				}
			}
		}
	}
	if !sawEffect || !sawObservable {
		t.Fatalf("expected Effect entity with observable fact, sawEffect=%v sawObservable=%v entities=%+v", sawEffect, sawObservable, effRep.Entities)
	}
	if !sawDependsOn {
		t.Fatalf("expected Value depends_on relational fact, got %+v", effRep.Entities)
	}

	// 3. Unknowns attributed directly to affected Operation and Value/Check entities.
	unresRep, err := engine.InspectFacts(engine.Options{}, "test_facts.py::test_unresolved", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(unresRep.Unknowns) == 0 {
		t.Fatal("expected test-level unknowns on test_unresolved")
	}
	var opAttributed, valAttributed bool
	for _, e := range unresRep.Entities {
		if e.Kind == "Operation" && strings.Contains(e.Label, "missing_helper") && len(e.Unknowns) > 0 {
			opAttributed = true
			if e.Unknowns[0].Span.Line == 0 || e.Unknowns[0].Reason == "" {
				t.Fatalf("expected reason and source site on attributed unknown, got %+v", e.Unknowns[0])
			}
		}
		if e.Kind == "Value" && len(e.Unknowns) > 0 {
			valAttributed = true
		}
	}
	if !opAttributed || !valAttributed {
		t.Fatalf("expected unknowns attributed to Operation (%v) and Value (%v), entities=%+v", opAttributed, valAttributed, unresRep.Entities)
	}

	// 4. Nonexistent test returns an error.
	if _, err := engine.InspectFacts(engine.Options{}, "test_facts.py::does_not_exist", "", ""); err == nil {
		t.Fatal("expected error for missing test")
	}
}

func TestFactsDiffAlignmentAndControls(t *testing.T) {
	src := `def compute():
    return [1]

def load_cfg():
    return {"mode": "fast"}

def fetch_user():
    return "alice"

def calc_tax():
    return 10

def test_size():
    x = compute()
    assert len(x) == 1

def test_eq():
    x = compute()
    assert x == [1]

def test_eq_with_extra_setup():
    cfg = load_cfg()
    x = compute()
    assert x == [1]

def test_reordered_a():
    x = compute()
    assert isinstance(x, list)
    assert len(x) == 1

def test_reordered_b():
    x = compute()
    assert len(x) == 1
    assert x == [1]

def test_unrelated_alpha():
    a = fetch_user()
    assert a == "alice"

def test_unrelated_beta():
    b = calc_tax()
    assert b > 0
`
	initFactTestRepo(t, map[string]string{"test_diff.py": src})

	inspect := func(name string) *engine.FactReport {
		t.Helper()
		rep, err := engine.InspectFacts(engine.Options{}, "test_diff.py::"+name, "", "")
		if err != nil {
			t.Fatalf("InspectFacts(%s): %v", name, err)
		}
		return rep
	}

	// 1. Legitimate cardinality vs equality diff (assert len(x) == 1 vs assert x == [1]).
	sizeRep := inspect("test_size")
	eqRep := inspect("test_eq")
	cardDiff := engine.DiffFacts(sizeRep, eqRep)
	if !hasDiff(cardDiff, "ConstraintObservation", "establishes", "cardinality", query.True, query.False) {
		t.Fatalf("expected establishes(cardinality) true->false, got %+v", cardDiff.Diffs)
	}
	if !hasDiff(cardDiff, "ConstraintObservation", "establishes", "equality", query.False, query.True) {
		t.Fatalf("expected establishes(equality) false->true, got %+v", cardDiff.Diffs)
	}

	// 2. Shifted roles: extra setup value before subject must NOT misalign x with cfg.
	setupRep := inspect("test_eq_with_extra_setup")
	shiftDiff := engine.DiffFacts(sizeRep, setupRep)
	var sawShiftedOp, sawShiftedVal, sawUnmatchedCfg bool
	for _, a := range shiftDiff.Alignments {
		if a.Kind == "Operation" && a.Shifted && strings.Contains(a.LeftLabel, "compute") && strings.Contains(a.RightLabel, "compute") {
			sawShiftedOp = true
		}
		if a.Kind == "Value" && a.Shifted && strings.Contains(a.LeftLabel, "compute") && strings.Contains(a.RightLabel, "compute") {
			sawShiftedVal = true
		}
	}
	for _, u := range shiftDiff.Unmatched {
		if u.Side == "right" && u.Kind == "Operation" && strings.Contains(u.Label, "load_cfg") {
			sawUnmatchedCfg = true
		}
	}
	if !sawShiftedOp || !sawShiftedVal || !sawUnmatchedCfg {
		t.Fatalf("expected shifted compute (%v), shifted x (%v), unmatched load_cfg (%v); alignments=%+v unmatched=%+v",
			sawShiftedOp, sawShiftedVal, sawUnmatchedCfg, shiftDiff.Alignments, shiftDiff.Unmatched)
	}
	if !hasDiff(shiftDiff, "ConstraintObservation", "establishes", "cardinality", query.True, query.False) ||
		!hasDiff(shiftDiff, "ConstraintObservation", "establishes", "equality", query.False, query.True) {
		t.Fatalf("expected cardinality->equality diff despite extra setup, got %+v", shiftDiff.Diffs)
	}

	// 3. Shifted roles: reordered checks align structurally rather than by ordinal.
	reordA := inspect("test_reordered_a")
	reordB := inspect("test_reordered_b")
	reordDiff := engine.DiffFacts(reordA, reordB)
	var alignedLenCheck, alignedTypeToEq bool
	for _, a := range reordDiff.Alignments {
		if a.Kind == "Check" && a.LeftIndex == 1 && a.RightIndex == 0 && a.Shifted {
			alignedLenCheck = true
		}
		if a.Kind == "Check" && a.LeftIndex == 0 && a.RightIndex == 1 && a.Shifted {
			alignedTypeToEq = true
		}
	}
	if !alignedLenCheck || !alignedTypeToEq {
		t.Fatalf("expected reordered checks to align structurally (1->0 and 0->1), got alignments=%+v", reordDiff.Alignments)
	}
	if !hasDiff(reordDiff, "Check", "check_kind", "type", query.True, query.False) ||
		!hasDiff(reordDiff, "Check", "check_kind", "equality", query.False, query.True) {
		t.Fatalf("expected type->equality diff on shifted check, got %+v", reordDiff.Diffs)
	}

	// 4. Unrelated equal-count inputs must NOT align unrelated entities and MUST warn.
	alphaRep := inspect("test_unrelated_alpha")
	betaRep := inspect("test_unrelated_beta")
	unrelDiff := engine.DiffFacts(alphaRep, betaRep)
	for _, a := range unrelDiff.Alignments {
		if a.Kind != "Test" {
			t.Fatalf("unrelated equal-count tests must not align %s entities, got %+v", a.Kind, unrelDiff.Alignments)
		}
	}
	var sawUnrelatedWarn bool
	for _, w := range unrelDiff.Warnings {
		if strings.Contains(w, "structurally unrelated") {
			sawUnrelatedWarn = true
		}
	}
	if !sawUnrelatedWarn {
		t.Fatalf("expected structurally unrelated alignment warning, got warnings=%+v", unrelDiff.Warnings)
	}
	if len(unrelDiff.Unmatched) == 0 {
		t.Fatalf("expected unmatched entities for unrelated tests")
	}
}

func TestFactsTenMarkedPairs(t *testing.T) {
	src := `import pytest

def compute_list():
    return [1, 2]

def compute_text():
    return "ok"

def compute_num():
    return 42

# Pair 1 (T703): cardinality vs equality
def test_t703_pos():
    x = compute_list()
    assert len(x) == 2

def test_t703_ctrl():
    x = compute_list()
    assert x == [1, 2]

# Pair 2 (T701): type-only vs equality
def test_t701_pos():
    x = compute_list()
    assert isinstance(x, list)

def test_t701_ctrl():
    x = compute_list()
    assert x == [1, 2]

# Pair 3 (T103): presence vs equality
def test_t103_pos():
    x = compute_text()
    assert x is not None

def test_t103_ctrl():
    x = compute_text()
    assert x == "ok"

# Pair 4 (T201): literal membership vs equality
def test_t201_pos():
    x = compute_text()
    assert "ok" in x

def test_t201_ctrl():
    x = compute_text()
    assert x == "ok"

# Pair 5 (T404): reflexive equality vs independent expected
def test_t404_pos():
    x = compute_text()
    assert x == x

def test_t404_ctrl():
    x = compute_text()
    assert x == "ok"

# Pair 6 (T405): true constant vs result check
def test_t405_pos():
    x = compute_num()
    assert True

def test_t405_ctrl():
    x = compute_num()
    assert x == 42

# Pair 7 (T406): shared result binding vs independent expected
def test_t406_pos():
    x = compute_text()
    y = x
    assert x == y

def test_t406_ctrl():
    x = compute_text()
    y = "ok"
    assert x == y

# Pair 8 (T407): empty substring vs non-empty substring
def test_t407_pos():
    x = compute_text()
    assert "" in x

def test_t407_ctrl():
    x = compute_text()
    assert "ok" in x

# Pair 9 (T408): inert bare comparison vs asserted comparison
def test_t408_pos():
    x = compute_num()
    x == 42

def test_t408_ctrl():
    x = compute_num()
    assert x == 42

# Pair 10 (T637): lenient xfail mark vs normal test
@pytest.mark.xfail
def test_t637_pos():
    x = compute_num()
    assert x == 42

def test_t637_ctrl():
    x = compute_num()
    assert x == 42
`
	initFactTestRepo(t, map[string]string{"test_pairs.py": src})

	pairs := []struct {
		rule   string
		pos    string
		ctrl   string
		kind   string
		fact   string
		arg    string
		expect [2]query.Truth
	}{
		{"T703", "test_t703_pos", "test_t703_ctrl", "ConstraintObservation", "establishes", "cardinality", [2]query.Truth{query.True, query.False}},
		{"T701", "test_t701_pos", "test_t701_ctrl", "Check", "check_kind", "type", [2]query.Truth{query.True, query.False}},
		{"T103", "test_t103_pos", "test_t103_ctrl", "Check", "presence", "", [2]query.Truth{query.True, query.False}},
		{"T201", "test_t201_pos", "test_t201_ctrl", "Check", "membership", "", [2]query.Truth{query.True, query.False}},
		{"T404", "test_t404_pos", "test_t404_ctrl", "Check", "same_spelling", "", [2]query.Truth{query.True, query.False}},
		{"T405", "test_t405_pos", "test_t405_ctrl", "Check", "positive_constant", "", [2]query.Truth{query.True, query.False}},
		{"T406", "test_t406_pos", "test_t406_ctrl", "Check", "independently_constrains", "Operation#0", [2]query.Truth{query.False, query.True}},
		{"T407", "test_t407_pos", "test_t407_ctrl", "Check", "positive_constant", "", [2]query.Truth{query.True, query.False}},
		{"T408", "test_t408_pos", "test_t408_ctrl", "Check", "inert", "", [2]query.Truth{query.True, query.False}},
		{"T637", "test_t637_pos", "test_t637_ctrl", "Test", "lenient_mark", "", [2]query.Truth{query.True, query.False}},
	}

	for _, tc := range pairs {
		t.Run(tc.rule, func(t *testing.T) {
			posRep, err := engine.InspectFacts(engine.Options{}, "test_pairs.py::"+tc.pos, "", "")
			if err != nil {
				t.Fatalf("InspectFacts(%s): %v", tc.pos, err)
			}
			ctrlRep, err := engine.InspectFacts(engine.Options{}, "test_pairs.py::"+tc.ctrl, "", "")
			if err != nil {
				t.Fatalf("InspectFacts(%s): %v", tc.ctrl, err)
			}
			diff := engine.DiffFacts(posRep, ctrlRep)
			if !hasDiff(diff, tc.kind, tc.fact, tc.arg, tc.expect[0], tc.expect[1]) {
				t.Fatalf("%s: expected diff %s.%s(%s) %s->%s; got diffs=%+v warnings=%+v",
					tc.rule, tc.kind, tc.fact, tc.arg, tc.expect[0], tc.expect[1], diff.Diffs, diff.Warnings)
			}
		})
	}
}

func TestExplainRuleWhyNot(t *testing.T) {
	initFactTestRepo(t, map[string]string{
		"helpers.py": `def check_exact(val):
    assert val == 42
`,
		"test_explain.py": `from helpers import check_exact

def compute(x):
    return x + 1

def test_exact_eq():
    assert compute(1) == 2

def test_unresolved():
    val = compute(1)
    unknown_helper(val)

def test_cross_file_helper():
    val = compute(41)
    check_exact(val)
`,
	})

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}

	// Unresolved helper: why-not explains silence on T703 and lists declaration unknowns.
	whyUnres, err := engine.ExplainRule(plan, engine.Options{}, "T703", "test_explain.py::test_unresolved")
	if err != nil {
		t.Fatal(err)
	}
	if len(whyUnres.Unknowns) == 0 {
		t.Fatal("expected declaration unknowns in why-not report for test_unresolved")
	}

	// Clean control: T405 has non-matching binding with structural decisive cause
	// (not a false inside a successful negation).
	whyClean, err := engine.ExplainRule(plan, engine.Options{}, "T405", "test_explain.py::test_exact_eq")
	if err != nil {
		t.Fatal(err)
	}
	if len(whyClean.Bindings) == 0 || whyClean.Bindings[0].Truth == query.True || whyClean.Bindings[0].Decisive == nil {
		t.Fatalf("expected non-matching binding with decisive clause for T405 on clean test, got %+v", whyClean.Bindings)
	}

	// Assertion-scope rule (T601): works cleanly under ExplainRule.
	whyAssertion, err := engine.ExplainRule(plan, engine.Options{}, "T601", "test_explain.py::test_exact_eq")
	if err != nil {
		t.Fatalf("ExplainRule(T601 assertion scope): %v", err)
	}
	if len(whyAssertion.Bindings) == 0 {
		t.Fatalf("expected candidate bindings for assertion-scope T601, got %+v", whyAssertion)
	}

	// Cross-file support parity: helpers.py is loaded via snapshotOf so check_exact resolves
	// identically to Scan (no unresolved-helper unknown).
	whyCross, err := engine.ExplainRule(plan, engine.Options{}, "T703", "test_explain.py::test_cross_file_helper")
	if err != nil {
		t.Fatalf("ExplainRule(cross-file): %v", err)
	}
	for _, u := range whyCross.Unknowns {
		if strings.Contains(u.Reason, "check_exact") || strings.Contains(u.Reason, "unresolved") {
			t.Fatalf("expected cross-file helper check_exact to resolve via snapshotOf, got unknown: %+v", u)
		}
	}
}

func TestRuleExamplesAndReferenceByQuestion(t *testing.T) {
	// WB06: every registered fact has an explicit description and question, and --by question groups early-stop facts.
	reg := engine.Registry()
	for name := range reg.Facts {
		meta, ok := reg.FactDocs[name]
		if !ok || strings.TrimSpace(meta.Description) == "" || strings.TrimSpace(meta.Question) == "" {
			t.Errorf("fact %s missing FactDocs description or question", name)
		}
	}
	byQ := reg.ReferenceByQuestion()
	for _, want := range []string{"## What can stop a test early", "`reachable(", "`early_return(", "`caught_failure("} {
		if !strings.Contains(byQ, want) {
			t.Errorf("ReferenceByQuestion missing %q", want)
		}
	}

	// WB05: bundled rules carry inline examples that all pass.
	bundled, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	bundledRep, err := engine.TestRuleExamples(bundled, engine.Options{})
	if err != nil {
		t.Fatal(err)
	}
	if bundledRep.Total < 15 || bundledRep.Passed != bundledRep.Total || len(bundledRep.Failures) != 0 {
		t.Fatalf("expected all bundled inline examples to pass (>=15), got %+v", bundledRep)
	}

	compileOne := func(t *testing.T, yamlText string) *query.Plan {
		t.Helper()
		p, err := query.Compile([]query.Source{{Name: "ex.yaml", Data: []byte(yamlText)}}, reg)
		if err != nil {
			t.Fatalf("compile: %v", err)
		}
		return p
	}

	// Non-circularity: flipping ONLY expect (clear <-> unknown <-> match) must change pass/fail deterministically.
	t.Run("flip_only_expect_clear_match_unknown", func(t *testing.T) {
		mkConstRule := func(expect, body string) string {
			return `schema: thinmint.rules/v1
rules:
  - id: Ex01
    title: Constant check
    scope: test
    severity: medium
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [positive_constant, item]
    witness: source_span
    risk: Constant check always passes.
    advice: Assert a computed result.
    examples:
      - name: case1
        surface: py
        expect: ` + expect + `
        files:
          test_case.py: |
` + body
		}
		// Match input: only expect=match passes.
		matchBody := "            def test_c():\n                assert True\n"
		for _, exp := range []string{"match", "clear", "unknown"} {
			rep, err := engine.TestRuleExamples(compileOne(t, mkConstRule(exp, matchBody)), engine.Options{})
			if err != nil {
				t.Fatal(err)
			}
			wantPass := exp == "match"
			if (rep.Passed == 1) != wantPass {
				t.Fatalf("match input with expect=%s: got %+v", exp, rep)
			}
			if !wantPass && (len(rep.Failures) != 1 || rep.Failures[0].Got != "match") {
				t.Fatalf("match input with expect=%s: expected got=match failure, got %+v", exp, rep)
			}
		}
		// Clear input: only expect=clear passes.
		clearBody := "            def test_c():\n                assert compute() == 1\n"
		for _, exp := range []string{"match", "clear", "unknown"} {
			rep, err := engine.TestRuleExamples(compileOne(t, mkConstRule(exp, clearBody)), engine.Options{})
			if err != nil {
				t.Fatal(err)
			}
			wantPass := exp == "clear"
			if (rep.Passed == 1) != wantPass {
				t.Fatalf("clear input with expect=%s: got %+v", exp, rep)
			}
			if !wantPass && (len(rep.Failures) != 1 || rep.Failures[0].Got != "clear") {
				t.Fatalf("clear input with expect=%s: expected got=clear failure, got %+v", exp, rep)
			}
		}
		// Unknown input: isolate the uncertain predicate (observations_complete) on the selected
		// producer so the conjunction evaluates to true && unknown == unknown.
		// Flipping ONLY expect to clear or match MUST fail!
		mkUnknownRule := func(expect string) string {
			return `schema: thinmint.rules/v1
rules:
  - id: Ex02
    title: Producer with uncertain observation completeness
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
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: unk_case
        surface: py
        expect: ` + expect + `
        files:
          prod.py: |
            def compute(x):
                return x + 1
          test_unk.py: |
            from prod import compute
            def test_u():
                val = compute(1)
                unknown_helper(val)
`
		}
		for _, exp := range []string{"match", "clear", "unknown"} {
			rep, err := engine.TestRuleExamples(compileOne(t, mkUnknownRule(exp)), engine.Options{})
			if err != nil {
				t.Fatal(err)
			}
			wantPass := exp == "unknown"
			if (rep.Passed == 1) != wantPass {
				t.Fatalf("unknown input with expect=%s: got %+v", exp, rep)
			}
			if !wantPass && (len(rep.Failures) != 1 || rep.Failures[0].Got != "unknown") {
				t.Fatalf("unknown input with expect=%s: expected got=unknown failure, got %+v", exp, rep)
			}
		}

		// Separate false-and-unknown control: closed_checks returns definite false on
		// unknown_helper(val), so all(true, unknown, false) settles to false (clear),
		// proving declarations with unknowns are NOT blindly forced to unknown.
		mkFalseAndUnknownRule := func(expect string) string {
			return `schema: thinmint.rules/v1
rules:
  - id: Ex02Settled
    title: Conjunction settled by definite false despite unknown sibling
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
          - fact: [closed_checks, test]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: settled_clear
        surface: py
        expect: ` + expect + `
        files:
          prod.py: |
            def compute(x):
                return x + 1
          test_unk.py: |
            from prod import compute
            def test_u():
                val = compute(1)
                unknown_helper(val)
`
		}
		for _, exp := range []string{"clear", "unknown"} {
			rep, err := engine.TestRuleExamples(compileOne(t, mkFalseAndUnknownRule(exp)), engine.Options{})
			if err != nil {
				t.Fatal(err)
			}
			wantPass := exp == "clear"
			if (rep.Passed == 1) != wantPass {
				t.Fatalf("false-and-unknown input with expect=%s: got %+v", exp, rep)
			}
			if !wantPass && (len(rep.Failures) != 1 || rep.Failures[0].Got != "clear") {
				t.Fatalf("false-and-unknown input with expect=%s: expected got=clear failure, got %+v", exp, rep)
			}
		}
	})

	// Unrelated unknowns on another declaration or another rule must NOT pollute selected rule's outcome.
	t.Run("unrelated_unknowns_isolated", func(t *testing.T) {
		yamlText := `schema: thinmint.rules/v1
rules:
  - id: ExClear
    title: Constant check
    scope: test
    severity: medium
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [positive_constant, item]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: isolated_clear
        surface: py
        target: test_iso.py::test_clean
        expect: clear
        files:
          test_iso.py: |
            def test_clean():
                assert compute() == 1
            def test_unrelated_unknown():
                unknown_helper(compute())
  - id: ExOtherUnknown
    title: Other rule that produces unknown
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.operations
      as: op
      where:
        fact: [observations_complete, op]
    witness: source_span
    risk: Risk.
    advice: Advice.
`
		rep, err := engine.TestRuleExamples(compileOne(t, yamlText), engine.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Total != 1 || rep.Passed != 1 || len(rep.Failures) != 0 {
			t.Fatalf("expected isolated clear example to pass despite unrelated unknown rule/test, got %+v", rep)
		}
	})

	// Surface mismatch, wrong span/witness, and parse error among otherwise valid files must fail and never count as passed.
	t.Run("negative_setup_and_evidence_checks", func(t *testing.T) {
		yamlText := `schema: thinmint.rules/v1
rules:
  - id: ExNeg
    title: Constant check
    scope: test
    severity: medium
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [positive_constant, item]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: wrong_surface
        surface: go
        expect: match
        files:
          test_py.py: |
            def test_c():
                assert True
      - name: wrong_span
        surface: py
        expect: match
        span: test_py.py:99
        files:
          test_py.py: |
            def test_c():
                assert True
      - name: wrong_witness
        surface: py
        expect: match
        witness: nonexistent_witness_value
        files:
          test_py.py: |
            def test_c():
                assert True
      - name: parse_error_among_valid_files
        surface: py
        expect: match
        files:
          test_valid.py: |
            def test_c():
                assert True
          broken.py: |
            def broken(:
                pass
`
		rep, err := engine.TestRuleExamples(compileOne(t, yamlText), engine.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Total != 4 || rep.Passed != 0 || len(rep.Failures) != 4 {
			t.Fatalf("expected 0/4 passed and 4 failures, got %+v", rep)
		}
		wantGot := map[string]string{
			"wrong_surface":                 "surface_mismatch",
			"wrong_span":                    "evidence_mismatch",
			"wrong_witness":                 "evidence_mismatch",
			"parse_error_among_valid_files": "parse_error",
		}
		for _, f := range rep.Failures {
			if wantGot[f.Example] != f.Got {
				t.Errorf("example %s: want got=%q, have got=%q (%s)", f.Example, wantGot[f.Example], f.Got, f.Detail)
			}
		}
	})

	// Semantic mutation test: mutating a bundled rule's predicate must fail its migrated inline example.
	t.Run("migrated_example_catches_semantic_mutation", func(t *testing.T) {
		data, err := os.ReadFile("rules/assertions.yaml")
		if err != nil {
			t.Fatal(err)
		}
		orig := string(data)
		// Mutate T405: replace positive_constant with equality so control (assert compute() == 1) now matches!
		mutated := strings.Replace(orig, "- fact: [positive_constant, item]", "- fact: [equality, item]", 1)
		if mutated == orig {
			t.Fatal("failed to locate T405 positive_constant clause for mutation test")
		}
		// Compile bundled predicates + mutated assertions.yaml.
		predFiles, err := filepath.Glob("predicates/*.yaml")
		if err != nil {
			t.Fatal(err)
		}
		var sources []query.Source
		for _, pf := range predFiles {
			b, err := os.ReadFile(pf)
			if err != nil {
				t.Fatal(err)
			}
			sources = append(sources, query.Source{Name: pf, Data: b})
		}
		sources = append(sources, query.Source{Name: "rules/assertions.yaml", Data: []byte(mutated)})
		mutPlan, err := query.Compile(sources, reg)
		if err != nil {
			t.Fatal(err)
		}
		rep, err := engine.TestRuleExamples(mutPlan, engine.Options{Rules: []string{"T405"}})
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Failures) == 0 {
			t.Fatalf("expected semantic mutation of T405 to fail migrated inline examples, got %+v", rep)
		}
	})
}
