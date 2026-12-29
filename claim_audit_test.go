package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestCatalogClaimClassesAndWitnesses(t *testing.T) {
	t.Parallel()
	plan := bundledPlanForTests(t)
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
	wantClaims := map[string][2]string{
		"T307": {"admits", "typed_value"},
		"T624": {"admits", "feasible_path"},
		"T625": {"admits", "paired_slice"},
	}
	for id, want := range wantClaims {
		if byID[id] != want[0] || witnessByID[id] != want[1] {
			t.Errorf("%s: got claim=%q witness=%q, want claim=%q witness=%q", id, byID[id], witnessByID[id], want[0], want[1])
		}
	}
}

func scanAllRules(t *testing.T, files map[string]string) *engine.Report {
	t.Helper()
	dir := initIdentityRepo(t, files)
	plan := bundledPlanForTests(t)
	return mustScan(t, plan, engine.Options{Dir: dir, Severity: "low", Diagnostics: true})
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

func TestPairedMembershipPolarityOperandRole(t *testing.T) {
	t.Parallel()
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
	}
	r := scanAllRules(t, files)
	if r.Run.Tests != 6 {
		t.Fatalf("got %d discovered tests, want 6", r.Run.Tests)
	}

	// Positive and negative membership on container/ErrorTree, negated empty substring,
	// swapped operand role, and non-text container can all fail: verify each declaration
	// was discovered with at least one modeled check and emitted no cannot_fail claim.
	for _, name := range []string{
		"test_positive_membership_can_fail",
		"test_negative_membership_can_fail",
		"test_empty_substring_negated_can_fail",
		"test_empty_haystack_swapped_role_can_fail",
		"test_empty_member_in_non_text_collection_can_fail",
	} {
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

func TestPairedEqualityPolarityAndMultiReturn(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"test_eq.py": `def test_reflexive_positive_cannot_fail():
    x = len(items)
    assert x == x

def test_reflexive_negated_can_fail():
    x = len(items)
    assert x != x

def test_distinct_bindings():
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
		"test_distinct_bindings",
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
	if cf := hasCannotFail(findingsForTest(r, "test_distinct_bindings")); len(cf) > 0 {
		t.Errorf("test_distinct_bindings: want no claim, got %v", cf)
	}
	if cf := hasCannotFail(findingsForTest(r, "TestMultiReturnNotSameOrigin")); len(cf) > 0 {
		t.Errorf("TestMultiReturnNotSameOrigin: unexpected cannot_fail %v", cf)
	}
}

func TestNestedExpectNotInertAndPreservesInnerCheck(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"go.mod":  "module example.test/nested\n",
		"prod.go": "package nested\n\nfunc exists(s string) string { return s }\n",
		"nested_test.go": `package nested

import (
	"strings"
	"testing"
)

func checkInner(t *testing.T, s string) string {
	if s == "" {
		t.Fatal("empty")
	}
	return s
}

func TestDiscardedComparisonIsInert(t *testing.T) {
	strings.EqualFold(exists("a"), "a")
}

func TestAssertedComparisonPreservesInnerCheck(t *testing.T) {
	if !strings.EqualFold(checkInner(t, exists("a")), "a") {
		t.Fatal("mismatch")
	}
}

func TestShadowedComparisonNameNotInert(t *testing.T) {
	type checker struct{ EqualFold func(string, string) }
	strings := checker{EqualFold: func(a, b string) {
		if a != b {
			t.Fatal("mismatch")
		}
	}}
	strings.EqualFold(exists("a"), "a")
}
`,
	}
	r := scanAllRules(t, files)
	if r.Run.Tests != 3 {
		t.Fatalf("got %d discovered tests, want 3", r.Run.Tests)
	}

	requireDiagnostic(t, r, "TestDiscardedComparisonIsInert")
	var gotT408Admits bool
	for _, f := range findingsForTest(r, "TestDiscardedComparisonIsInert") {
		if f.Rule.ID == "T408" {
			gotT408Admits = f.Rule.Claim == "admits"
		}
	}
	if !gotT408Admits {
		t.Errorf("TestDiscardedComparisonIsInert: want T408 admits, got %+v", findingsForTest(r, "TestDiscardedComparisonIsInert"))
	}

	if d := requireDiagnostic(t, r, "TestAssertedComparisonPreservesInnerCheck"); d.Checks < 2 {
		t.Errorf("TestAssertedComparisonPreservesInnerCheck: expected >= 2 modeled checks (outer + inner), got %d", d.Checks)
	}
	if cf := hasCannotFail(findingsForTest(r, "TestAssertedComparisonPreservesInnerCheck")); len(cf) > 0 {
		t.Errorf("TestAssertedComparisonPreservesInnerCheck: unexpected cannot_fail %v", cf)
	}
	for _, f := range findingsForTest(r, "TestAssertedComparisonPreservesInnerCheck") {
		if f.Rule.ID == "T408" {
			t.Errorf("TestAssertedComparisonPreservesInnerCheck: unexpected T408 finding %+v", f)
		}
	}

	if d := requireDiagnostic(t, r, "TestShadowedComparisonNameNotInert"); d.Checks < 1 {
		t.Errorf("TestShadowedComparisonNameNotInert: expected >= 1 modeled check, got %d", d.Checks)
	}
	if cf := hasCannotFail(findingsForTest(r, "TestShadowedComparisonNameNotInert")); len(cf) > 0 {
		t.Errorf("TestShadowedComparisonNameNotInert: unexpected cannot_fail %v", cf)
	}
	for _, f := range findingsForTest(r, "TestShadowedComparisonNameNotInert") {
		if f.Rule.ID == "T408" {
			t.Errorf("TestShadowedComparisonNameNotInert: unexpected T408 finding %+v", f)
		}
	}
}

func TestPathAndQuantifierClaimsAreAdmits(t *testing.T) {
	t.Parallel()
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
	}
	r := scanAllRules(t, files)
	if r.Run.Tests != 6 {
		t.Fatalf("got %d discovered tests, want 6", r.Run.Tests)
	}

	for _, tc := range []struct {
		test, rule string
	}{
		{"test_local_echo_with_independent_check", "T307"},
		{"test_local_echo_with_unrelated_opaque_helper", "T307"},
		{"test_universal_admits_empty", "T625"},
		{"test_caught_failure_admits", "T624"},
	} {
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
}

func TestCounterexamplesForMessageAndFloatNaN(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"test_counterexamples.py": `import unittest

class TestMessageArgumentClaims(unittest.TestCase):
    def test_numeric_message_can_fail_on_falsy(self):
        self.assertTrue(price(100), 121.0)

def test_float_nan_reflexive_can_fail():
    x = float("nan")
    assert x == x

def test_float_div_self():
    x = 0.0 / 0.0
    assert x == x

def test_text_reflexive():
    x = str(data)
    assert x == x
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
	if r.Run.Tests != 6 {
		t.Fatalf("got %d discovered tests, want 6", r.Run.Tests)
	}

	for _, name := range []string{
		"test_numeric_message_can_fail_on_falsy",
		"test_float_nan_reflexive_can_fail",
		"test_float_div_self",
		"TestGoroutineCheckCanFailBeforeReturn",
		"TestMathNaNReflexiveCanFail",
	} {
		d := requireDiagnostic(t, r, name)
		if d.Checks < 1 {
			t.Errorf("%s: expected >= 1 modeled check, got %d", name, d.Checks)
		}
		if cf := hasCannotFail(findingsForTest(r, name)); len(cf) > 0 {
			t.Errorf("%s: unexpected cannot_fail findings %v", name, cf)
		}
	}

	dText := requireDiagnostic(t, r, "test_text_reflexive")
	if dText.Checks < 1 {
		t.Errorf("test_text_reflexive: expected >= 1 modeled check, got %d", dText.Checks)
	}
	if cf := hasCannotFail(findingsForTest(r, "test_text_reflexive")); !slices.Equal(cf, []string{"T404"}) {
		t.Errorf("test_text_reflexive: want T404 cannot_fail, got %v", cf)
	}

	// A written finite number is reflexive even when scalar replay cannot represent it.
	floatFiles := map[string]string{
		"test_float_alias.py": `def test_finite_float():
    x = 1.5
    assert x == x
`,
	}
	fr := scanAllRules(t, floatFiles)
	dFloat := requireDiagnostic(t, fr, "test_finite_float")
	if dFloat.Checks < 1 || dFloat.Unresolved {
		t.Fatalf("test_finite_float: expected resolved check, got Checks=%d Unresolved=%v", dFloat.Checks, dFloat.Unresolved)
	}
	if cf := hasCannotFail(findingsForTest(fr, "test_finite_float")); !slices.Equal(cf, []string{"T404"}) {
		t.Errorf("test_finite_float: want T404, got %v", cf)
	}
}

func TestScalarEvidence(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"compare.py": `def positive(n) -> int:
    return n > 0

def forwarded(n):
    return positive(n)

def count() -> int:
    return 3
`,
		"test_compare.py": `from remote import read
from compare import positive, forwarded, count

def test_declared():
    x = positive(3)
    assert x == x

def test_forwarded():
    x = forwarded(3)
    assert x == x

def test_count():
    x = count()
    assert x == x

def test_comparison():
    x = 3 > 0
    assert x == x

def test_result():
    x = read()
    assert x == x

def test_length():
    x = len(read())
    assert x == x

def test_text():
    x = "online"
    assert x == x

def test_integer():
    x = 7
    y = x
    assert x == y

def test_function():
    x = lambda: 1
    assert x == x

def test_list():
    x = [1]
    assert x == x

def test_float():
    x = 1.5
    assert x == x
`,
		"compare_test.go": `package sample
import "testing"
import "example.org/remote"

func TestResult(t *testing.T) {
    x := remote.Read()
    if x != x { t.Error("unexpected") }
}
func TestLength(t *testing.T) {
    x := len(remote.Read())
    if x != x { t.Error("unexpected") }
}
func TestCount(t *testing.T) {
    x := count()
    if x != x { t.Error("unexpected") }
}
func TestBoolean(t *testing.T) {
    x := ready()
    if x != x { t.Error("unexpected") }
}
`,
		"compare.go": "package sample\nfunc ready() bool { return true }\nfunc count() int { return 3 }\n",
	}
	ops := [...]string{"text", "number", "boolean", "value.proven_reflexive_scalar"}
	want := map[string][len(ops)]string{
		"test_result":     {"unknown", "unknown", "unknown", "unknown"},
		"TestResult":      {"unknown", "unknown", "unknown", "unknown"},
		"test_comparison": {"unknown", "unknown", "unknown", "unknown"},
		"test_declared":   {"false", "true", "unknown", "unknown"},
		"test_forwarded":  {"false", "true", "unknown", "unknown"},
		"test_count":      {"false", "true", "false", "false"},
		"TestCount":       {"false", "true", "false", "false"},
		"test_length":     {"false", "true", "false", "true"},
		"TestLength":      {"false", "true", "false", "true"},
		"test_text":       {"true", "false", "false", "true"},
		"TestBoolean":     {"false", "false", "true", "true"},
		"test_integer":    {"false", "true", "false", "true"},
		"test_float":      {"false", "true", "false", "true"},
		"test_list":       {"false", "false", "false", "false"},
		"test_function":   {"false", "false", "false", "false"},
	}
	for i, op := range ops {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			condition := "{fact: [" + op + ", x.subject]}"
			if op == "value.proven_reflexive_scalar" {
				condition = "{call: [value.proven_reflexive_scalar, x.subject]}"
			}
			got := scanProbes(t, files,
				probeRule("PRESENT", "test.checks", "{fact: [check_operator, x, equal]}"),
				probeRule("HOLDS", "test.checks", condition),
				probeRule("DENIED", "test.checks", "{not: "+condition+"}"))
			for name, answers := range want {
				if truth := truthOf(got[name]); truth != answers[i] {
					t.Errorf("%s: got %s, want %s", name, truth, answers[i])
				}
			}
		})
	}
}

