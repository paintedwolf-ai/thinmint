package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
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
	for _, retired := range []string{"T101", "T201", "T202", "T302", "T310", "T641"} {
		if _, ok := byID[retired]; ok {
			t.Errorf("retired rule %s still present in bundled catalog", retired)
		}
	}
	wantRepaired := map[string][2]string{
		"T103": {"admits", "typed_value"},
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

func scanAllRules(t *testing.T, files map[string]string) engine.Report {
	t.Helper()
	scanRevisions(t, files, files)
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	r, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func findingsForTest(r engine.Report, testName string) []engine.Finding {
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

	// Positive and negative membership on container/ErrorTree can fail: no cannot_fail claim.
	for _, name := range []string{
		"TestErrorTree.test_positive_membership_can_fail",
		"TestErrorTree.test_negative_membership_can_fail",
		"test_empty_substring_negated_can_fail",
		"test_empty_haystack_swapped_role_can_fail",
		"test_empty_member_in_non_text_collection_can_fail",
		"negated membership can fail",
	} {
		if cf := hasCannotFail(findingsForTest(r, name)); len(cf) > 0 {
			t.Errorf("%s: unexpected cannot_fail findings %v", name, cf)
		}
	}

	// Positive empty substring on known text truly cannot fail.
	pos := findingsForTest(r, "test_empty_substring_text_cannot_fail")
	if cf := hasCannotFail(pos); !slices.Contains(cf, "T405") && !slices.Contains(cf, "T407") {
		t.Errorf("test_empty_substring_text_cannot_fail: expected T405 or T407 cannot_fail, got %v", cf)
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

	if cf := hasCannotFail(findingsForTest(r, "bare expect is inert")); !slices.Contains(cf, "T408") {
		t.Errorf("bare expect is inert: want T408 cannot_fail, got %v", cf)
	}
	if cf := hasCannotFail(findingsForTest(r, "AssertThatTest.bareBoundAssertThatIsInert")); !slices.Contains(cf, "T408") {
		t.Errorf("AssertThatTest.bareBoundAssertThatIsInert: want T408 cannot_fail, got %v", cf)
	}
	for _, name := range []string{
		"nested expect preserves inner check",
		"nested expect preserves additional argument evaluation",
		"shadowed expect is not treated as inert framework builder",
		"UserAssertThatTest.userDefinedAssertThatIsNotInert",
		"shadowed php expect is not inert",
	} {
		if cf := hasCannotFail(findingsForTest(r, name)); slices.Contains(cf, "T408") {
			t.Errorf("%s: unexpected T408 cannot_fail in %v", name, cf)
		}
	}
	if cf := hasCannotFail(findingsForTest(r, "nested expect preserves inner check")); len(cf) > 0 {
		t.Errorf("nested expect preserves inner check: unexpected cannot_fail %v (should not fire T408 or T702)", cf)
	}
}

func TestRM01PathAndQuantifierClaimsAreAdmits(t *testing.T) {
	files := map[string]string{
		"lib.py": `def tag(s):
    return s + "!"
`,
		"test_claims.py": `from lib import tag

def test_presence_replays_alternatives():
    assert tag("a")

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

	for _, tc := range []struct {
		test, rule string
	}{
		{"test_presence_replays_alternatives", "T103"},
		{"test_universal_admits_empty", "T625"},
		{"test_caught_failure_admits", "T624"},
		{"catch only checks admits normal return", "T628"},
	} {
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
			}
		}
		if !found {
			t.Errorf("%s: expected finding %s, got %+v", tc.test, tc.rule, fs)
		}
	}
	for _, f := range findingsForTest(r, "catch with fail after call clears T628") {
		if f.Rule.ID == "T628" {
			t.Errorf("catch with fail after call should clear T628")
		}
	}
}
