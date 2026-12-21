package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestFM07Phase1MigratedPredicates(t *testing.T) {
	t.Run("double_derived paired positive, configured control, and unbound lookalike with fixed expression", func(t *testing.T) {
		files := map[string]string{
			"test_double.py": `from unittest.mock import MagicMock

def test_unconfigured_double():
    m = MagicMock()
    assert m() == 1

def test_configured_double():
    m = MagicMock(return_value=1)
    assert m() == 1
`,
			"test_lookalike.py": `class MagicMock:
    def __call__(self):
        return 1

def test_unbound_lookalike():
    m = MagicMock()
    assert m() == 1
`,
		}
		initFactTestRepo(t, files)
		plan, err := compile("", false)
		if err != nil {
			t.Fatalf("compile bundled plan: %v", err)
		}
		rep, err := engine.Scan(plan, engine.Options{Rules: []string{"T608"}, Severity: "low", Workers: 1, Diagnostics: true})
		if err != nil {
			t.Fatalf("scan T608: %v", err)
		}
		fired := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T608" {
					fired[g.Test] = true
				}
			}
		}
		if !fired["test_unconfigured_double"] {
			t.Errorf("expected T608 on unconfigured MagicMock call, got %v", fired)
		}
		if fired["test_configured_double"] {
			t.Errorf("expected configured MagicMock to clear T608, got %v", fired)
		}
		if fired["test_unbound_lookalike"] {
			t.Errorf("expected unbound local MagicMock lookalike to clear T608, got %v", fired)
		}
		want := []struct {
			target string
			truth  query.Truth
		}{
			{"test_double.py::test_unconfigured_double", query.True},
			{"test_double.py::test_configured_double", query.False},
			{"test_lookalike.py::test_unbound_lookalike", query.False},
		}
		for _, tc := range want {
			why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "T608", tc.target)
			if err != nil {
				t.Fatalf("ExplainRule(T608, %s): %v", tc.target, err)
			}
			if len(why.Bindings) != 1 || why.Bindings[0].Truth != tc.truth {
				t.Errorf("ExplainRule(T608, %s): want 1 binding with truth %s, got %+v", tc.target, tc.truth, why.Bindings)
			}
		}
	})

	t.Run("check_operator preserves Unknown on unmodeled condition under both polarities", func(t *testing.T) {
		const rulesYAML = `schema: thinmint.rules/v1
rules:
- id: P_EQ
  title: Positive check_operator equal
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [check_operator, c, equal]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
- id: P_NOT_EQ
  title: Negated check_operator equal
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [check_operator, c, equal]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
- id: P_THROWS
  title: Positive check_operator throws
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [check_operator, c, throws]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
- id: P_NOT_THROWS
  title: Negated check_operator throws
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [check_operator, c, throws]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
- id: P_NOT_INERT
  title: Real condition check is known non-inert
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [check_operator, c, inert]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
`
		plan, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(rulesYAML)}}, engine.Registry())
		if err != nil {
			t.Fatalf("compile probe: %v", err)
		}
		files := map[string]string{
			"test_cond.py": `import unittest
class T(unittest.TestCase):
    def test_unmodeled(self):
        self.assertCustomDomainInvariant(f(1))
`,
		}
		initFactTestRepo(t, files)
		rep, err := engine.Scan(plan, engine.Options{Severity: "low", Workers: 1})
		if err != nil {
			t.Fatalf("scan probe: %v", err)
		}
		seen := map[string]bool{}
		var unmodeledTest string
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				seen[f.Rule.ID] = true
				if f.Rule.ID == "P_NOT_INERT" {
					unmodeledTest = g.Test
				}
			}
		}
		if seen["P_EQ"] || seen["P_NOT_EQ"] || seen["P_THROWS"] || seen["P_NOT_THROWS"] {
			t.Errorf("unmodeled condition must preserve Unknown under check_operator(equal/throws) and their negations, got %v", seen)
		}
		if !seen["P_NOT_INERT"] || unmodeledTest == "" {
			t.Fatalf("real unmodeled condition check must still satisfy not check_operator(inert), got %v", seen)
		}
		for _, id := range []string{"P_EQ", "P_NOT_EQ", "P_THROWS", "P_NOT_THROWS"} {
			why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, id, "test_cond.py::"+unmodeledTest)
			if err != nil {
				t.Fatalf("ExplainRule(%s): %v", id, err)
			}
			if len(why.Bindings) != 1 || why.Bindings[0].Truth != query.Unknown {
				t.Errorf("%s on unmodeled condition: expected 1 Unknown binding, got %+v", id, why.Bindings)
			}
		}
	})

	t.Run("check.positive_constant witness preserved and negated branch requires boolean literal", func(t *testing.T) {
		files := map[string]string{
			"test_const.py": `import unittest

def test_always_true():
    assert True

def test_negated_false():
    assert not False

def test_negated_non_boolean():
    assert not 1

def test_real_check():
    assert compute(1) == 2

class UnmodeledSuite(unittest.TestCase):
    def test_unmodeled_condition(self):
        self.assertCustomDomainInvariant(f(1))
`,
		}
		initFactTestRepo(t, files)
		plan, err := compile("", false)
		if err != nil {
			t.Fatalf("compile bundled plan: %v", err)
		}

		// Verify that both test_negated_false and test_negated_non_boolean lower
		// to constant + negated so the non-boolean control actually reaches the
		// negated branch of check.positive_constant.
		for _, name := range []string{"test_negated_false", "test_negated_non_boolean"} {
			facts, err := engine.InspectFacts(engine.Options{Workers: 1}, "test_const.py::"+name, "Check", "")
			if err != nil {
				t.Fatalf("InspectFacts(%s): %v", name, err)
			}
			var sawConst, sawNeg bool
			for _, ent := range facts.Entities {
				if ent.Kind != "Check" {
					continue
				}
				for _, fc := range ent.Facts {
					if fc.Name == "check_operator" && fc.Arg == "constant" && fc.Truth == query.True {
						sawConst = true
					}
					if fc.Name == "check_variant" && fc.Arg == "negated" && fc.Truth == query.True {
						sawNeg = true
					}
				}
			}
			if !sawConst || !sawNeg {
				t.Fatalf("%s must lower to check_operator(constant) + check_variant(negated), sawConst=%v sawNeg=%v", name, sawConst, sawNeg)
			}
		}

		rep, err := engine.Scan(plan, engine.Options{Rules: []string{"T405"}, Severity: "low", Workers: 1, Diagnostics: true})
		if err != nil {
			t.Fatalf("scan T405: %v", err)
		}
		fired := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T405" {
					fired[g.Test] = true
					if (g.Test == "test_always_true" || g.Test == "test_negated_false") && (f.Witness == nil || f.Witness.Value == "") {
						t.Errorf("expected non-empty T405 witness on %s from primitive proof steps, got %+v", g.Test, f.Witness)
					}
				}
			}
		}
		if !fired["test_always_true"] {
			t.Errorf("expected T405 on assert True, got %v", fired)
		}
		if !fired["test_negated_false"] {
			t.Errorf("expected T405 on assert not False (negated boolean branch), got %v", fired)
		}
		if fired["test_negated_non_boolean"] {
			t.Errorf("negated non-boolean literal (assert not 1) must NOT fire T405, got %v", fired)
		}
		if fired["test_real_check"] {
			t.Errorf("real check must NOT fire T405, got %v", fired)
		}
		if fired["test_unmodeled_condition"] || fired["UnmodeledSuite.test_unmodeled_condition"] {
			t.Errorf("unmodeled condition must abstain and NOT fire T405, got %v", fired)
		}

		// Explicitly assert binding truth values via ExplainRule (never rely on a silent scan to establish Unknown).
		wantTruth := []struct {
			target string
			truth  query.Truth
		}{
			{"test_const.py::test_always_true", query.True},
			{"test_const.py::test_negated_false", query.True},
			{"test_const.py::test_negated_non_boolean", query.False},
			{"test_const.py::test_real_check", query.False},
			{"test_const.py::test_unmodeled_condition", query.Unknown},
		}
		for _, tc := range wantTruth {
			why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "T405", tc.target)
			if err != nil {
				t.Fatalf("ExplainRule(T405, %s): %v", tc.target, err)
			}
			if len(why.Bindings) != 1 || why.Bindings[0].Truth != tc.truth {
				t.Errorf("ExplainRule(T405, %s): want 1 binding with truth %s, got %+v", tc.target, tc.truth, why.Bindings)
			}
		}
	})

	t.Run("configured_value preserves Unknown on non-literal operands under both polarities", func(t *testing.T) {
		const rulesYAML = `schema: thinmint.rules/v1
rules:
- id: P_CFG_POS
  title: Positive configured_value
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [configured_value, c.subject.origin, c.expected]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
- id: P_CFG_NEG
  title: Negated configured_value
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [configured_value, c.subject.origin, c.expected]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
`
		plan, err := query.Compile([]query.Source{{Name: "cfg_probe.yaml", Data: []byte(rulesYAML)}}, engine.Registry())
		if err != nil {
			t.Fatalf("compile cfg probe: %v", err)
		}
		files := map[string]string{
			"test_cfg.py": `from unittest.mock import MagicMock

def test_configured_match():
    m = MagicMock()
    m.return_value = 7
    assert m() == 7

def test_configured_mismatch():
    m = MagicMock()
    m.return_value = 7
    assert m() == 8

def test_configured_non_literal():
    m = MagicMock()
    m.return_value = make_expected()
    assert m() == compute_expected()
`,
		}
		initFactTestRepo(t, files)
		cases := []struct {
			target  string
			posWant query.Truth
			negWant query.Truth
		}{
			{"test_cfg.py::test_configured_match", query.True, query.False},
			{"test_cfg.py::test_configured_mismatch", query.False, query.True},
			{"test_cfg.py::test_configured_non_literal", query.Unknown, query.Unknown},
		}
		for _, tc := range cases {
			for _, pair := range []struct {
				id   string
				want query.Truth
			}{
				{"P_CFG_POS", tc.posWant},
				{"P_CFG_NEG", tc.negWant},
			} {
				why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, pair.id, tc.target)
				if err != nil {
					t.Fatalf("ExplainRule(%s, %s): %v", pair.id, tc.target, err)
				}
				if len(why.Bindings) != 1 || why.Bindings[0].Truth != pair.want {
					t.Errorf("ExplainRule(%s, %s): want 1 binding with truth %s, got %+v", pair.id, tc.target, pair.want, why.Bindings)
				}
			}
		}
	})

	t.Run("T682 normalized_equality positive, locally shadowed, unresolved import, and parameter rebinding controls", func(t *testing.T) {
		files := map[string]string{
			"norm.py": `def normalize(xs):
    return [x.lower() for x in xs]
`,
			"test_builtin.py": `from norm import normalize

def test_builtin_set():
    assert set(normalize(['A', 'B'])) == {'a', 'b'}

def test_param_rebound_set(set):
    assert set(normalize(['A', 'B'])) == {'a', 'b'}
`,
			"test_shadowed.py": `from norm import normalize

def set(xs):
    return xs

def test_shadowed_set():
    assert set(normalize(['A', 'B'])) == {'a', 'b'}
`,
			"test_imported.py": `from norm import normalize
from custom_pkg import set

def test_imported_set():
    assert set(normalize(['A', 'B'])) == {'a', 'b'}
`,
		}
		initFactTestRepo(t, files)
		plan, err := compile("", false)
		if err != nil {
			t.Fatalf("compile bundled plan: %v", err)
		}
		rep, err := engine.Scan(plan, engine.Options{Rules: []string{"T682"}, Severity: "low", Workers: 1, Diagnostics: true})
		if err != nil {
			t.Fatalf("scan T682: %v", err)
		}
		fired := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T682" {
					fired[g.Test] = true
				}
			}
		}
		if !fired["test_builtin_set"] {
			t.Errorf("expected T682 on builtin set(normalize(...)), got %v", fired)
		}
		for _, name := range []string{"test_shadowed_set", "test_imported_set", "test_param_rebound_set"} {
			if fired[name] {
				t.Errorf("%s must NOT fire T682, got %v", name, fired)
			}
		}
		want := []struct {
			target string
			truth  query.Truth
		}{
			{"test_builtin.py::test_builtin_set", query.True},
			{"test_shadowed.py::test_shadowed_set", query.False},
			{"test_imported.py::test_imported_set", query.Unknown},
			{"test_builtin.py::test_param_rebound_set", query.Unknown},
		}
		for _, tc := range want {
			why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "T682", tc.target)
			if err != nil {
				t.Fatalf("ExplainRule(T682, %s): %v", tc.target, err)
			}
			if len(why.Bindings) != 1 || why.Bindings[0].Truth != tc.truth {
				t.Errorf("ExplainRule(T682, %s): want 1 binding with truth %s, got %+v", tc.target, tc.truth, why.Bindings)
			}
		}

		// Verify inner.Unknown / unresolved origin returns Unknown under BOTH polarities,
		// while a known non-production helper input returns False / True.
		const normProbeYAML = `schema: thinmint.rules/v1
rules:
- id: P_NORM_POS
  title: Positive normalized_equality
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      fact: [normalized_equality, test, c]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
- id: P_NORM_NEG
  title: Negated normalized_equality
  scope: test
  severity: low
  claim: admits
  select:
    from: test.checks
    as: c
    where:
      not:
        fact: [normalized_equality, test, c]
  witness: paired_slice
  risk: Probe only.
  advice: Probe only.
`
		normPlan, err := query.Compile([]query.Source{{Name: "norm_probe.yaml", Data: []byte(normProbeYAML)}}, engine.Registry())
		if err != nil {
			t.Fatalf("compile norm probe: %v", err)
		}
		initFactTestRepo(t, map[string]string{
			"test_inner_pol.py": `def local_helper(xs):
    return list(xs)

def test_nonprod_helper():
    assert set(local_helper(['A', 'B'])) == {'a', 'b'}

def test_unresolved_inner():
    assert set(unresolved_producer(['A', 'B'])) == {'a', 'b'}
`,
		})
		polCases := []struct {
			target  string
			posWant query.Truth
			negWant query.Truth
		}{
			{"test_inner_pol.py::test_nonprod_helper", query.False, query.True},
			{"test_inner_pol.py::test_unresolved_inner", query.Unknown, query.Unknown},
		}
		for _, tc := range polCases {
			for _, pair := range []struct {
				id   string
				want query.Truth
			}{
				{"P_NORM_POS", tc.posWant},
				{"P_NORM_NEG", tc.negWant},
			} {
				why, err := engine.ExplainRule(normPlan, engine.Options{Severity: "low", Workers: 1}, pair.id, tc.target)
				if err != nil {
					t.Fatalf("ExplainRule(%s, %s): %v", pair.id, tc.target, err)
				}
				if len(why.Bindings) != 1 || why.Bindings[0].Truth != pair.want {
					t.Errorf("ExplainRule(%s, %s): want 1 binding with truth %s, got %+v", pair.id, tc.target, pair.want, why.Bindings)
				}
			}
		}
	})
}