func TestReflexiveAndLiteralEquality(t *testing.T) {
	t.Parallel()
	r := scanAllRules(t, map[string]string{
		"test_labels.py": `def test_direct():
    assert "blue" == "blue"

def test_named():
    given = "blue"
    assert given == given

def test_alias():
    given = "blue"
    want = given
    assert given == want
`,
		"labels_test.go": `package labels
import "testing"
func TestDirect(t *testing.T) {
    if "blue" != "blue" { t.Fatal() }
}
func TestNamed(t *testing.T) {
    given := "blue"
    if given != given { t.Fatal() }
}
func TestAlias(t *testing.T) {
    given := "blue"
    want := given
    if given != want { t.Fatal() }
}
`,
	})
	for _, tc := range []struct{ name, rule string }{
		{"test_direct", "T405"}, {"TestDirect", "T405"},
		{"test_named", "T404"}, {"TestNamed", "T404"},
		{"test_alias", ""}, {"TestAlias", ""},
	} {
		d := requireDiagnostic(t, r, tc.name)
		if d.Checks != 1 {
			t.Errorf("%s: expected one check, got %d", tc.name, d.Checks)
		}
		got := hasCannotFail(findingsForTest(r, tc.name))
		if tc.rule == "" && len(got) == 0 {
			continue
		}
		if !slices.Equal(got, []string{tc.rule}) {
			t.Errorf("%s: got %v, want only %s", tc.name, got, tc.rule)
		}
	}
}
