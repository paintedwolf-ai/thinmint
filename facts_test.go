package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func initFactTestRepo(t *testing.T, files map[string]string) {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		t.Helper()
		testgit.Run(t, dir, args...)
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
	testgit.IsolateProcess(t)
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

func comparedFacts(t *testing.T, left, right, kind, fact string) *engine.FactDiff {
	t.Helper()
	d, err := engine.InspectFactsDiff(engine.Options{}, left, right, kind, fact)
	if err != nil {
		t.Fatal(err)
	}
	if d.Left.Target != left || d.Right.Target != right {
		t.Fatalf("wrong declarations: %+v / %+v", d.Left, d.Right)
	}
	return d
}

func observed(d *engine.FactDiff, fact, choice string, truth query.Truth) engine.FactRow {
	for _, row := range d.Rows {
		if row.Fact == fact && row.Choice == choice && row.Truth == truth {
			return row
		}
	}
	return engine.FactRow{}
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
	if tr, ok := findEntityFact(typeRep, "Check", "check_kind", "type"); !ok || tr != query.True {
		t.Fatalf("expected check_kind(type)=true, got %q (%v)", tr, ok)
	}
	if tr, ok := findEntityFact(typeRep, "Check", "check_kind", "equality"); !ok || tr != query.False {
		t.Fatalf("expected false choice check_kind(equality)=false to be reported, got %q (%v)", tr, ok)
	}
	if tr, ok := findEntityFact(typeRep, "Check", "check_kind", "cardinality"); !ok || tr != query.False {
		t.Fatalf("expected false choice check_kind(cardinality)=false to be reported, got %q (%v)", tr, ok)
	}
	if tr, ok := findEntityFact(typeRep, "Check", "independently_constrains", "Operation#0"); !ok || tr != query.True {
		t.Fatalf("expected relational fact independently_constrains(Operation#0)=true, got %q (%v)", tr, ok)
	}
	// Verify same-node binary combinations (e.g. flows_to(Value#0) on Value#0) and
	// nonliteral ternary combinations (consistent(Value#i, Value#j)) are NOT omitted.
	var sawSelfFlow, sawNonLiteralConsistent bool
	for _, e := range typeRep.Entities {
		if e.Kind == "Value" && e.Index == 0 {
			for _, f := range e.Facts {
				if f.Name == "flows_to" && f.Arg == "Value#0" && f.Truth == query.True {
					sawSelfFlow = true
				}
			}
		}
		if e.Kind == "Test" {
			for _, f := range e.Facts {
				if f.Name == "consistent" && f.Truth == query.Unknown {
					sawNonLiteralConsistent = true
				}
			}
		}
	}
	if !sawSelfFlow || !sawNonLiteralConsistent {
		t.Fatalf("expected same-node flows_to (%v) and nonliteral ternary consistent (%v)", sawSelfFlow, sawNonLiteralConsistent)
	}

	// 2. Effect entities enumerated and relational value facts.
	effRep, err := engine.InspectFacts(engine.Options{}, "test_facts.py::test_effect_and_relations", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var sawEffect, sawObservable, sawFlowsTo bool
	for _, e := range effRep.Entities {
		if e.Kind == "Effect" {
			sawEffect = true
			for _, f := range e.Facts {
				if f.Name == "has_subject" && f.Truth == query.True {
					sawObservable = true
				}
			}
		}
		if e.Kind == "Value" {
			for _, f := range e.Facts {
				if f.Name == "flows_to" && f.Truth == query.True {
					sawFlowsTo = true
				}
			}
		}
	}
	if !sawEffect || !sawObservable {
		t.Fatalf("expected Effect entity with observable fact, sawEffect=%v sawObservable=%v", sawEffect, sawObservable)
	}
	if !sawFlowsTo {
		t.Fatalf("expected Value flows_to relational fact")
	}

	// 3. Unknowns attributed directly to affected Operation and Value entities.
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
		t.Fatalf("expected unknowns attributed to Operation (%v) and Value (%v)", opAttributed, valAttributed)
	}

	// 4. Nonexistent test returns an error.
	if _, err := engine.InspectFacts(engine.Options{}, "test_facts.py::does_not_exist", "", ""); err == nil {
		t.Fatal("expected error for missing test")
	}
}

func TestFactsUnknownEvidence(t *testing.T) {
	const left, right = "test_gap.py::test_missing", "test_gap.py::test_exact"
	initFactTestRepo(t, map[string]string{"test_gap.py": `def test_missing():
    missing_helper(1)

def test_exact():
    assert 1 == 1
`})
	d := comparedFacts(t, left, right, "Unknown", "unknown_extent")
	gap := observed(d, "unknown_extent", "call", query.True)
	if len(gap.Left) == 0 || gap.Left[0].Subject != "Unknown#0" || gap.Right == nil || len(gap.Right) != 0 {
		t.Fatalf("one-sided unknown: %+v", d)
	}
	for _, row := range d.Rows {
		if len(row.Right) != 0 {
			t.Fatalf("invented fact on clear side: %+v", row)
		}
	}
	empty := comparedFacts(t, left, right, "Loop", "")
	if empty.Rows == nil || len(empty.Rows) != 0 || empty.Left.Truncated || empty.Right.Truncated {
		t.Fatalf("no loops: %+v", empty)
	}
}

func TestFactsFilterInvariance(t *testing.T) {
	src := `def compute():
    return [1, 2]

def test_filter_check():
    x = compute()
    assert len(x) == 2

def test_filter_peer():
    x = compute()
    assert x == [1, 2]
`
	initFactTestRepo(t, map[string]string{"test_filter.py": src})

	full, err := engine.InspectFacts(engine.Options{}, "test_filter.py::test_filter_check", "", "")
	if err != nil {
		t.Fatal(err)
	}

	const left, right = "test_filter.py::test_filter_check", "test_filter.py::test_filter_peer"
	all := comparedFacts(t, left, right, "", "")
	if gap := observed(all, "consistent", "", query.Unknown); len(gap.Left) == 0 || len(gap.Left[0].Arguments) != 2 {
		t.Fatalf("missing unknown relation: %+v", gap)
	}
	cases := []struct {
		entity string
		fact   string
	}{
		{"Check", ""},
		{"Value", "flows_to"},
		{"Test", "consistent"},
		{"Check", "check_kind"},
		{"ConstraintObservation", "establishes"},
	}

	for _, tc := range cases {
		t.Run(tc.entity+"_"+tc.fact, func(t *testing.T) {
			narrow, err := engine.InspectFacts(engine.Options{}, "test_filter.py::test_filter_check", tc.entity, tc.fact)
			if err != nil {
				t.Fatal(err)
			}
			selected := comparedFacts(t, left, right, tc.entity, tc.fact)
			var rows []engine.FactRow
			for _, row := range all.Rows {
				if row.Kind == tc.entity && (tc.fact == "" || row.Fact == tc.fact) {
					rows = append(rows, row)
				}
			}
			if !reflect.DeepEqual(rows, selected.Rows) {
				t.Fatal("filter changed comparison evidence")
			}
			// Build expected map from full report filtered by (tc.entity, tc.fact).
			expected := map[string]query.Truth{}
			for _, e := range full.Entities {
				if tc.entity != "" && !strings.EqualFold(e.Kind, tc.entity) {
					continue
				}
				for _, f := range e.Facts {
					if tc.fact != "" && f.Name != tc.fact {
						continue
					}
					key := fmt.Sprintf("%s#%d|%s|%s", e.Kind, e.Index, f.Name, f.Arg)
					expected[key] = f.Truth
				}
			}
			got := map[string]query.Truth{}
			for _, e := range narrow.Entities {
				for _, f := range e.Facts {
					key := fmt.Sprintf("%s#%d|%s|%s", e.Kind, e.Index, f.Name, f.Arg)
					got[key] = f.Truth
				}
			}
			if len(got) == 0 {
				t.Fatalf("expected at least one fact for filter (%q, %q)", tc.entity, tc.fact)
			}
			if len(got) != len(expected) {
				t.Fatalf("filter (%q, %q) count mismatch: got %d, want %d", tc.entity, tc.fact, len(got), len(expected))
			}
			for k, wantTruth := range expected {
				if gotTruth, ok := got[k]; !ok || gotTruth != wantTruth {
					t.Fatalf("filter (%q, %q) mismatch on %s: got %q (%v), want %q", tc.entity, tc.fact, k, gotTruth, ok, wantTruth)
				}
			}
		})
	}
}

func TestFactsAllRegisteredSurfaces(t *testing.T) {
	surfaces := []struct {
		lang string
		path string
		test string
		src  string
	}{
		{
			lang: "go",
			path: "sample_test.go",
			test: "TestSample",
			src: `package sample

import "testing"

func compute() int { return 3 }

func TestSample(t *testing.T) {
	got := compute()
	if got != 3 {
		t.Fatalf("got %d", got)
	}
}
`,
		},
		{
			lang: "py",
			path: "test_sample.py",
			test: "test_sample",
			src: `def compute():
    return 3

def test_sample():
    got = compute()
    assert got == 3
`,
		},
		{
			lang: "js",
			path: "sample.test.js",
			test: "sample",
			src: `function compute() { return 3 }
test("sample", () => {
  const got = compute()
  expect(got).toBe(3)
})
test("deep", () => { expect(compute()).toStrictEqual(3) })
`,
		},
		{
			lang: "ts",
			path: "sample.test.ts",
			test: "sample",
			src: `function compute(): number { return 3 }
test("sample", () => {
  const got: number = compute()
  expect(got).toBe(3)
})
test("deep", () => { expect(compute()).toStrictEqual(3) })
`,
		},
		{
			lang: "tsx",
			path: "sample.test.tsx",
			test: "sample",
			src: `import { child } from "ui";
function compute(el: any): number { return 3 }
test("jsx", () => {
  const el = <div />
  const got = compute(el)
  expect(got).toBe(3)
})
test("jsx child", () => { expect(compute(<div>{child()}</div>)).toBe(3) })
test("sample", () => { expect(compute(null)).toBe(3) })
test("deep", () => { expect(compute(null)).toStrictEqual(3) })
`,
		},
		{
			lang: "rs",
			path: "sample_test.rs",
			test: "sample",
			src: `fn compute() -> i32 { 3 }

#[test]
fn sample() {
    let got = compute();
    assert_eq!(got, 3);
}
`,
		},
	}

	// Verify our test covers every registered surface in language.Surfaces().
	wantSurfaces := map[string]bool{}
	for _, surf := range language.Surfaces() {
		wantSurfaces[surf.Name] = true
	}
	files := map[string]string{
		"go.mod": "module example.com/sample\n\ngo 1.24\n",
	}
	for _, s := range surfaces {
		files[s.path] = s.src
		delete(wantSurfaces, s.lang)
	}
	if len(wantSurfaces) > 0 {
		t.Fatalf("missing registered surfaces in TestFactsAllRegisteredSurfaces: %v", wantSurfaces)
	}

	initFactTestRepo(t, files)
	for _, s := range surfaces {
		t.Run(s.lang, func(t *testing.T) {
			inspect := func(name string) *engine.FactReport {
				t.Helper()
				rep, err := engine.InspectFacts(engine.Options{}, s.path+"::"+name, "", "")
				if err != nil {
					t.Fatalf("%s::%s: %v", s.path, name, err)
				}
				if rep.Language != s.lang {
					t.Fatalf("expected language %q, got %q", s.lang, rep.Language)
				}
				if tr, ok := findEntityFact(rep, "Test", "skipped", ""); !ok || tr != query.False {
					t.Fatalf("%s: expected skipped=false, got %q (%v)", name, tr, ok)
				}
				if name == "jsx child" {
					if len(rep.Unknowns) != 1 || rep.Unknowns[0].Call != "child" || rep.Unknowns[0].Extent != "call" {
						t.Fatalf("expected only the call in the child expression unresolved, got %+v", rep.Unknowns)
					}
				} else if len(rep.Unknowns) != 0 {
					t.Fatalf("%s: expected 0 unknowns, got %+v", name, rep.Unknowns)
				}
				return rep
			}
			web := s.lang == "js" || s.lang == "ts" || s.lang == "tsx"
			requireComparisonFacts(t, inspect(s.test), web)
			target := s.path + "::" + s.test
			d := comparedFacts(t, target, target, "Test", "skipped")
			skipped := observed(d, "skipped", "", query.False)
			if len(d.Rows) != 1 || len(skipped.Left) != 1 || skipped.Left[0].Subject != "Test#0" || !reflect.DeepEqual(skipped.Left, skipped.Right) {
				t.Fatalf("lost matching evidence: %+v", d)
			}
			if web {
				requireComparisonFacts(t, inspect("deep"), false)
			}
			if s.lang == "tsx" {
				requireComparisonFacts(t, inspect("jsx"), true)
				requireComparisonFacts(t, inspect("jsx child"), true)
			}
		})
	}
}

func requireComparisonFacts(t *testing.T, rep *engine.FactReport, identity bool) {
	t.Helper()
	checks := 0
	for _, e := range rep.Entities {
		if e.Kind == "Check" {
			checks++
		}
	}
	if checks != 1 || rep.Truncated {
		t.Fatalf("expected one complete check, got %d, truncated %t", checks, rep.Truncated)
	}

	for _, tc := range []struct {
		name, arg string
		want      bool
	}{
		{"check_operator", "identity", identity},
		{"check_operator", "equal", !identity},
		{"check_kind", "relationship", identity},
		{"check_kind", "equality", !identity},
		{"check_kind", "cardinality", false},
	} {
		want := query.False
		if tc.want {
			want = query.True
		}
		if got, ok := findEntityFact(rep, "Check", tc.name, tc.arg); !ok || got != want {
			t.Errorf("%s(%s) = %s, want %s", tc.name, tc.arg, got, want)
		}
	}
}

func TestFactsBoundedLargeDeclaration(t *testing.T) {
	var b strings.Builder
	b.WriteString("def compute(n):\n    return n + 1\n\ndef test_large():\n")
	for i := 0; i < 30; i++ {
		fmt.Fprintf(&b, "    v%d = compute(%d)\n", i, i)
	}
	b.WriteString("    assert v0 == 1\n\n")
	b.WriteString("def test_small():\n    v0 = compute(0)\n    assert v0 == 1\n")

	initFactTestRepo(t, map[string]string{"test_large.py": b.String()})

	largeRep, err := engine.InspectFacts(engine.Options{}, "test_large.py::test_large", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if !largeRep.Truncated || len(largeRep.Warnings) == 0 {
		t.Fatalf("expected explicit truncation marker and warnings on large declaration, got truncated=%v warnings=%v", largeRep.Truncated, largeRep.Warnings)
	}
	var sawTruncatedEntity bool
	for _, e := range largeRep.Entities {
		if e.Truncated && len(e.TruncatedFacts) > 0 {
			sawTruncatedEntity = true
			break
		}
	}
	if !sawTruncatedEntity {
		t.Fatalf("expected at least one entity marked Truncated with TruncatedFacts")
	}

	const large, small = "test_large.py::test_large", "test_large.py::test_small"
	d := comparedFacts(t, large, small, "Test", "consistent")
	if !d.Left.Truncated || len(d.Left.Warnings) == 0 || d.Right.Truncated || len(d.Right.Warnings) != 0 {
		t.Fatalf("wrong cap attribution: %+v / %+v", d.Left, d.Right)
	}
	n := 0
	for _, row := range d.Rows {
		n += len(row.Left)
		for _, ref := range row.Left {
			if ref.Subject != "Test#0" || len(ref.Arguments) != 2 {
				t.Fatalf("missing local arguments: %+v", ref)
			}
		}
	}
	if n != 256 {
		t.Fatalf("evaluated %d combinations", n)
	}
	rev := comparedFacts(t, small, large, "", "consistent")
	if !reflect.DeepEqual(rev.Right, d.Left) || !reflect.DeepEqual(rev.Left, d.Right) {
		t.Fatal("reversal changed truncation")
	}
	narrow := comparedFacts(t, large, small, "Check", "check_kind")
	if narrow.Left.Truncated || len(narrow.Left.Warnings) != 0 {
		t.Fatal("leaked cap for an unrequested fact")
	}
}

func TestFactsDiffLocalEvidence(t *testing.T) {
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
    assert x == [1]

def test_reordered_b():
    x = compute()
    assert x == [1]
    assert isinstance(x, list)

def test_unrelated_alpha():
    cfg = load_cfg()
    a = fetch_user()
    assert a == "alice"

def test_unrelated_beta():
    cfg = load_cfg()
    b = calc_tax()
    assert b > 0
`
	initFactTestRepo(t, map[string]string{"test_diff.py": src})

	const base = "test_diff.py::test_"
	for _, other := range []string{"eq", "eq_with_extra_setup"} {
		d := comparedFacts(t, base+"size", base+other, "", "establishes")
		cardinality := observed(d, "establishes", "cardinality", query.True)
		equality := observed(d, "establishes", "equality", query.True)
		// Comparing len(x) to 1 checks cardinality on x and equality on len(x).
		if len(cardinality.Left) != 1 || len(cardinality.Right) != 0 || len(equality.Left) != 1 || len(equality.Right) != 1 ||
			cardinality.Left[0].Subject == equality.Left[0].Subject {
			t.Fatalf("%s: cardinality=%+v equality=%+v", other, cardinality, equality)
		}
	}
	reordered := comparedFacts(t, base+"reordered_a", base+"reordered_b", "Check", "check_kind")
	for i, choice := range []string{"type", "equality"} {
		row := observed(reordered, "check_kind", choice, query.True)
		if len(row.Left) != 1 || row.Left[0].Subject != fmt.Sprintf("Check#%d", i) ||
			len(row.Right) != 1 || row.Right[0].Subject != fmt.Sprintf("Check#%d", 1-i) {
			t.Fatalf("lost local check positions: %+v", row)
		}
	}
	// Shared setup gives no evidence about the two unrelated assertions.
	shared := comparedFacts(t, base+"unrelated_alpha", base+"unrelated_beta", "Check", "check_operator")
	equal := observed(shared, "check_operator", "equal", query.True)
	other := observed(shared, "check_operator", "equal", query.False)
	if len(equal.Left) != 1 || len(equal.Right) != 0 || len(other.Right) != 1 || len(other.Left) != 0 {
		t.Fatalf("unrelated checks: %+v", shared.Rows)
	}

	// The unused setup operation on the right shifts the constrained operation.
	var out bytes.Buffer
	args := []string{"facts", "--diff", "--fact", "independently_constrains"}
	targets := []string{base + "eq", base + "eq_with_extra_setup"}
	if err := runTo(append(args, "--format", "json", targets[0], targets[1]), &out); err != nil {
		t.Fatal(err)
	}
	var d engine.FactDiff
	if err := json.Unmarshal(out.Bytes(), &d); err != nil {
		t.Fatal(err)
	}
	relation := observed(&d, "independently_constrains", "", query.True)
	setup := observed(&d, "independently_constrains", "", query.False)
	want := func(refs []engine.FactRef, target string) bool {
		return reflect.DeepEqual(refs, []engine.FactRef{{Subject: "Check#0", Arguments: []string{target}}})
	}
	if !want(relation.Left, "Operation#0") || !want(relation.Right, "Operation#1") || setup.Left == nil || len(setup.Left) != 0 || !want(setup.Right, "Operation#0") {
		t.Fatalf("relation arguments lost: %+v", d)
	}
	out.Reset()
	if err := runTo(append(args, targets...), &out); err != nil {
		t.Fatal(err)
	}
	for _, refs := range [][]engine.FactRef{relation.Left, relation.Right} {
		if !strings.Contains(out.String(), refs[0].Subject+"("+refs[0].Arguments[0]+")") {
			t.Fatalf("missing local relation %v", refs)
		}
	}
}

func TestFactsTargetLabels(t *testing.T) {
	const path = "labels.test.js"
	const first, second, literal, disputed = path + "::case", path + "::case #2", path + "::exact #2", path + "::shared #2"
	files := map[string]string{path: `function compute() { return 3 }
test("case", () => { expect(compute()).toBe(3) })
test("case", () => { expect(compute()).toStrictEqual(3) })
test("exact #2", () => { expect(compute()).toBe(3) })
test("shared", () => { expect(compute()).toBe(3) })
test("shared", () => { expect(compute()).toStrictEqual(3) })
test("shared #2", () => { expect(compute()).toBe(3) })
`}
	initFactTestRepo(t, files)
	plan, err := query.Compile([]query.Source{{Name: "identity.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: Probe
  title: Check identity
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: c
    where:
      fact: [check_operator, c, identity]
  witness: source_span
  risk: Probe
  advice: Probe
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	o := engine.Options{}
	d := comparedFacts(t, first, second, "Check", "check_operator")
	row := observed(d, "check_operator", "identity", query.True)
	if len(row.Left) != 1 || len(row.Right) != 0 {
		t.Fatalf("wrong checks: %+v", d)
	}
	for _, tc := range []struct {
		target string
		truth  query.Truth
	}{{first, query.True}, {second, query.False}, {literal, query.True}} {
		_, label, _ := strings.Cut(tc.target, "::")
		rep, err := engine.InspectFacts(o, tc.target, "Check", "check_operator")
		if err != nil || rep.Test != label {
			t.Fatalf("%s: %+v %v", label, rep, err)
		}
		if got, _ := findEntityFact(rep, "Check", "check_operator", "identity"); got != tc.truth {
			t.Errorf("%s: got %s", label, got)
		}
		why, err := engine.ExplainRule(plan, o, "Probe", tc.target)
		if err != nil || why.Test != label || len(why.Bindings) != 1 || why.Bindings[0].Truth != tc.truth {
			t.Fatalf("%s: %+v %v", label, why, err)
		}
	}
	if _, err := engine.InspectFactsDiff(o, first, disputed, "", ""); err == nil {
		t.Fatal("compared arbitrary duplicate")
	}
	if _, err := engine.InspectFacts(o, disputed, "", ""); err == nil {
		t.Fatal("inspected arbitrary duplicate")
	}
	if _, err := engine.ExplainRule(plan, o, "Probe", disputed); err == nil {
		t.Fatal("explained arbitrary duplicate")
	}
	plan.Rules[0].Examples = []query.Example{
		{Name: "first", Surface: "js", Target: first, Files: files, Expect: "match"},
		{Name: "second", Surface: "js", Target: second, Files: files, Expect: "clear"},
		{Name: "ambiguous", Surface: "js", Target: disputed, Files: files, Expect: "match"},
		{Name: "missing", Surface: "js", Target: path + "::absent", Files: files, Expect: "match"},
	}
	rep, err := engine.TestRuleExamples(plan, o)
	if err != nil || rep.Passed != 2 || len(rep.Failures) != 2 || rep.Failures[0].Got != "ambiguous_target" || rep.Failures[1].Got != "missing_target" {
		t.Fatalf("selection: %+v %v", rep, err)
	}
}

func TestFactsMarkedPairs(t *testing.T) {
	prodSrc := `def compute_list(n):
    return [n, n + 1]

def compute_text():
    return "ok"

def compute_num():
    return 42

def format_msg(s):
    return str("status: " + s)
`
	src := `from prod import compute_list, compute_num, format_msg

# Pair 1 (T703): cardinality vs equality on production call
def test_t703_pos():
    x = compute_list(1)
    assert len(x) == 2

def test_t703_ctrl():
    x = compute_list(1)
    assert x == [1, 2]

# Pair 2 (T625): universal predicate on dynamic iterable accepts empty input vs exact equality
def test_t625_pos():
    rows = fetch()
    assert all(v > 0 for v in rows)

def test_t625_ctrl():
    rows = fetch()
    assert rows == [1, 2]

# Pair 3 (T307): input fragment vs a check the input fails
def test_t307_pos():
    x = format_msg("ok")
    assert "ok" in x

def test_t307_ctrl():
    x = format_msg("ok")
    assert x == "status: ok"

# Pair 4 (T405): true constant vs result check
def test_t405_pos():
    x = compute_num()
    assert True

def test_t405_ctrl():
    x = compute_num()
    assert x == 42

# Pair 5 (T306): exclusion-only check (accepts empty output) vs exact equality
def test_t306_pos():
    x = format_msg("ok")
    assert "err" not in x

def test_t306_ctrl():
    x = format_msg("ok")
    assert x == "status: ok"

# Pair 6 (T408): inert bare comparison vs asserted comparison
def test_t408_pos():
    x = compute_num()
    x == 42

def test_t408_ctrl():
    x = compute_num()
    assert x == 42

`
	initFactTestRepo(t, map[string]string{
		"prod.py":       prodSrc,
		"test_pairs.py": src,
	})

	// Run production engine.Scan with the bundled catalog to prove every named rule
	// actually fires on its positive test and clears on its control test.
	plan := bundledPlanForTests(t)
	scanRep, err := engine.Scan(plan, engine.Options{
		Severity:   "low",
		Frameworks: frameworks.Builtin(),
		Paths:      []string{"test_pairs.py"},
	})
	if err != nil {
		t.Fatalf("engine.Scan: %v", err)
	}
	fired := map[string]map[string]bool{}
	for _, g := range scanRep.Groups {
		if fired[g.Test] == nil {
			fired[g.Test] = map[string]bool{}
		}
		for _, f := range g.Findings {
			fired[g.Test][f.Rule.ID] = true
		}
	}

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
		{"T625", "test_t625_pos", "test_t625_ctrl", "Check", "check_operator", "truthy", [2]query.Truth{query.True, query.False}},
		{"T307", "test_t307_pos", "test_t307_ctrl", "Check", "check_operator", "contains", [2]query.Truth{query.True, query.False}},
		{"T405", "test_t405_pos", "test_t405_ctrl", "Check", "check_operator", "constant", [2]query.Truth{query.True, query.False}},
		{"T306", "test_t306_pos", "test_t306_ctrl", "Check", "check_operator", "excludes", [2]query.Truth{query.True, query.False}},
		{"T408", "test_t408_pos", "test_t408_ctrl", "Check", "check_operator", "inert", [2]query.Truth{query.True, query.False}},
	}

	seenRules := map[string]bool{}
	for _, tc := range pairs {
		if seenRules[tc.rule] {
			t.Fatalf("duplicate rule %s in TestFactsMarkedPairs", tc.rule)
		}
		seenRules[tc.rule] = true
	}

	for _, tc := range pairs {
		t.Run(tc.rule, func(t *testing.T) {
			if !fired[tc.pos][tc.rule] {
				t.Fatalf("%s did NOT fire on positive %s under production engine.Scan (fired=%v)", tc.rule, tc.pos, fired[tc.pos])
			}
			if fired[tc.ctrl][tc.rule] {
				t.Fatalf("%s unexpectedly fired on control %s under production engine.Scan (fired=%v)", tc.rule, tc.ctrl, fired[tc.ctrl])
			}
			diff := comparedFacts(t, "test_pairs.py::"+tc.pos, "test_pairs.py::"+tc.ctrl, tc.kind, tc.fact)
			pos := observed(diff, tc.fact, tc.arg, tc.expect[0])
			ctrl := observed(diff, tc.fact, tc.arg, tc.expect[1])
			if len(pos.Left) == 0 || len(pos.Right) != 0 || len(ctrl.Right) == 0 {
				t.Fatalf("%s %s(%s): positive=%+v control=%+v", tc.rule, tc.fact, tc.arg, pos, ctrl)
			}
			if tc.rule == "T625" {
				posExplain, err := engine.ExplainRule(plan, engine.Options{}, "T625", "test_pairs.py::"+tc.pos)
				if err != nil {
					t.Fatalf("ExplainRule(T625, %s): %v", tc.pos, err)
				}
				if len(posExplain.Bindings) != 1 || posExplain.Bindings[0].Truth != query.True {
					t.Fatalf("T625 positive explain expected 1 true binding, got %+v", posExplain.Bindings)
				}
				sawUniversal, sawEmptyInput, sawIterable := false, false, false
				for _, st := range posExplain.Bindings[0].Steps {
					switch st.Op {
					case "check.universal":
						sawUniversal = st.Truth == query.True
					case "check.empty_input":
						sawEmptyInput = st.Truth == query.True
					case "possibly_empty_iterable":
						sawIterable = st.Truth == query.True
					}
				}
				if !sawUniversal || !sawEmptyInput || !sawIterable {
					t.Fatalf("T625 positive explain missing subject.iterable proof steps (universal=%v empty_input=%v possibly_empty_iterable=%v): %+v",
						sawUniversal, sawEmptyInput, sawIterable, posExplain.Bindings[0].Steps)
				}
				emptyProbePath := filepath.Join(t.TempDir(), "empty_input_probe.yaml")
				const emptyProbeYAML = `schema: thinmint.rules/v1
rules:
- id: P_EMPTY_INPUT
  title: Probe check.empty_input
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      call: [check.empty_input, c]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
`
				if err := os.WriteFile(emptyProbePath, []byte(emptyProbeYAML), 0o644); err != nil {
					t.Fatal(err)
				}
				emptyPlan, err := compile(emptyProbePath, false)
				if err != nil {
					t.Fatalf("compile empty_input probe: %v", err)
				}
				ctrlExplain, err := engine.ExplainRule(emptyPlan, engine.Options{}, "P_EMPTY_INPUT", "test_pairs.py::"+tc.ctrl)
				if err != nil {
					t.Fatalf("ExplainRule(P_EMPTY_INPUT, %s): %v", tc.ctrl, err)
				}
				if len(ctrlExplain.Bindings) != 1 || ctrlExplain.Bindings[0].Truth != query.Unknown {
					t.Fatalf("T625 control expected check.empty_input=unknown on missing subject.iterable, got %+v", ctrlExplain.Bindings)
				}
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

	plan := bundledPlanForTests(t)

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

	// Cross-file support parity: helpers.py is loaded via snapshotOf so check_exact resolves
	// identically to Scan, producing zero unknowns and a decisive false binding on T703
	// backed by the extracted check in helpers.py.
	whyCross, err := engine.ExplainRule(plan, engine.Options{}, "T703", "test_explain.py::test_cross_file_helper")
	if err != nil {
		t.Fatalf("ExplainRule(cross-file): %v", err)
	}
	if whyCross.Skipped || whyCross.Incomplete || len(whyCross.Unknowns) != 0 {
		t.Fatalf("expected cross-file helper check_exact to resolve cleanly, got skipped=%v incomplete=%v unknowns=%+v", whyCross.Skipped, whyCross.Incomplete, whyCross.Unknowns)
	}
	if len(whyCross.Bindings) == 0 || whyCross.Bindings[0].Truth != query.False || whyCross.Bindings[0].Decisive == nil {
		t.Fatalf("expected decisive false T703 binding from resolved cross-file helper, got %+v", whyCross.Bindings)
	}
}

func constantSurfaceRule(t *testing.T, id, omit string) string {
	t.Helper()
	var examples []query.Example
	for _, surface := range language.Surfaces() {
		lang := surface.Name
		if lang == omit {
			continue
		}
		var path, source, support, definition string
		switch lang {
		case "go":
			path, source = "c_test.go", `package p
import "testing"
func TestC(t *testing.T){ if %s != 1 { t.Fatal() } }`
			support, definition = "prod.go", "package p\nfunc f() int { return 1 }"
		case "py":
			path, source = "test_c.py", "from prod import f\ndef test_c():\n    assert %s == 1\n"
			support, definition = "prod.py", "def f(): return 1"
		case "js", "ts", "tsx":
			path, source = "c.test."+lang, `import { f } from "./prod";
test("c",()=>{expect(%s).toStrictEqual(1)})`
			support, definition = "prod."+lang, "export function f(){ return 1 }"
		case "rs":
			path, source = "src/lib.rs", `fn f()->i32 { 1 }
#[test] fn c(){ assert_eq!(%s,1); }`
			support, definition = "Cargo.toml", "[package]\nname='fixture'\nversion='0.1.0'\nedition='2021'\n"
		default:
			t.Fatalf("missing constant check fixture for %s", lang)
		}
		for _, tc := range []struct{ subject, expect string }{{"1", "match"}, {"f()", "clear"}} {
			examples = append(examples, query.Example{Name: lang + "_" + tc.expect, Surface: lang, Expect: tc.expect, Files: map[string]string{path: fmt.Sprintf(source, tc.subject), support: definition}})
		}
	}
	data, err := json.Marshal(examples)
	if err != nil {
		t.Fatal(err)
	}
	return `  - id: ` + id + `
    title: Constant check
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        all:
          - fact: [check_operator, item, equal]
          - fact: [literal, item.subject]
          - fact: [literal, item.expected]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples: ` + string(data) + "\n"
}

