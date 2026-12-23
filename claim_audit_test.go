package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestRM01CatalogClaimClassesAndRetirements(t *testing.T) {
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	byID := map[string]string{}
	witnessByID := map[string]string{}
	for _, r := range plan.Rules {
		if r.Claim != "cannot_fail" && r.Claim != "admits" {
			t.Errorf("%s: invalid claim %q", r.ID, r.Claim)
		}
		if r.Claim == "admits" && r.Witness == "source_span" {
			t.Errorf("%s: admits rule must not use source_span witness", r.ID)
		}
		byID[r.ID] = r.Claim
		witnessByID[r.ID] = r.Witness
	}
	for _, retired := range []string{"T101", "T103", "T201", "T202", "T302", "T410", "T629", "T641", "T691"} {
		if _, ok := byID[retired]; ok {
			t.Errorf("retired rule %s still present in bundled catalog", retired)
		}
	}
	wantRepaired := map[string][2]string{
		"T307": {"admits", "typed_value"},
		"T624": {"admits", "feasible_path"},
		"T625": {"admits", "paired_slice"},
		"T628": {"admits", "feasible_path"},
	}
	for id, want := range wantRepaired {
		if byID[id] != want[0] || witnessByID[id] != want[1] {
			t.Errorf("%s: got claim=%q witness=%q, want claim=%q witness=%q", id, byID[id], witnessByID[id], want[0], want[1])
		}
	}
}

