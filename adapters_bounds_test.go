package main

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func scanBundledAdapters(t *testing.T, files map[string]string) engine.Report {
	t.Helper()
	scanRevisions(t, map[string]string{"README": "fixture\n"}, files)
	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{
		Severity:    "low",
		Diagnostics: true,
	})
	if err != nil {
		t.Fatalf("engine.Scan failed: %v", err)
	}
	return *rep
}

func hasRuleForTest(rep engine.Report, ruleID, testSubstr string) bool {
	for _, g := range rep.Groups {
		if testSubstr != "" && !strings.Contains(g.Test, testSubstr) {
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

func scanSnippet(t *testing.T, path, src string) engine.Report {
	t.Helper()
	return scanBundledAdapters(t, map[string]string{path: src})
}

func hasAdapterRule(rep engine.Report, testSubstr, ruleID string) bool {
	return hasRuleForTest(rep, ruleID, testSubstr)
}

func TestParsedInterpolationAndAmbientTotality(t *testing.T) {
	t.Run("python_nonempty_repeat_and_opaque_range_controls", func(t *testing.T) {
		prod := `import sys

def get_items():
    return [1, 2, 3]

def get_dynamic():
    return sys.argv[1:]
`
		testSrc := `from prod import get_dynamic, get_items

def test_repeat_nonempty_range_len():
    chunk = 1
    tgt = [chunk] * 4
    for i in range(len(tgt)):
        assert tgt[i] == chunk

def test_opaque_range_bound_withheld():
    for proto in range(cfg.HIGHEST + 1):
        assert proto >= 0

def test_prod_nonempty_range_len_cleared():
    xs = get_items()
    for i in range(len(xs)):
        assert xs[i] == 1

def test_prod_range_len_still_vacuous():
    xs = get_dynamic()
    for i in range(len(xs)):
        assert xs[i] == "ok"

def test_range_len_plus_one_not_vacuous():
    xs = get_dynamic()
    for i in range(len(xs) + 1):
        assert i >= 0
`
		shadowLenProd := `def len(xs):
    return 0
`
		shadowLenTest := `from shadow_len import len

def test_shadowed_len_not_proven_nonempty():
    tgt = [1] * 4
    for i in range(len(tgt)):
        assert tgt[i] == 1
`
		findings := scanBundledAdapters(t, map[string]string{
			"prod.py":              prod,
			"test_range_bounds.py": testSrc,
			"shadow_len.py":        shadowLenProd,
			"test_shadow_len.py":   shadowLenTest,
		})
		if hasAdapterRule(findings, "test_repeat_nonempty_range_len", "T621") {
			t.Errorf("[chunk] * 4 through range(len(...)) must NOT fire T621: %+v", findings)
		}
		if hasAdapterRule(findings, "test_opaque_range_bound_withheld", "T621") {
			t.Errorf("opaque range(cfg.HIGHEST + 1) must withhold instead of firing T621: %+v", findings)
		}
		if hasAdapterRule(findings, "test_prod_nonempty_range_len_cleared", "T621") {
			t.Errorf("nonempty range(len(get_items())) must NOT fire T621: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_prod_range_len_still_vacuous", "T621") {
			t.Errorf("production range(len(get_dynamic())) must still fire T621: %+v", findings)
		}
		if hasAdapterRule(findings, "test_range_len_plus_one_not_vacuous", "T621") {
			t.Errorf("range(len(get_dynamic()) + 1) must NOT fire T621: %+v", findings)
		}
		if !hasAdapterRule(findings, "test_shadowed_len_not_proven_nonempty", "T621") {
			t.Errorf("shadowed len returning 0 must NOT prove range(len([1]*4)) nonempty: %+v", findings)
		}
	})

	t.Run("python_elif_exhaustive_branch_controls", func(t *testing.T) {
		src := `import sys

from shop import work

def test_single_guard():
    x = len(sys.argv)
    y = work(x)
    if y == 0:
        assert x == 0

def test_one_elif_exhaustive():
    x = len(sys.argv)
    y = work(x)
    if y == 0:
        assert x == 0
    elif y < 0:
        assert x <= 0
    else:
        assert x >= 0

def test_multi_elif_exhaustive():
    x = len(sys.argv)
    y = work(x)
    if y == 0:
        assert x == 0
    elif y == 1:
        assert x == 1
    elif y == 2:
        assert x == 2
    else:
        assert x > 2

def test_missing_final_else():
    x = len(sys.argv)
    y = work(x)
    if y == 0:
        assert x == 0
    elif y == 1:
        assert x == 1

def test_unchecked_middle_elif_with_else():
    x = len(sys.argv)
    y = work(x)
    if y == 0:
        assert x == 0
    elif y == 1:
        pass
    else:
        assert x > 1

def test_unresolved_branch_input_withholds(x):
    y = opaque(x)
    if y == 0:
        assert x == 0
    elif y == 1:
        assert x == 1
`
		findings := scanBundledAdapters(t, map[string]string{
			"shop.py":               "def work(x):\n    return x\n",
			"test_elif_branches.py": src,
		})
		observed := diagnosticsByTest(&findings)
		for name, want := range map[string]bool{
			"test_single_guard":                      true,
			"test_one_elif_exhaustive":               false,
			"test_multi_elif_exhaustive":             false,
			"test_missing_final_else":                false,
			"test_unchecked_middle_elif_with_else":   false,
			"test_unresolved_branch_input_withholds": false,
		} {
			if d, ok := observed[name]; !ok || d.Skipped || d.Checks == 0 {
				t.Errorf("%s: expected an active test with modeled assertions, got %+v", name, d)
			}
			if got := hasAdapterRule(findings, name, "T622"); got != want {
				t.Errorf("%s: conditional bypass %v, want %v", name, got, want)
			}
		}
	})

	t.Run("loop_repeatability_and_dynamic_controls", func(t *testing.T) {
		src := `import sys

def load_items():
    return sys.argv[1:]

def test_repeatable_sequence_nested():
    items = [1, 2, 3]
    for i in items:
        for j in items:
            assert i + j >= 0

def test_single_pass_iterator_nested():
    items = enumerate(load_items())
    for i, _ in items:
        for j, _ in items:
            assert i == j

def test_unmodeled_iter_withholds():
    items = iter(load_items())
    for i in items:
        assert i == "ok"

def test_shadowed_iter_withholds_inner_exhaustion():
    def iter(x):
        return x
    items = iter(fetch())
    for i in items:
        for j in items:
            assert i + j >= 0

def test_uncertain_dynamic_nested_withholds_contradiction():
    items = load_items()
    for i in items:
        for j in items:
            assert i == j

def test_dynamic_single_loop_still_fires():
    items = load_items()
    for i in items:
        assert i == "ok"

def test_opaque_fetch_withholds():
    items = fetch()
    for i in items:
        assert i >= 0
`
		report := scanSnippet(t, "test_loop_repeatability.py", src)
		if hasAdapterRule(report, "test_repeatable_sequence_nested", "T621") {
			t.Errorf("repeatable sequence literal must NOT fire T621: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_single_pass_iterator_nested", "T621") {
			t.Errorf("modeled iterator enumerate(load_items()) must fire T621: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_unmodeled_iter_withholds", "T621") {
			t.Errorf("unmodeled iter(load_items()) must withhold T621: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_uncertain_dynamic_nested_withholds_contradiction", "T621") {
			t.Errorf("uncertain dynamic nested loop must still retain outer 0-iteration T621: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_dynamic_single_loop_still_fires", "T621") {
			t.Errorf("genuine dynamic input must still fire T621: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_opaque_fetch_withholds", "T621") {
			t.Errorf("opaque fetch() must withhold T621: %+v", report.Groups)
		}
	})

	t.Run("python_class_collection_controls", func(t *testing.T) {
		src := `import unittest

class OrdinaryBase:
    pass

class UnrelatedHelper(OrdinaryBase):
    def test_helper_method(self):
        assert 1 == 1

class MixinChecks:
    def test_from_mixin(self):
        assert 1 == 1

class TestConcrete(MixinChecks):
    def test_own_method(self):
        assert 1 == 1

class RealUnitSuite(unittest.TestCase):
    def test_real_case(self):
        self.assertEqual(1, 1)

class TransitiveChild(RealUnitSuite):
    def test_transitive_case(self):
        self.assertEqual(1, 1)

class CycleA(CycleB):
    def test_cycle_a(self):
        assert 1 == 1

class CycleB(CycleA):
    pass

class DupBase(unittest.TestCase):
    pass

class DupBase:
    pass

class AmbiguousChild(DupBase):
    def test_ambiguous_case(self):
        assert 1 == 1
`
		report := scanSnippet(t, "test_classes.py", src)
		if report.Run.Tests != 3 {
			t.Errorf("expected exactly 3 collected Python tests (test_own_method, test_real_case, test_transitive_case), got %d", report.Run.Tests)
		}
		if hasAdapterRule(report, "test_helper_method", "T405") {
			t.Errorf("unrelated class deriving from ordinary base must NOT be collected as a test class: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_from_mixin", "T405") {
			t.Errorf("non-Test* mixin must NOT be collected directly without inheritance expansion: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_cycle_a", "T405") {
			t.Errorf("cyclic non-TestCase class must NOT be collected: %+v", report.Groups)
		}
		if hasAdapterRule(report, "test_ambiguous_case", "T405") {
			t.Errorf("ambiguous duplicate base class must NOT be collected: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_own_method", "T405") {
			t.Errorf("Test* class own test method must be collected: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_real_case", "T405") {
			t.Errorf("resolved unittest.TestCase subclass must be collected: %+v", report.Groups)
		}
		if !hasAdapterRule(report, "test_transitive_case", "T405") {
			t.Errorf("transitive unittest.TestCase subclass must be collected: %+v", report.Groups)
		}

		reboundSrc := `import unittest as ut

class OrdinaryBase:
    pass

TestCase = OrdinaryBase
unittest = OrdinaryBase

class ReboundTCChild(TestCase):
    def test_rebound_tc(self):
        assert 1 == 1

class ReboundModChild(unittest.TestCase):
    def test_rebound_mod(self):
        assert 1 == 1

class AliasedUnitSuite(ut.TestCase):
    def test_aliased_case(self):
        self.assertEqual(1, 1)
`
		reboundRep := scanSnippet(t, "test_rebound_classes.py", reboundSrc)
		if reboundRep.Run.Tests != 1 {
			t.Errorf("expected only AliasedUnitSuite.test_aliased_case (1 test), got %d", reboundRep.Run.Tests)
		}
		if hasAdapterRule(reboundRep, "test_rebound_tc", "T405") {
			t.Errorf("rebound TestCase = OrdinaryBase must NOT be collected: %+v", reboundRep.Groups)
		}
		if hasAdapterRule(reboundRep, "test_rebound_mod", "T405") {
			t.Errorf("rebound unittest = OrdinaryBase must NOT be collected: %+v", reboundRep.Groups)
		}
		if !hasAdapterRule(reboundRep, "test_aliased_case", "T405") {
			t.Errorf("aliased ut.TestCase subclass must be collected: %+v", reboundRep.Groups)
		}
	})
}
