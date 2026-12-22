package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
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
				if f.Name == "has_subject" || f.Name == "escapes" {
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

func TestFactsFilterInvariance(t *testing.T) {
	src := `def compute():
    return [1, 2]

def test_filter_check():
    x = compute()
    assert len(x) == 2
`
	initFactTestRepo(t, map[string]string{"test_filter.py": src})

	full, err := engine.InspectFacts(engine.Options{}, "test_filter.py::test_filter_check", "", "")
	if err != nil {
		t.Fatal(err)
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
`,
		},
		{
			lang: "tsx",
			path: "sample.test.tsx",
			test: "sample",
			src: `function compute(el: any): number { return 3 }
test("sample", () => {
  const el = <div />
  const got = compute(el)
  expect(got).toBe(3)
})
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
		{
			lang: "java",
			path: "SampleTest.java",
			test: "SampleTest.sample",
			src: `import org.junit.jupiter.api.Test;
import static org.junit.jupiter.api.Assertions.assertEquals;

class SampleTest {
    int compute() { return 3; }

    @Test
    void sample() {
        int got = compute();
        assertEquals(3, got);
    }
}
`,
		},
		{
			lang: "kt",
			path: "SampleTest.kt",
			test: "SampleTest.sample",
			src: `import org.junit.jupiter.api.Test
import kotlin.test.assertEquals

class SampleTest {
    fun compute(): Int = 3

    @Test
    fun sample() {
        val got = compute()
        assertEquals(3, got)
    }
}
`,
		},
		{
			lang: "cs",
			path: "SampleTests.cs",
			test: "SampleTests.Sample",
			src: `using Xunit;

public class SampleTests {
    int Compute() => 3;

    [Fact]
    public void Sample() {
        var got = Compute();
        Assert.Equal(3, got);
    }
}
`,
		},
		{
			lang: "rb",
			path: "sample_test.rb",
			test: "SampleTest::test_sample",
			src: `def compute
  3
end

class SampleTest < Minitest::Test
  def test_sample
    got = compute()
    assert_equal 3, got
  end
end
`,
		},
		{
			lang: "php",
			path: "SampleTest.php",
			test: "SampleTest::testSample",
			src: `<?php
use PHPUnit\Framework\TestCase;

final class SampleTest extends TestCase {
    private function compute(): int { return 3; }

    public function testSample(): void {
        $got = $this->compute();
        $this->assertEquals(3, $got);
    }
}
`,
		},
		{
			lang: "swift",
			path: "SampleTests.swift",
			test: "SampleTests.testSample",
			src: `import XCTest

final class SampleTests: XCTestCase {
    func compute() -> Int { return 3 }

    func testSample() {
        let got = compute()
        XCTAssertEqual(got, 3)
    }
}
`,
		},
		{
			lang: "cpp",
			path: "sample_test.cpp",
			test: "SampleSuite.Basic",
			src: `#include <gtest/gtest.h>

int compute() { return 3; }

TEST(SampleSuite, Basic) {
    int got = compute();
    EXPECT_EQ(got, 3);
}
`,
		},
	}

	// Verify our test covers every registered surface in graph.Surfaces().
	wantSurfaces := map[string]bool{}
	for _, surf := range graph.Surfaces() {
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
			rep, err := engine.InspectFacts(engine.Options{}, s.path+"::"+s.test, "", "")
			if err != nil {
				t.Fatalf("%s (%s::%s): %v", s.lang, s.path, s.test, err)
			}
			if rep.Language != s.lang {
				t.Fatalf("expected language %q, got %q", s.lang, rep.Language)
			}
			if len(rep.Unknowns) != 0 {
				t.Fatalf("%s: expected 0 unknowns, got %+v", s.lang, rep.Unknowns)
			}
			if tr, ok := findEntityFact(rep, "Test", "skipped", ""); !ok || tr != query.False {
				t.Fatalf("%s: expected skipped=false, got %q (%v)", s.lang, tr, ok)
			}
			if tr, ok := findEntityFact(rep, "Check", "check_kind", "equality"); !ok || tr != query.True {
				t.Fatalf("%s: expected check_kind(equality)=true, got %q (%v)", s.lang, tr, ok)
			}
			if tr, ok := findEntityFact(rep, "Check", "check_kind", "cardinality"); !ok || tr != query.False {
				t.Fatalf("%s: expected false choice check_kind(cardinality)=false, got %q (%v)", s.lang, tr, ok)
			}
		})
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

	smallRep, err := engine.InspectFacts(engine.Options{}, "test_large.py::test_small", "", "")
	if err != nil {
		t.Fatal(err)
	}
	diff := engine.DiffFacts(largeRep, smallRep)
	var sawTruncWarn, sawAbsent bool
	for _, w := range diff.Warnings {
		if strings.Contains(w, "truncated") {
			sawTruncWarn = true
		}
	}
	for _, row := range diff.Diffs {
		if row.Left == engine.TruthAbsent || row.Right == engine.TruthAbsent {
			sawAbsent = true
			break
		}
	}
	if !sawTruncWarn {
		t.Fatalf("expected truncation warning in DiffFacts, got warnings=%v", diff.Warnings)
	}
	if !sawAbsent {
		t.Fatalf("expected DiffFacts to report TruthAbsent (%q) for absent/unmatched keys rather than false", engine.TruthAbsent)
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
	// Verify unmatched relational targets (e.g. len() Operation#1 on left) report TruthAbsent, not query.False.
	if !hasDiff(cardDiff, "Check", "independently_constrains", "Operation#1", query.True, engine.TruthAbsent) {
		t.Fatalf("expected unmatched Operation#1 to diff as true->absent, got %+v", cardDiff.Diffs)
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

func TestFactsDiffAmbiguousOperandSlot(t *testing.T) {
	src := `def first_text():
    return "alpha"

def second_text():
    return "beta"

def test_ambig_left():
    x = first_text()
    y = second_text()
    shared = ""
    assert shared in x
    assert shared in y

def test_ambig_right():
    x = first_text()
    y = second_text()
    assert "a" in x
    assert "b" in y

def test_unique_left():
    x = first_text()
    y = second_text()
    assert "" in x
    assert "z" in y

def test_unique_right():
    x = first_text()
    y = second_text()
    assert "a" in x
    assert "b" in y
`
	initFactTestRepo(t, map[string]string{"test_ambig.py": src})

	inspect := func(name string) *engine.FactReport {
		t.Helper()
		rep, err := engine.InspectFacts(engine.Options{}, "test_ambig.py::"+name, "", "")
		if err != nil {
			t.Fatalf("InspectFacts(%s): %v", name, err)
		}
		return rep
	}

	// 1. Ambiguous reuse: one shared Value ("") corresponds to both "a" and "b"
	// across aligned Checks; all three must remain unmatched with an ambiguity warning.
	ambigDiff := engine.DiffFacts(inspect("test_ambig_left"), inspect("test_ambig_right"))
	for _, a := range ambigDiff.Alignments {
		if a.Kind == "Value" && (a.LeftLabel == `""` || a.RightLabel == `"a"` || a.RightLabel == `"b"`) {
			t.Fatalf("ambiguous operand slot must NOT align %+v", a)
		}
	}
	var sawAmbigWarn bool
	for _, w := range ambigDiff.Warnings {
		if strings.Contains(w, "ambiguous operand-slot") {
			sawAmbigWarn = true
		}
	}
	if !sawAmbigWarn {
		t.Fatalf("expected ambiguous operand-slot warning, got warnings=%+v", ambigDiff.Warnings)
	}
	var sawUnmatchedEmpty, sawUnmatchedA, sawUnmatchedB bool
	for _, u := range ambigDiff.Unmatched {
		if u.Side == "left" && u.Kind == "Value" && u.Label == `""` {
			sawUnmatchedEmpty = true
		}
		if u.Side == "right" && u.Kind == "Value" && u.Label == `"a"` {
			sawUnmatchedA = true
		}
		if u.Side == "right" && u.Kind == "Value" && u.Label == `"b"` {
			sawUnmatchedB = true
		}
	}
	if !sawUnmatchedEmpty || !sawUnmatchedA || !sawUnmatchedB {
		t.Fatalf("expected all three ambiguous operand values unmatched (empty=%v a=%v b=%v), unmatched=%+v",
			sawUnmatchedEmpty, sawUnmatchedA, sawUnmatchedB, ambigDiff.Unmatched)
	}

	// 2. Paired control: unique 1-to-1 operand slots ("" <-> "a" and "z" <-> "b")
	// still align cleanly and surface Value.empty_value true->false.
	uniqueDiff := engine.DiffFacts(inspect("test_unique_left"), inspect("test_unique_right"))
	if !hasDiff(uniqueDiff, "Value", "empty_value", "", query.True, query.False) {
		t.Fatalf("expected unique 1-to-1 slot alignment to surface Value.empty_value true->false, got diffs=%+v warnings=%+v",
			uniqueDiff.Diffs, uniqueDiff.Warnings)
	}
}

func TestFactsTenMarkedPairs(t *testing.T) {
	prodSrc := `def compute_list(n):
    if n > 0:
        return [1, 2]
    return [3, 4]

def compute_text():
    return "ok"

def compute_num():
    return 42

def parse_text(s):
    if s == "ok":
        return "ok"
    return "other"

def format_msg(s):
    if s == "ok":
        return "status: ok"
    return "status: err"
`
	src := `import pytest
from prod import compute_list, compute_text, compute_num, parse_text, format_msg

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

# Pair 3 (T700): distinct inputs checked only for presence vs value equality
def test_t700_pos():
    assert parse_text("ok") is not None
    assert parse_text("b") is not None

def test_t700_ctrl():
    x = parse_text("ok")
    assert x == "ok"
    assert parse_text("b") is not None

# Pair 4 (T203): text membership vs exact equality
def test_t203_pos():
    x = format_msg("ok")
    assert "ok" in x

def test_t203_ctrl():
    x = format_msg("ok")
    assert x == "status: ok"

# Pair 5 (T638): truncating zip loop vs strict=True zip loop
def test_t638_pos():
    x = compute_list(1)
    for a, b in zip(x, [1, 2]):
        assert a == b

def test_t638_ctrl():
    x = compute_list(1)
    for a, b in zip(x, [1, 2], strict=True):
        assert a == b

# Pair 6 (T405): true constant vs result check
def test_t405_pos():
    x = compute_num()
    assert True

def test_t405_ctrl():
    x = compute_num()
    assert x == 42

# Pair 7 (T306): exclusion-only check (accepts empty output) vs exact equality
def test_t306_pos():
    x = format_msg("ok")
    assert "err" not in x

def test_t306_ctrl():
    x = format_msg("ok")
    assert x == "status: ok"

# Pair 8 (T407): empty substring expected value vs non-empty substring expected value
def test_t407_pos():
    x = compute_text()
    needle = ""
    assert needle in x

def test_t407_ctrl():
    x = compute_text()
    needle = "ok"
    assert needle in x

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
	initFactTestRepo(t, map[string]string{
		"prod.py":       prodSrc,
		"test_pairs.py": src,
	})

	// Run production engine.Scan with the bundled catalog to prove every named rule
	// actually fires on its positive test and clears on its control test.
	plan, err := compile("", false)
	if err != nil {
		t.Fatalf("compile bundled rules: %v", err)
	}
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
		{"T700", "test_t700_pos", "test_t700_ctrl", "Check", "check_operator", "equal", [2]query.Truth{query.False, query.True}},
		{"T203", "test_t203_pos", "test_t203_ctrl", "Check", "check_operator", "contains", [2]query.Truth{query.True, query.False}},
		{"T638", "test_t638_pos", "test_t638_ctrl", "Loop", "truncating_loop", "", [2]query.Truth{query.True, query.False}},
		{"T405", "test_t405_pos", "test_t405_ctrl", "Check", "check_operator", "constant", [2]query.Truth{query.True, query.False}},
		{"T306", "test_t306_pos", "test_t306_ctrl", "Check", "check_operator", "excludes", [2]query.Truth{query.True, query.False}},
		{"T407", "test_t407_pos", "test_t407_ctrl", "Value", "empty_value", "", [2]query.Truth{query.True, query.False}},
		{"T408", "test_t408_pos", "test_t408_ctrl", "Check", "check_operator", "inert", [2]query.Truth{query.True, query.False}},
		{"T637", "test_t637_pos", "test_t637_ctrl", "Test", "lenient_mark", "", [2]query.Truth{query.True, query.False}},
	}

	seenRules := map[string]bool{}
	for _, tc := range pairs {
		if seenRules[tc.rule] {
			t.Fatalf("duplicate rule %s in TestFactsTenMarkedPairs; must cover 10 distinct bundled rules", tc.rule)
		}
		seenRules[tc.rule] = true
	}
	if len(seenRules) != 10 {
		t.Fatalf("TestFactsTenMarkedPairs covers %d distinct rules, want 10", len(seenRules))
	}

	for _, tc := range pairs {
		t.Run(tc.rule, func(t *testing.T) {
			if !fired[tc.pos][tc.rule] {
				t.Fatalf("%s did NOT fire on positive %s under production engine.Scan (fired=%v)", tc.rule, tc.pos, fired[tc.pos])
			}
			if fired[tc.ctrl][tc.rule] {
				t.Fatalf("%s unexpectedly fired on control %s under production engine.Scan (fired=%v)", tc.rule, tc.ctrl, fired[tc.ctrl])
			}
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

	// Explicit retired-rule control: T639 is absent from the default bundled catalog.
	t.Run("T639_retired_default_control", func(t *testing.T) {
		if fired["test_t625_pos"]["T639"] || fired["test_t625_ctrl"]["T639"] {
			t.Fatalf("retired rule T639 unexpectedly fired under default bundled catalog: pos=%v ctrl=%v",
				fired["test_t625_pos"], fired["test_t625_ctrl"])
		}
	})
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
	// Every registered fact has a distinct description, actual unknown condition,
	// capability-matrix surfaces, and both Reference() and ReferenceByQuestion() include them.
	reg := engine.Registry()
	seenDesc := map[string]string{}
	for name := range reg.Facts {
		meta, ok := reg.FactDocs[name]
		if !ok || strings.TrimSpace(meta.Description) == "" || strings.TrimSpace(meta.Question) == "" || strings.TrimSpace(meta.UnknownWhen) == "" || meta.Capability == "" || len(meta.Surfaces) == 0 {
			t.Errorf("fact %s missing distinct FactDocs fields: %+v", name, meta)
			continue
		}
		if prev, dup := seenDesc[meta.Description]; dup {
			t.Errorf("facts %s and %s share generic description %q", prev, name, meta.Description)
		}
		seenDesc[meta.Description] = name
	}
	if reg.FactDocs["testing_handle"].UnknownWhen != "never" {
		t.Errorf("two-valued testing_handle must report unknown_when='never', got %q", reg.FactDocs["testing_handle"].UnknownWhen)
	}
	byEntity := reg.Reference()
	byQ := reg.ReferenceByQuestion()
	for _, want := range []string{"## What can stop a test early", "`on_modeled_path(", "`exit_kind(", "`exit_caught(", "[surfaces:", "(unknown when: never)"} {
		if !strings.Contains(byQ, want) {
			t.Errorf("ReferenceByQuestion missing %q", want)
		}
	}
	for _, want := range []string{"[surfaces:", "(unknown when: never)"} {
		if !strings.Contains(byEntity, want) {
			t.Errorf("Reference() missing %q", want)
		}
	}

	// Derive example obligations from the live catalog and capability matrix.
	bundled, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	bundledRep, err := engine.TestRuleExamples(bundled, engine.Options{RequireExamples: true})
	if err != nil {
		t.Fatal(err)
	}
	if bundledRep.Passed != bundledRep.Total || len(bundledRep.Failures) != 0 {
		t.Fatalf("bundled inline examples failed (%d/%d passed): %+v", bundledRep.Passed, bundledRep.Total, bundledRep.Failures)
	}
	if len(bundledRep.Coverage) != len(bundled.Rules) {
		t.Fatalf("coverage length %d != live catalog rules %d", len(bundledRep.Coverage), len(bundled.Rules))
	}
	coveredSurfaces := map[string]bool{}
	migratedRules, unknownRules := 0, 0
	for _, cov := range bundledRep.Coverage {
		if len(cov.SupportedSurfaces) == 0 {
			t.Errorf("rule %s has empty capability-matrix supported surfaces", cov.RuleID)
		}
		if cov.Examples == 0 {
			t.Errorf("bundled rule %s has no inline examples", cov.RuleID)
			continue
		}
		migratedRules++
		if !cov.HasMatch || !cov.HasControl || len(cov.CoveredSurfaces) == 0 {
			t.Errorf("bundled rule %s missing required positive/control pair on a supported surface: %+v", cov.RuleID, cov)
		}
		if cov.HasUnknown {
			unknownRules++
		}
		for _, s := range cov.CoveredSurfaces {
			coveredSurfaces[s] = true
		}
	}
	wantSurfaces := []string{"go", "py", "js", "ts", "tsx", "rs", "java", "kt", "cs", "rb", "php", "swift", "cpp"}
	for _, s := range wantSurfaces {
		if !coveredSurfaces[s] {
			t.Errorf("registered surface %q has no passing positive+control inline example pair", s)
		}
	}
	if migratedRules == 0 || unknownRules == 0 {
		t.Fatalf("unexpected live-catalog coverage: migrated=%d unknown_rules=%d surfaces=%v", migratedRules, unknownRules, coveredSurfaces)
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

		// 2. Capability-matrix surface rejection: lenient_mark requires lenient_marks, which go lacks.
		unsupportedSurfaceYAML := `schema: thinmint.rules/v1
rules:
  - id: UnsupSurf
    title: Lenient mark on unsupported surface
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [lenient_mark, test]
    witness: source_span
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
			t.Fatalf("expected unsupported_surface failure for lenient_mark on go, got rep=%+v err=%v", rep, err)
		}

		// 2b. Negated ordinary facts do NOT become positive surface prerequisites:
		// a rule with `not: fact: [lenient_mark, test]` is legitimately satisfiable on go!
		negatedFactYAML := `schema: thinmint.rules/v1
rules:
  - id: NegOrdinary
    title: Non-lenient constant check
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
              fact: [lenient_mark, test]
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

		// Retain the intentional pytest.skip suppression control for T636:
		// production Scan discovers the test, marks it skipped, and suppresses T636
		// (1 test, 1 skipped, 0 findings), while TestRuleExamples rejects an all-skipped
		// test as an expect:clear control (no_evaluated_targets).
		skipSrc := "import os\nimport pytest\ndef test_env_skip():\n    if os.environ.get(\"CI\"):\n        pytest.skip(\"ci\")\n    assert compute() == 1\n"
		initFactTestRepo(t, map[string]string{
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
		if skipRep.Run.Tests != 1 || skipRep.Run.Skipped != 1 || len(skipRep.Groups) != 0 {
			t.Fatalf("expected pytest.skip ambient control to be discovered, skipped, and suppressed (1 test, 1 skipped, 0 groups), got tests=%d skipped=%d groups=%d", skipRep.Run.Tests, skipRep.Run.Skipped, len(skipRep.Groups))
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
        fact: [lenient_mark, test]
    witness: source_span
    risk: Risk.
    advice: Advice.
`)
		if err == nil || !strings.Contains(out, `"got":"no_examples"`) {
			t.Fatalf("expected CLI rules test to fail with no_examples, err=%v out=%s", err, out)
		}

		// (b) Project-pack workflow: a Python-only custom rule pack
		// using a cross-surface fact (positive_constant) MUST PASS `thinmint rules test <path>`
		// with Python examples only (not forced to supply Go/Rust/Java/etc. examples).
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

		// (c) Bundled-catalog per-rule supported-surface obligation (RequireSurfaces: true):
		// tracked_expectation supports [js, ts, tsx]. SnapFull covers js, ts, tsx; SnapMissingTsx
		// covers only js, ts. Bundled qualification MUST fail SnapMissingTsx on tsx even though
		// SnapFull covers tsx in the same bundle!
		mkPositiveSnapRule := func(id string, includeTSX bool) string {
			ex := `      - name: js_match
        surface: js
        expect: match
        files:
          ui.test.js: |
            test('snap', () => {
              expect(render()).toMatchSnapshot();
            });
          __snapshots__/ui.test.js.snap: |
            exports["snap 1"] = "ok";
      - name: js_control
        surface: js
        expect: clear
        files:
          ui.test.js: |
            test('snap', () => {
              expect(render()).toMatchSnapshot();
            });
      - name: ts_match
        surface: ts
        expect: match
        files:
          ui.test.ts: |
            test('snap', () => {
              expect(render()).toMatchSnapshot();
            });
          __snapshots__/ui.test.ts.snap: |
            exports["snap 1"] = "ok";
      - name: ts_control
        surface: ts
        expect: clear
        files:
          ui.test.ts: |
            test('snap', () => {
              expect(render()).toMatchSnapshot();
            });
`
			if includeTSX {
				ex += `      - name: tsx_match
        surface: tsx
        expect: match
        files:
          ui.test.tsx: |
            test('snap', () => {
              expect(render()).toMatchSnapshot();
            });
          __snapshots__/ui.test.tsx.snap: |
            exports["snap 1"] = "ok";
      - name: tsx_control
        surface: tsx
        expect: clear
        files:
          ui.test.tsx: |
            test('snap', () => {
              expect(render()).toMatchSnapshot();
            });
`
			}
			return `  - id: ` + id + `
    title: Tracked snapshot check
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        fact: [tracked_expectation, item]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
` + ex
		}

		// Complete bundled-style rule covering all supported surfaces (js, ts, tsx) passes RequireSurfaces.
		if rep, err := engine.TestRuleExamples(compileOne(t, "schema: thinmint.rules/v1\nrules:\n"+mkPositiveSnapRule("SnapFull", true)), engine.Options{RequireExamples: true, RequireSurfaces: true}); err != nil || len(rep.Failures) != 0 {
			t.Fatalf("expected complete bundle to pass RequireSurfaces, err=%v rep=%+v", err, rep)
		}

		// Bundle where SnapFull covers tsx but SnapMissingTsx lacks tsx MUST FAIL SnapMissingTsx on tsx!
		if rep, err := engine.TestRuleExamples(compileOne(t, "schema: thinmint.rules/v1\nrules:\n"+mkPositiveSnapRule("SnapFull", true)+mkPositiveSnapRule("SnapMissingTsx", false)), engine.Options{RequireExamples: true, RequireSurfaces: true}); err != nil || len(rep.Failures) != 1 || rep.Failures[0].RuleID != "SnapMissingTsx" || rep.Failures[0].Surface != "tsx" || rep.Failures[0].Got != "missing_surface" {
			t.Fatalf("expected RequireSurfaces to fail SnapMissingTsx on tsx with missing_surface, err=%v rep=%+v", err, rep)
		}

		// (d) Removing a condition from a rule breaks its control and names the failing control via CLI!
		brokenYAML := `schema: thinmint.rules/v1
rules:
  - id: LenientBroken
    title: Lenient mark without condition
    scope: test
    severity: low
    claim: cannot_fail
    select:
      from: test.checks
      as: item
      where:
        all:
          - fact: [lenient_mark, test]
    witness: source_span
    risk: Risk.
    advice: Advice.
    examples:
      - name: py_match
        surface: py
        expect: match
        files:
          test_x.py: |
            import pytest
            @pytest.mark.xfail
            def test_x():
                assert compute() == 1
      - name: py_control
        surface: py
        expect: clear
        files:
          test_x.py: |
            import pytest
            @pytest.mark.xfail
            def test_x():
                assert compute() == 1
`
		out, err = runCLI(brokenYAML)
		if err == nil || !strings.Contains(out, `"rule_id":"LenientBroken"`) || !strings.Contains(out, `"example":"py_control"`) || !strings.Contains(out, `"got":"match"`) {
			t.Fatalf("expected CLI rules test to fail LenientBroken/py_control with got=match, err=%v out=%s", err, out)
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

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}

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

	// 4. Aggregate binding cap across assertion scope (70 assertions -> capped at 64 displayed,
	// BindingsTruncated=true, BudgetExhausted=false, evaluation truth preserved).
	repMany, err := engine.ExplainRule(plan, engine.Options{}, "T601", "test_many.py::test_many_assertions")
	if err != nil {
		t.Fatal(err)
	}
	if len(repMany.Bindings) != 64 {
		t.Fatalf("expected aggregate binding display cap of 64 across assertion scope, got %d", len(repMany.Bindings))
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