func TestRuleExamplesAndReferenceByQuestion(t *testing.T) {
	// Every registered fact has a distinct description and an actual unknown condition,
	// and both Reference() and ReferenceByQuestion() include them.
	reg := engine.Registry()
	seenDesc := map[string]string{}
	for name := range reg.Facts {
		meta, ok := reg.FactDocs[name]
		if !ok || strings.TrimSpace(meta.Description) == "" || strings.TrimSpace(meta.Question) == "" || strings.TrimSpace(meta.UnknownWhen) == "" {
			t.Errorf("fact %s missing distinct FactDocs fields: %+v", name, meta)
			continue
		}
		if prev, dup := seenDesc[meta.Description]; dup {
			t.Errorf("facts %s and %s share generic description %q", prev, name, meta.Description)
		}
		seenDesc[meta.Description] = name
	}
	if reg.FactDocs["unknown_hides_check"].UnknownWhen != "never" {
		t.Errorf("two-valued unknown_hides_check must report unknown_when='never', got %q", reg.FactDocs["unknown_hides_check"].UnknownWhen)
	}
	byEntity := reg.Reference(nil)
	byQ := reg.ReferenceByQuestion(nil)
	for _, want := range []string{"## What can stop a test early", "`on_modeled_path(", "`exit_kind(", "`exit_caught(", "(unknown when: never)"} {
		if !strings.Contains(byQ, want) {
			t.Errorf("ReferenceByQuestion missing %q", want)
		}
	}
	if !strings.Contains(byEntity, "(unknown when: never)") {
		t.Errorf("Reference() missing %q", "(unknown when: never)")
	}

	// Every bundled rule answers for every supported language, with examples or a reason.
	bundled := bundledPlanForTests(t)
	bundledRep, err := engine.TestRuleExamples(bundled, engine.Options{RequireExamples: true, RequireSurfaces: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(bundledRep.Failures) != 0 {
		t.Fatalf("bundled inline examples failed (%d/%d passed): %+v", bundledRep.Passed, bundledRep.Total, bundledRep.Failures)
	}
	if len(bundledRep.Coverage) != len(bundled.Rules) {
		t.Fatalf("coverage length %d != live catalog rules %d", len(bundledRep.Coverage), len(bundled.Rules))
	}
	works := map[string]bool{}
	for _, cov := range bundledRep.Coverage {
		for _, s := range cov.Supported {
			works[s] = true
		}
	}
	for _, s := range language.Surfaces() {
		if !works[s.Name] {
			t.Errorf("supported surface %q has no passing positive+control inline example pair", s.Name)
		}
	}

	unknownsPreds, err := os.ReadFile("predicates/unknowns.yaml")
	if err != nil {
		t.Fatal(err)
	}
	compileOne := func(t *testing.T, yamlText string) *query.Plan {
		t.Helper()
		p, err := query.Compile([]query.Source{
			{Name: "predicates/unknowns.yaml", Data: unknownsPreds},
			{Name: "ex.yaml", Data: []byte(yamlText)},
		}, reg)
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
        fact: [check_operator, item, constant]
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

		// Separate false-and-unknown control: fact [skipped, test] returns definite
		// false on test_u, while observations_complete(op) is unknown due to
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
          - fact: [skipped, test]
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
        fact: [check_operator, item, constant]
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
        fact: [check_operator, item, constant]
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
        witness_value: nonexistent_witness_value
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
		mutated := strings.Replace(orig, "- call: [check.positive_constant, item]", "- fact: [check_operator, item, equal]", 1)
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

	// Zero-example qualification, capability-matrix surface rejection, and structured witness rejection
	// when ONLY f.Evidence prose contains the requested string.
	t.Run("qualification_surface_and_structured_witness_checks", func(t *testing.T) {
		// 1. Zero-example rule fails when RequireExamples is true, while normal loading/running stays separate.
		zeroYAML := `schema: thinmint.rules/v1
rules:
  - id: ZeroEx
    title: No examples rule
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, constant]
    witness: source_span
    risk: Risk.
    advice: Advice.
`
		zeroPlan := compileOne(t, zeroYAML)
		if rep, err := engine.TestRuleExamples(zeroPlan, engine.Options{RequireExamples: true}); err != nil || rep.Passed != 0 || len(rep.Failures) != 1 || rep.Failures[0].Got != "no_examples" {
			t.Fatalf("expected no_examples failure under RequireExamples, got rep=%+v err=%v", rep, err)
		}

		// 1b. Removing either half of a required positive/control pair MUST fail under RequireExamples.
		mkPairRule := func(includeMatch, includeControl bool) string {
			var b strings.Builder
			b.WriteString(`schema: thinmint.rules/v1
rules:
  - id: PairReq
    title: Constant check
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, constant]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
`)
			if includeMatch {
				b.WriteString(`      - name: py_match
        surface: py
        expect: match
        files:
          test_p.py: |
            def test_p():
                assert True
`)
			}
			if includeControl {
				b.WriteString(`      - name: py_control
        surface: py
        expect: clear
        files:
          test_p.py: |
            def test_p():
                assert compute() == 1
`)
			}
			return b.String()
		}
		if rep, err := engine.TestRuleExamples(compileOne(t, mkPairRule(true, true)), engine.Options{RequireExamples: true}); err != nil || rep.Passed != 2 || len(rep.Failures) != 0 {
			t.Fatalf("expected full pair to pass RequireExamples, got rep=%+v err=%v", rep, err)
		}
		if rep, err := engine.TestRuleExamples(compileOne(t, mkPairRule(false, true)), engine.Options{RequireExamples: true}); err != nil || len(rep.Failures) != 1 || rep.Failures[0].Got != "missing_positive" {
			t.Fatalf("expected removing positive to fail with missing_positive, got rep=%+v err=%v", rep, err)
		}
		if rep, err := engine.TestRuleExamples(compileOne(t, mkPairRule(true, false)), engine.Options{RequireExamples: true}); err != nil || len(rep.Failures) != 1 || rep.Failures[0].Got != "missing_control" {
			t.Fatalf("expected removing control to fail with missing_control, got rep=%+v err=%v", rep, err)
		}

		// 2. Capability-matrix surface rejection: only Python has exception handlers.
		unsupportedSurfaceYAML := `schema: thinmint.rules/v1
rules:
  - id: UnsupSurf
    title: Check in an exception handler
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        exists:
          from: item.regions
          as: region
          where:
            fact: [region_kind, region, handler]
    witness: typed_value
    risk: Risk.
    advice: Advice.
    examples:
      - name: go_unsupported
        surface: go
        expect: match
        files:
          a_test.go: |
            package p
            import "testing"
            func TestX(t *testing.T) {
                if 1 != 1 { t.Fatal() }
            }
`
		if rep, err := engine.TestRuleExamples(compileOne(t, unsupportedSurfaceYAML), engine.Options{}); err != nil || rep.Passed != 0 || len(rep.Failures) != 1 || rep.Failures[0].Got != "unsupported_surface" {
			t.Fatalf("expected unsupported_surface failure for a handler on go, got rep=%+v err=%v", rep, err)
		}

		// 2b. Negated ordinary facts do NOT become positive surface prerequisites:
		// a Go check can exclude handlers.
		negatedFactYAML := `schema: thinmint.rules/v1
rules:
  - id: NegOrdinary
    title: Constant check outside a handler
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        all:
          - fact: [check_operator, item, equal]
          - fact: [literal, item.subject]
          - fact: [literal, item.expected]
          - not:
              exists:
                from: item.regions
                as: region
                where:
                  fact: [region_kind, region, handler]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: go_match
        surface: go
        expect: match
        files:
          const_test.go: |
            package p
            import "testing"
            func TestConst(t *testing.T) {
                if 1 != 1 {
                    t.Fatal("impossible")
                }
            }
      - name: go_control
        surface: go
        expect: clear
        files:
          const_test.go: |
            package p
            import "testing"
            func compute() int { return 1 }
            func TestComputed(t *testing.T) {
                if compute() != 1 {
                    t.Fatal("wrong")
                }
            }
`
		if rep, err := engine.TestRuleExamples(compileOne(t, negatedFactYAML), engine.Options{}); err != nil || rep.Passed != 2 || len(rep.Failures) != 0 {
			t.Fatalf("expected negated ordinary fact on go to preserve runtime semantics and pass, got rep=%+v err=%v", rep, err)
		}

		// 3. Structured witness check MUST fail when only f.Evidence prose contains the string
		// ("True" is in f.Evidence, NOT in f.Witness.Value "literal boolean constant always passes")
		// AND MUST fail when witness_value is only a substring of the real f.Witness.Value.
		proseOnlyYAML := `schema: thinmint.rules/v1
rules:
  - id: ProseWitness
    title: Constant check
    scope: test
    severity: high
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, constant]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: prose_only_must_fail
        surface: py
        expect: match
        witness_value: "True"
        files:
          test_c.py: |
            def test_c():
                assert True
      - name: substring_must_fail
        surface: py
        expect: match
        witness_type: source_span
        witness_value: literal boolean
        files:
          test_c.py: |
            def test_c():
                assert True
      - name: structured_witness_passes
        surface: py
        expect: match
        witness_type: source_span
        witness_value: literal boolean constant always passes
        files:
          test_c.py: |
            def test_c():
                assert True
`
		rep, err := engine.TestRuleExamples(compileOne(t, proseOnlyYAML), engine.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Total != 3 || rep.Passed != 1 || len(rep.Failures) != 2 ||
			rep.Failures[0].Example != "prose_only_must_fail" || rep.Failures[0].Got != "evidence_mismatch" ||
			rep.Failures[1].Example != "substring_must_fail" || rep.Failures[1].Got != "evidence_mismatch" {
			t.Fatalf("expected prose_only_must_fail and substring_must_fail to fail with evidence_mismatch, and structured_witness_passes to pass, got %+v", rep)
		}

		// 3b. Backslash relative paths in files, target, and span must normalize identically on all hosts.
		backslashPathYAML := `schema: thinmint.rules/v1
rules:
  - id: BackslashPath
    title: Constant check
    scope: test
    severity: high
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, constant]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: backslash_target_and_span
        surface: py
        expect: match
        target: 'sub\test_c.py::test_c'
        span: 'sub\test_c.py:2'
        witness_type: source_span
        witness_value: literal boolean constant always passes
        files:
          'sub\test_c.py': |
            def test_c():
                assert True
          'sub\test_other.py': |
            def test_other():
                assert compute() == 1
`
		if rep, err := engine.TestRuleExamples(compileOne(t, backslashPathYAML), engine.Options{}); err != nil || rep.Passed != 1 || len(rep.Failures) != 0 {
			t.Fatalf("expected backslash relative path in files, target, and span to resolve and pass, got rep=%+v err=%v", rep, err)
		}

		// 4. Production selection parity past TraceRule's 64-binding cap:
		// a matching check at position 65 MUST be detected (so expect: clear fails
		// and expect: match at that exact span passes), and skipping every target
		// MUST fail with no_evaluated_targets rather than earning clear.
		var checks65Late, checks65Early strings.Builder
		checks65Late.WriteString("def test_many():\n    x = compute()\n")
		for i := range 64 {
			fmt.Fprintf(&checks65Late, "    assert x == %d\n", i)
		}
		checks65Late.WriteString("    assert True\n") // line 67

		checks65Early.WriteString("def test_many():\n    x = compute()\n    assert True\n") // line 3
		for i := range 64 {
			fmt.Fprintf(&checks65Early, "    assert x == %d\n", i)
		}

		indentYAML := func(s string) string {
			return "            " + strings.ReplaceAll(strings.TrimSuffix(s, "\n"), "\n", "\n            ") + "\n"
		}
		boundaryYAML := `schema: thinmint.rules/v1
rules:
  - id: BoundaryCheck
    title: Constant check
    scope: test
    severity: high
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, constant]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: pos65_clear_must_fail
        surface: py
        expect: clear
        files:
          test_b.py: |
` + indentYAML(checks65Late.String()) + `      - name: pos65_match_passes
        surface: py
        expect: match
        span: test_b.py:67
        files:
          test_b.py: |
` + indentYAML(checks65Late.String()) + `      - name: pos1_match_passes
        surface: py
        expect: match
        span: test_b.py:3
        files:
          test_b.py: |
` + indentYAML(checks65Early.String()) + `      - name: all_skipped_must_fail
        surface: py
        expect: clear
        files:
          test_s.py: |
            import pytest
            @pytest.mark.skip
            def test_skipped():
                assert True
`
		brep, err := engine.TestRuleExamples(compileOne(t, boundaryYAML), engine.Options{})
		if err != nil {
			t.Fatal(err)
		}
		if brep.Total != 4 || brep.Passed != 2 || len(brep.Failures) != 2 ||
			brep.Failures[0].Example != "pos65_clear_must_fail" || brep.Failures[0].Got != "match" ||
			brep.Failures[1].Example != "all_skipped_must_fail" || brep.Failures[1].Got != "no_evaluated_targets" {
			t.Fatalf("unexpected boundary/skipped results: %+v", brep)
		}

		// Retain the intentional pytest.skip suppression control:
		// a conditional ambient skip is discovered (not unconditionally skipped) and
		// suppressed from T622 (1 test, 0 unconditionally skipped, 0 findings), while
		// TestRuleExamples rejects an unconditionally skipped test as an expect:clear control.
		skipSrc := "import os\nimport pytest\nfrom shop import compute\ndef test_env_skip():\n    if os.environ.get(\"CI\"):\n        pytest.skip(\"ci\")\n    assert compute() == 1\n"
		initFactTestRepo(t, map[string]string{
			"shop.py":     "def compute():\n    return 1\n",
			"test_env.py": skipSrc,
		})
		skipRep, err := engine.Scan(bundled, engine.Options{
			Severity:   "low",
			Frameworks: frameworks.Builtin(),
			Paths:      []string{"test_env.py"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if skipRep.Run.Tests != 1 || skipRep.Run.Skipped != 0 || len(skipRep.Groups) != 0 {
			t.Fatalf("expected conditional pytest.skip ambient control to be discovered and suppressed (1 test, 0 skipped, 0 groups), got tests=%d skipped=%d groups=%d", skipRep.Run.Tests, skipRep.Run.Skipped, len(skipRep.Groups))
		}
	})

	// Real CLI `thinmint rules test` enforcement:
	// (a) rule with 0 examples fails,
	// (b) per-rule supported-surface obligation fails even when another rule covers that surface,
	// (c) removing a rule condition fails its control and names it,
	// (d) complete bundle covering every supported surface passes.
	t.Run("real_cli_rules_test_enforcement", func(t *testing.T) {
		runCLI := func(yamlText string) (string, error) {
			t.Helper()
			dir := t.TempDir()
			bundle := filepath.Join(dir, "bundle.yaml")
			if err := os.WriteFile(bundle, []byte(yamlText), 0o600); err != nil {
				t.Fatal(err)
			}
			// Capture JSON output by running via run() with --format json.
			oldStdout := os.Stdout
			rPipe, wPipe, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			os.Stdout = wPipe
			runErr := run([]string{"rules", "test", "--format", "json", bundle})
			_ = wPipe.Close()
			os.Stdout = oldStdout
			var buf bytes.Buffer
			_, _ = buf.ReadFrom(rPipe)
			_ = rPipe.Close()
			return buf.String(), runErr
		}

		// (a) Zero examples must fail via real CLI.
		out, err := runCLI(`schema: thinmint.rules/v1
rules:
  - id: CliZero
    title: Zero examples
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, equal]
    witness: source_span
    risk: Risk.
    advice: Advice.
`)
		if err == nil || !strings.Contains(out, `"got":"no_examples"`) {
			t.Fatalf("expected CLI rules test to fail with no_examples, err=%v out=%s", err, out)
		}

		// (b) Project-pack workflow: a Python-only custom rule pack
		// using a cross-surface fact (positive_constant) MUST PASS `thinmint rules test <path>`
		// with Python examples alone.
		pyProjectPack := `schema: thinmint.rules/v1
rules:
  - id: PyProjectConst
    title: Python-only project rule
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [check_operator, item, constant]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: py_match
        surface: py
        expect: match
        span: test_p.py:2
        witness_type: source_span
        files:
          test_p.py: |
            def test_p():
                assert True
      - name: py_control
        surface: py
        expect: clear
        files:
          test_p.py: |
            def test_p():
                assert compute() == 1
`
		out, err = runCLI(pyProjectPack)
		if err != nil {
			t.Fatalf("expected Python-only project pack to pass CLI rules test, err=%v out=%s", err, out)
		}

		// Verify format validation and text/json/rules-file handling via CLI contract:
		// --format bogus and undeclared --rules alias must fail; --format text and --rules-file must pass.
		packDir := t.TempDir()
		packFile := filepath.Join(packDir, "pack.yaml")
		if err := os.WriteFile(packFile, []byte(pyProjectPack), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := run([]string{"rules", "test", "--format", "bogus", packFile}); err == nil || !strings.Contains(err.Error(), "invalid format") {
			t.Fatalf("expected --format bogus to fail with invalid format, got err=%v", err)
		}
		if err := run([]string{"rules", "test", "--rules", packFile}); err == nil {
			t.Fatalf("expected undeclared --rules alias to fail")
		}
		if err := run([]string{"rules", "test", "--format", "text", "--rules-file", packFile}); err != nil {
			t.Fatalf("expected --format text --rules-file to pass, got err=%v", err)
		}

		// Scan JSON reports must omit rule authoring examples while keeping finding IDs,
		// witnesses, and schema examples intact.
		initFactTestRepo(t, map[string]string{
			"test_multi.py": "def test_one():\n    assert True\ndef test_two():\n    assert True\n",
		})
		packPlan := compileOne(t, pyProjectPack)
		scanRep, err := engine.Scan(packPlan, engine.Options{
			Severity:   "low",
			Frameworks: frameworks.Builtin(),
			Paths:      []string{"test_multi.py"},
		})
		if err != nil {
			t.Fatal(err)
		}
		if len(scanRep.Groups) != 2 {
			t.Fatalf("expected 2 finding groups, got %d", len(scanRep.Groups))
		}
		for _, g := range scanRep.Groups {
			if len(g.Findings) != 1 || g.Findings[0].ID == "" || g.Findings[0].Witness == nil {
				t.Fatalf("expected non-empty finding ID and witness, got %+v", g.Findings)
			}
		}
		rawReport, err := json.Marshal(scanRep)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(rawReport), `"examples"`) {
			t.Fatalf("scan JSON report must omit rule authoring examples, got %s", string(rawReport))
		}
		schemaBytes := reg.Schema()
		if !strings.Contains(string(schemaBytes), `"examples"`) {
			t.Fatalf("schema must retain examples definition")
		}
		// JSON-syntax rule bundles with "examples" must also compile, round-trip, and run.
		jsonPack := `{
  "schema": "thinmint.rules/v1",
  "rules": [{
    "id": "JsonPackConst",
    "title": "JSON constant rule",
    "scope": "test",
    "severity": "low",
    "claim": "cannot_fail",
    "select": {"from": "test.checks", "as": "item", "where": {"fact": ["check_operator", "item", "constant"]}},
    "witness": "source_span",
    "risk": "Risk.",
    "advice": "Advice.",
    "examples": [
      {"name": "py_match", "surface": "py", "expect": "match", "files": {"test_j.py": "def test_j():\n    assert True\n"}},
      {"name": "py_control", "surface": "py", "expect": "clear", "files": {"test_j.py": "def test_j():\n    assert compute() == 1\n"}}
    ]
  }]
}`
		jPlan, err := query.Compile([]query.Source{{Name: "pack.json", Data: []byte(jsonPack)}}, reg)
		if err != nil {
			t.Fatalf("compile JSON rule bundle: %v", err)
		}
		if jRep, err := engine.TestRuleExamples(jPlan, engine.Options{RequireExamples: true}); err != nil || jRep.Passed != 2 || len(jRep.Failures) != 0 {
			t.Fatalf("expected JSON rule bundle examples to pass, err=%v rep=%+v", err, jRep)
		}
		var roundTripped query.Rule
		ruleJSON, err := json.Marshal(jPlan.Rules[0])
		if err != nil || json.Unmarshal(ruleJSON, &roundTripped) != nil || len(roundTripped.Examples) != 2 {
			t.Fatalf("expected query.Rule JSON round-trip to preserve 2 examples, err=%v got=%d", err, len(roundTripped.Examples))
		}

		full := "schema: thinmint.rules/v1\nrules:\n" + constantSurfaceRule(t, "ConstFull", "")
		if rep, err := engine.TestRuleExamples(compileOne(t, full), engine.Options{RequireExamples: true, RequireSurfaces: true}); err != nil || len(rep.Failures) != 0 || rep.Passed != 2*len(language.Surfaces()) {
			t.Fatalf("expected complete bundle to pass RequireSurfaces, err=%v rep=%+v", err, rep)
		}

		// Coverage from the first rule cannot fill a gap in the second.
		if rep, err := engine.TestRuleExamples(compileOne(t, full+constantSurfaceRule(t, "ConstMissingGo", "go")), engine.Options{RequireExamples: true, RequireSurfaces: true}); err != nil || len(rep.Failures) != 1 || rep.Failures[0].RuleID != "ConstMissingGo" || rep.Failures[0].Surface != "go" || rep.Failures[0].Got != "missing_surface" {
			t.Fatalf("expected RequireSurfaces to fail ConstMissingGo on go with missing_surface, err=%v rep=%+v", err, rep)
		}

		// (d) Removing a condition from a rule breaks its control and names the failing control via CLI!
		brokenYAML := `schema: thinmint.rules/v1
rules:
  - id: ConditionBroken
    title: Rule without its condition
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        all:
          - fact: [check_operator, item, equal]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          test_x.py: |
            def test_x():
                assert compute() == 1
      - name: py_control
        surface: py
        expect: clear
        files:
          test_x.py: |
            def test_x():
                assert compute() == 1
`
		out, err = runCLI(brokenYAML)
		if err == nil || !strings.Contains(out, `"rule_id":"ConditionBroken"`) || !strings.Contains(out, `"example":"py_control"`) || !strings.Contains(out, `"got":"match"`) {
			t.Fatalf("expected CLI rules test to fail ConditionBroken/py_control with got=match, err=%v out=%s", err, out)
		}
	})
}

func TestExplainRuleBlockingAttributionProofAndAggregateCap(t *testing.T) {
	var manyAssertions strings.Builder
	manyAssertions.WriteString("from prod import compute\ndef test_many_assertions():\n    x = compute(1)\n")
	for i := range 70 {
		fmt.Fprintf(&manyAssertions, "    assert x + %d == %d\n", i, i+2)
	}

	initFactTestRepo(t, map[string]string{
		"prod.py": `def compute(x):
    return x + 1
`,
		"test_attr.py": `from prod import compute

def test_t703_blocked_with_unrelated():
    got = compute(1)
    assert got is not None
    unrelated_log()
    verify(got)

def test_missing_ref_with_unrelated():
    unrelated_log()
    assert compute(1) == 2

def test_t405_match():
    assert True
`,
		"test_many.py": manyAssertions.String(),
	})

	plan := bundledPlanForTests(t)

	// 1. Per-binding blocking helper attribution: verify(got) is attributed to the
	// affected T703 binding, while unrelated_log() stays ONLY in declaration unknowns.
	repBlocked, err := engine.ExplainRule(plan, engine.Options{}, "T703", "test_attr.py::test_t703_blocked_with_unrelated")
	if err != nil {
		t.Fatal(err)
	}
	if len(repBlocked.Unknowns) < 2 {
		t.Fatalf("expected both unrelated_log and verify in declaration unknowns, got %+v", repBlocked.Unknowns)
	}
	foundBlocked := false
	for _, b := range repBlocked.Bindings {
		if b.Truth != query.Unknown {
			continue
		}
		foundBlocked = true
		if len(b.Blocking) == 0 {
			t.Fatalf("expected per-binding blocking helper on unknown T703 binding, got %+v", b)
		}
		sawVerify := false
		for _, u := range b.Blocking {
			if u.Call == "unrelated_log" {
				t.Fatalf("unrelated_log must NOT be attributed as blocking cause of got: %+v", b.Blocking)
			}
			if u.Call == "verify" {
				sawVerify = true
			}
		}
		if !sawVerify {
			t.Fatalf("expected verify in binding.Blocking, got %+v", b.Blocking)
		}
	}
	if !foundBlocked {
		t.Fatalf("expected an unknown T703 binding for test_t703_blocked_with_unrelated, got %+v", repBlocked.Bindings)
	}
	var textBuf strings.Builder
	writeWhyNot(&textBuf, repBlocked)
	outBlocked := textBuf.String()
	if !strings.Contains(outBlocked, "blocked by: verify") || strings.Contains(outBlocked, "blocked by: unrelated_log") {
		t.Fatalf("unexpected text attribution output:\n%s", outBlocked)
	}

	// 2. Missing reference must say so explicitly WITHOUT blaming unrelated_log().
	reg := engine.Registry()
	missingRefYAML := `schema: thinmint.rules/v1
rules:
  - id: MissingRef01
    title: Check message origin
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [production, item.message.origin]
    witness: source_span
    risk: Test risk.
    advice: Test advice.
`
	missingPlan, err := query.Compile([]query.Source{{Name: "missing.yaml", Data: []byte(missingRefYAML)}}, reg)
	if err != nil {
		t.Fatal(err)
	}
	repMissing, err := engine.ExplainRule(missingPlan, engine.Options{}, "MissingRef01", "test_attr.py::test_missing_ref_with_unrelated")
	if err != nil {
		t.Fatal(err)
	}
	if len(repMissing.Bindings) != 1 || repMissing.Bindings[0].Truth != query.Unknown || repMissing.Bindings[0].Decisive == nil || repMissing.Bindings[0].Decisive.Op != "ref" {
		t.Fatalf("expected decisive missing ref=unknown, got %+v", repMissing.Bindings)
	}
	if len(repMissing.Bindings[0].Blocking) != 0 {
		t.Fatalf("missing reference must NOT blame unrelated calls: %+v", repMissing.Bindings[0].Blocking)
	}
	textBuf.Reset()
	writeWhyNot(&textBuf, repMissing)
	if !strings.Contains(textBuf.String(), "missing reference") || strings.Contains(textBuf.String(), "blocked by:") {
		t.Fatalf("expected explicit missing reference without blocked-by call:\n%s", textBuf.String())
	}

	// 3. Matching rule prints its successful proof steps in text (and keeps them in JSON).
	repMatch, err := engine.ExplainRule(plan, engine.Options{}, "T405", "test_attr.py::test_t405_match")
	if err != nil {
		t.Fatal(err)
	}
	if len(repMatch.Bindings) != 1 || repMatch.Bindings[0].Truth != query.True || len(repMatch.Bindings[0].Steps) == 0 {
		t.Fatalf("expected matching T405 binding with proof steps, got %+v", repMatch.Bindings)
	}
	textBuf.Reset()
	writeWhyNot(&textBuf, repMatch)
	if !strings.Contains(textBuf.String(), "= true") || !strings.Contains(textBuf.String(), "positive_constant") {
		t.Fatalf("expected matching proof steps in writeWhyNot text output:\n%s", textBuf.String())
	}

	// 4. Aggregate binding cap (70 assertions -> capped at 64 displayed,
	// BindingsTruncated=true, BudgetExhausted=false, evaluation truth preserved).
	repMany, err := engine.ExplainRule(plan, engine.Options{}, "T405", "test_many.py::test_many_assertions")
	if err != nil {
		t.Fatal(err)
	}
	if len(repMany.Bindings) != 64 {
		t.Fatalf("expected aggregate binding display cap of 64, got %d", len(repMany.Bindings))
	}
	if !repMany.BindingsTruncated {
		t.Fatalf("expected BindingsTruncated=true across 70 assertion bindings")
	}
	if repMany.BudgetExhausted {
		t.Fatalf("expected BudgetExhausted=false when only display cap was hit")
	}
	for i, b := range repMany.Bindings {
		if b.Truth == query.True {
			t.Fatalf("unexpected match on clean assertion binding %d: %+v", i, b)
		}
	}
}

func TestScopedStateSetup(t *testing.T) {
	initFactTestRepo(t, map[string]string{
		"state_test.go": `package state
import (
    "testing"
    "example.org/other"
)
func TestState(t *testing.T) {
    t.Setenv("ROLE", "guest")
    other.Setenv("ROLE", "guest")
}
`,
	})
	r, err := engine.InspectFacts(engine.Options{}, "state_test.go::TestState", "Operation", "fallible")
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Entities) != 2 {
		t.Fatalf("expected two operations, got %+v", r.Entities)
	}
	for i, want := range []struct {
		role     string
		fallible query.Truth
	}{{"setup", query.False}, {"call", query.True}} {
		op := r.Entities[i]
		if op.Role != want.role || len(op.Facts) != 1 || op.Facts[0].Truth != want.fallible {
			t.Errorf("operation %d: got %s, %+v, want %s, fallible=%s", i, op.Role, op.Facts, want.role, want.fallible)
		}
	}
}