func scanAllRules(t *testing.T, files map[string]string) *engine.Report {
	t.Helper()
	scanRevisions(t, files, files)
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(plan, engine.Options{Severity: "low", Diagnostics: true})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func requireDiagnostic(t *testing.T, r *engine.Report, testName string) engine.Diagnostic {
	t.Helper()
	for _, d := range r.Diagnostics {
		if d.Test == testName {
			return d
		}
	}
	var seen []string
	for _, d := range r.Diagnostics {
		seen = append(seen, d.Test)
	}
	t.Fatalf("declaration %q not discovered (seen %v)", testName, seen)
	return engine.Diagnostic{}
}

func findingsForTest(r *engine.Report, testName string) []engine.Finding {
	var out []engine.Finding
	for _, g := range r.Groups {
		if g.Test == testName {
			out = append(out, g.Findings...)
		}
	}
	return out
}

func hasCannotFail(fs []engine.Finding) []string {
	var ids []string
	for _, f := range fs {
		if f.Rule.Claim == "cannot_fail" {
			ids = append(ids, f.Rule.ID)
		}
	}
	return ids
}

func TestRM01PairedMembershipPolarityOperandRole(t *testing.T) {
	files := map[string]string{
		"lib.py": `class ErrorTree:
    def __init__(self, contents):
        self._contents = contents
    def __contains__(self, item):
        return item in self._contents

def make_tree():
    return ErrorTree({"bar": True})

def render(x):
    return str(x)
`,
		"test_membership.py": `import unittest
from lib import make_tree, render

class TestErrorTree(unittest.TestCase):
    def test_positive_membership_can_fail(self):
        tree = make_tree()
        self.assertIn("bar", tree)

    def test_negative_membership_can_fail(self):
        tree = make_tree()
        self.assertNotIn("foo", tree)

def test_empty_substring_text_cannot_fail():
    s = render(1)
    assert "" in s

def test_empty_substring_negated_can_fail():
    s = render(1)
    assert "" not in s

def test_empty_haystack_swapped_role_can_fail():
    s = render(1)
    assert s in ""

def test_empty_member_in_non_text_collection_can_fail():
    items = [render(1)]
    assert "" in items
`,
		"polarity.test.ts": `import { expect, test } from 'vitest';
test("negated membership can fail", () => {
  const items = fetchItems();
  expect(items).not.toContain("bad");
});
`,
	}
	r := scanAllRules(t, files)
	inTS := whereOn(t, "polarity.test.ts", "negated membership can fail")
	if want := 6 + len(inTS); r.Run.Tests != want {
		t.Fatalf("got %d discovered tests, want %d", r.Run.Tests, want)
	}

	// Positive and negative membership on container/ErrorTree, negated empty substring,
	// swapped operand role, and non-text container can all fail: verify each declaration
	// was discovered with at least one modeled check and emitted no cannot_fail claim.
	for _, name := range append([]string{
		"test_positive_membership_can_fail",
		"test_negative_membership_can_fail",
		"test_empty_substring_negated_can_fail",
		"test_empty_haystack_swapped_role_can_fail",
		"test_empty_member_in_non_text_collection_can_fail",
	}, inTS...) {
		d := requireDiagnostic(t, r, name)
		if d.Checks < 1 {
			t.Errorf("%s: expected >= 1 modeled check, got %d", name, d.Checks)
		}
		if cf := hasCannotFail(findingsForTest(r, name)); len(cf) > 0 {
			t.Errorf("%s: unexpected cannot_fail findings %v", name, cf)
		}
	}

	// Positive empty substring on known text truly cannot fail.
	d := requireDiagnostic(t, r, "test_empty_substring_text_cannot_fail")
	if d.Checks < 1 {
		t.Errorf("test_empty_substring_text_cannot_fail: expected >= 1 modeled check, got %d", d.Checks)
	}
	pos := findingsForTest(r, "test_empty_substring_text_cannot_fail")
	if cf := hasCannotFail(pos); !slices.Contains(cf, "T405") {
		t.Errorf("test_empty_substring_text_cannot_fail: expected T405 cannot_fail, got %v", cf)
	}
}

func TestRM01PairedEqualityPolarityAndMultiReturn(t *testing.T) {
	files := map[string]string{
		"test_eq.py": `def test_reflexive_positive_cannot_fail():
    x = len(items)
    assert x == x

def test_reflexive_negated_can_fail():
    x = len(items)
    assert x != x

def test_shared_alias_cannot_fail():
    x = len(items)
    y = x
    assert x == y
`,
		"pair_test.go": `package p

import "testing"

func split(s string) (string, string) { return s, s + "!" }

func TestMultiReturnNotSameOrigin(t *testing.T) {
	a, b := split("x")
	if a != b {
		t.Fatal("different")
	}
}
`,
	}
	r := scanAllRules(t, files)
	if r.Run.Tests != 4 {
		t.Fatalf("got %d discovered tests, want 4", r.Run.Tests)
	}

	for _, name := range []string{
		"test_reflexive_positive_cannot_fail",
		"test_reflexive_negated_can_fail",
		"test_shared_alias_cannot_fail",
		"TestMultiReturnNotSameOrigin",
	} {
		d := requireDiagnostic(t, r, name)
		if d.Checks < 1 {
			t.Errorf("%s: expected >= 1 modeled check, got %d", name, d.Checks)
		}
	}

	if cf := hasCannotFail(findingsForTest(r, "test_reflexive_positive_cannot_fail")); !slices.Contains(cf, "T404") {
		t.Errorf("test_reflexive_positive_cannot_fail: want T404, got %v", cf)
	}
	if cf := hasCannotFail(findingsForTest(r, "test_reflexive_negated_can_fail")); len(cf) > 0 {
		t.Errorf("test_reflexive_negated_can_fail: unexpected cannot_fail %v", cf)
	}
	if cf := hasCannotFail(findingsForTest(r, "test_shared_alias_cannot_fail")); !slices.Contains(cf, "T406") {
		t.Errorf("test_shared_alias_cannot_fail: want T406, got %v", cf)
	}
	if cf := hasCannotFail(findingsForTest(r, "TestMultiReturnNotSameOrigin")); len(cf) > 0 {
		t.Errorf("TestMultiReturnNotSameOrigin: unexpected cannot_fail %v", cf)
	}
}

func TestRM01NestedExpectNotInertAndPreservesInnerCheck(t *testing.T) {
	files := map[string]string{
		"nested.test.ts": `import { expect, test } from 'vitest';

function exists(p: string): boolean { return p.length > 0; }
function recordSideEffect(v: boolean): void {}

test("bare expect is inert", () => {
  expect(exists("a"));
});

test("nested expect preserves inner check", () => {
  expect(expect(exists("a")).toBe(false));
});

test("nested expect preserves additional argument evaluation", () => {
  expect(expect(exists("a")).toBe(false), recordSideEffect(true));
});

test("shadowed expect is not treated as inert framework builder", () => {
  const expect = (v: unknown, extra?: unknown) => recordSideEffect(Boolean(v) || Boolean(extra));
  expect(exists("a"), true);
});
`,
		"AssertThatTest.java": `import org.junit.jupiter.api.Test;
import static org.assertj.core.api.Assertions.assertThat;

class AssertThatTest {
    @Test
    void bareBoundAssertThatIsInert() {
        assertThat(compute());
    }
    int compute() { return 1; }
}
`,
		"UserAssertThatTest.java": `import org.junit.jupiter.api.Test;

class UserAssertThatTest {
    void assertThat(int v) { if (v != 1) throw new AssertionError(); }
    int compute() { return 1; }

    @Test
    void userDefinedAssertThatIsNotInert() {
        assertThat(compute());
    }
}
`,
		"tests/ShadowedExpectTest.php": `<?php
function expect($value) {
    if (!$value) { throw new RuntimeException("failed"); }
}

test('shadowed php expect is not inert', function () {
    expect(compute());
});
`,
	}
	r := scanAllRules(t, files)
	if r.Run.Tests != 7 {
		t.Fatalf("got %d discovered tests, want 7", r.Run.Tests)
	}

	requireDiagnostic(t, r, "bare expect is inert")
	if cf := hasCannotFail(findingsForTest(r, "bare expect is inert")); !slices.Contains(cf, "T408") {
		t.Errorf("bare expect is inert: want T408 cannot_fail, got %v", cf)
	}

	requireDiagnostic(t, r, "AssertThatTest.bareBoundAssertThatIsInert")
	if cf := hasCannotFail(findingsForTest(r, "AssertThatTest.bareBoundAssertThatIsInert")); !slices.Contains(cf, "T408") {
		t.Errorf("AssertThatTest.bareBoundAssertThatIsInert: want T408 cannot_fail, got %v", cf)
	}

	for _, name := range []string{
		"nested expect preserves inner check",
		"nested expect preserves additional argument evaluation",
	} {
		d := requireDiagnostic(t, r, name)
		if d.Checks < 1 {
			t.Errorf("%s: expected inner active check to be preserved (Checks >= 1), got %d", name, d.Checks)
		}
		if cf := hasCannotFail(findingsForTest(r, name)); len(cf) > 0 {
			t.Errorf("%s: unexpected cannot_fail %v (should not fire T408 or T702)", name, cf)
		}
	}

	dShadow := requireDiagnostic(t, r, "shadowed expect is not treated as inert framework builder")
	if !dShadow.Unresolved {
		t.Errorf("shadowed expect: expected Unresolved=true due to shadowed matcher, got %+v", dShadow)
	}
	if cf := hasCannotFail(findingsForTest(r, dShadow.Test)); slices.Contains(cf, "T408") {
		t.Errorf("%s: unexpected T408 in %v", dShadow.Test, cf)
	}

	for _, name := range []string{
		"UserAssertThatTest.userDefinedAssertThatIsNotInert",
		"shadowed php expect is not inert",
	} {
		requireDiagnostic(t, r, name)
		if cf := hasCannotFail(findingsForTest(r, name)); slices.Contains(cf, "T408") {
			t.Errorf("%s: unexpected T408 cannot_fail in %v", name, cf)
		}
	}
}

func TestRM01PathAndQuantifierClaimsAreAdmits(t *testing.T) {
	files := map[string]string{
		"lib.py": `def tag(s):
    return str(s + "!")

def scale(n):
    return n * 2

def label(s):
    return s + "!"
`,
		"test_claims.py": `from lib import scale, label

def test_local_echo_with_independent_check():
    result = label("red")
    assert "red" in result
    assert scale(3) == 6

def test_local_echo_guarded_by_alias():
    result = label("red")
    alias = result
    assert "red" in alias
    assert result == "red!"

def test_local_echo_with_unrelated_opaque_helper():
    result = label("red")
    assert "red" in result
    opaque_helper(1)

def test_local_echo_with_subject_opaque_helper():
    result = label("red")
    assert "red" in result
    opaque_helper(result)

def test_universal_admits_empty():
    rows = fetch()
    assert all(row > 0 for row in rows)

def test_caught_failure_admits():
    try:
        assert False
    except AssertionError:
        pass
`,
		"catch.test.ts": `import { expect, test } from 'vitest';

test("catch only checks admits normal return", () => {
  try {
    parseInput(1);
  } catch (err) {
    expect(err).toEqual("bad");
  }
});

test("catch with fail after call clears T628", () => {
  try {
    parseInput(1);
    expect(true).toBe(false);
  } catch (err) {
    expect(err).toEqual("bad");
  }
});
`,
	}
	r := scanAllRules(t, files)
	inTS := whereOn(t, "catch.test.ts", "catch only checks admits normal return", "catch with fail after call clears T628")
	if want := 6 + len(inTS); r.Run.Tests != want {
		t.Fatalf("got %d discovered tests, want %d", r.Run.Tests, want)
	}

	for _, tc := range []struct {
		test, rule string
	}{
		{"test_local_echo_with_independent_check", "T307"},
		{"test_local_echo_with_unrelated_opaque_helper", "T307"},
		{"test_universal_admits_empty", "T625"},
		{"test_caught_failure_admits", "T624"},
		{"catch only checks admits normal return", "T628"},
	} {
		if tc.rule == "T628" && inTS == nil {
			continue
		}
		requireDiagnostic(t, r, tc.test)
		fs := findingsForTest(r, tc.test)
		found := false
		for _, f := range fs {
			if f.Rule.ID == tc.rule {
				found = true
				if f.Rule.Claim != "admits" {
					t.Errorf("%s/%s: got claim %q, want admits", tc.test, tc.rule, f.Rule.Claim)
				}
				if f.Witness == nil || f.Witness.Value == "" {
					t.Errorf("%s/%s: expected populated witness", tc.test, tc.rule)
				}
				if tc.rule == "T307" && (f.Witness.Type != "text" || f.Witness.Value != "red") {
					t.Errorf("T307 witness: got %+v, want text \"red\"", f.Witness)
				}
			}
		}
		if !found {
			t.Errorf("%s: expected finding %s, got %+v", tc.test, tc.rule, fs)
		}
	}
	dAlias := requireDiagnostic(t, r, "test_local_echo_guarded_by_alias")
	if dAlias.Checks < 2 {
		t.Errorf("test_local_echo_guarded_by_alias: expected >= 2 checks, got %d", dAlias.Checks)
	}
	for _, f := range findingsForTest(r, "test_local_echo_guarded_by_alias") {
		if f.Rule.ID == "T307" {
			t.Errorf("test_local_echo_guarded_by_alias: unexpected echo finding %s", f.Rule.ID)
		}
	}
	dOpaque := requireDiagnostic(t, r, "test_local_echo_with_subject_opaque_helper")
	if dOpaque.Checks < 1 || !dOpaque.Unresolved {
		t.Errorf("test_local_echo_with_subject_opaque_helper: expected Checks>=1 and Unresolved=true, got %+v", dOpaque)
	}
	for _, f := range findingsForTest(r, "test_local_echo_with_subject_opaque_helper") {
		if f.Rule.ID == "T307" {
			t.Errorf("test_local_echo_with_subject_opaque_helper: opaque helper reaching subject must withhold %s", f.Rule.ID)
		}
	}
	if inTS == nil {
		return
	}
	dClear := requireDiagnostic(t, r, "catch with fail after call clears T628")
	if dClear.Checks < 2 {
		t.Errorf("catch with fail after call clears T628: expected >= 2 checks, got %d", dClear.Checks)
	}
	for _, f := range findingsForTest(r, "catch with fail after call clears T628") {
		if f.Rule.ID == "T628" {
			t.Errorf("catch with fail after call should clear T628")
		}
	}
}

func TestRM01CounterexamplesForRetiredClaimsAndFloatNaN(t *testing.T) {
	files := map[string]string{
		"test_counterexamples.py": `import unittest

class TestRetiredMessageClaims(unittest.TestCase):
    def test_numeric_message_can_fail_on_falsy(self):
        self.assertTrue(price(100), 121.0)

def test_float_nan_reflexive_can_fail():
    x = float("nan")
    assert x == x

def test_float_div_shared_alias_can_fail():
    x = 0.0 / 0.0
    y = x
    assert x == y

def test_non_float_text_alias_cannot_fail():
    x = str(data)
    y = x
    assert x == y
`,
		"pattern_and_async.test.ts": `import assert from 'node:assert';
import { expect, test } from 'vitest';

test("regex message can fail on falsy subject", () => {
  assert.ok(value, /required/);
});

test("unawaited promise can still fail before return", async () => {
  expect(load(1)).resolves.toEqual({ id: 1 });
});

test("float literal equality is not reflexive cannot_fail", () => {
  const x = 1.5;
  expect(x === x).toBe(true);
});
`,
		"goroutine_and_nan_test.go": `package p

import (
	"math"
	"testing"
)

func TestGoroutineCheckCanFailBeforeReturn(t *testing.T) {
	go func() {
		if work() != 1 {
			t.Errorf("bad")
		}
	}()
}

func TestMathNaNReflexiveCanFail(t *testing.T) {
	x := math.NaN()
	if x != x {
		t.Fatal("nan")
	}
}
`,
	}
	r := scanAllRules(t, files)
	inTS := whereOn(t, "pattern_and_async.test.ts",
		"regex message can fail on falsy subject",
		"unawaited promise can still fail before return",
		"float literal equality is not reflexive cannot_fail",
	)
	if want := 6 + len(inTS); r.Run.Tests != want {
		t.Fatalf("got %d discovered tests, want %d", r.Run.Tests, want)
	}

	for _, name := range append([]string{
		"test_numeric_message_can_fail_on_falsy",
		"test_float_nan_reflexive_can_fail",
		"test_float_div_shared_alias_can_fail",
		"TestGoroutineCheckCanFailBeforeReturn",
		"TestMathNaNReflexiveCanFail",
	}, inTS...) {
		d := requireDiagnostic(t, r, name)
		if d.Checks < 1 {
			t.Errorf("%s: expected >= 1 modeled check, got %d", name, d.Checks)
		}
		if cf := hasCannotFail(findingsForTest(r, name)); len(cf) > 0 {
			t.Errorf("%s: unexpected cannot_fail findings %v", name, cf)
		}
	}

	dText := requireDiagnostic(t, r, "test_non_float_text_alias_cannot_fail")
	if dText.Checks < 1 {
		t.Errorf("test_non_float_text_alias_cannot_fail: expected >= 1 modeled check, got %d", dText.Checks)
	}
	if cf := hasCannotFail(findingsForTest(r, "test_non_float_text_alias_cannot_fail")); !slices.Contains(cf, "T406") {
		t.Errorf("test_non_float_text_alias_cannot_fail: want T406 cannot_fail, got %v", cf)
	}

	// Verify finite float literal remains immutable (fact: immutable holds on resolved binding)
	// while T404/T406 clear specifically through value.reflexive rather than unresolved input.
	floatFiles := map[string]string{
		"test_float_immutable.py": `def test_finite_float_alias():
    x = 1.5
    y = x
    assert x == y
`,
	}
	fr := scanAllRules(t, floatFiles)
	dFloat := requireDiagnostic(t, fr, "test_finite_float_alias")
	if dFloat.Checks < 1 || dFloat.Unresolved {
		t.Fatalf("test_finite_float_alias: expected resolved check, got Checks=%d Unresolved=%v", dFloat.Checks, dFloat.Unresolved)
	}
	if cf := hasCannotFail(findingsForTest(fr, "test_finite_float_alias")); len(cf) > 0 {
		t.Errorf("test_finite_float_alias: unexpected cannot_fail %v", cf)
	}
	immProbe, err := query.Compile([]query.Source{{Name: "immutable-probe.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: XImmutable
  title: Immutable fact probe
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      all:
      - fact: [check_operator, item, equal]
      - fact: [immutable, item.subject]
  witness: source_span
  risk: Probe
  advice: Probe
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	pr, err := engine.Scan(immProbe, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if !hasRule(pr, "XImmutable") {
		t.Errorf("test_finite_float_alias: expected finite float literal 1.5 to remain immutable")
	}
}
