package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestFM07Phase1MigratedPredicates(t *testing.T) {
	t.Run("value.double_derived paired positive, configured control, and unbound lookalike", func(t *testing.T) {
		files := map[string]string{
			"test_double.py": `from unittest.mock import MagicMock

def test_unconfigured_double():
    m = MagicMock()
    assert m.result == 1

def test_configured_double():
    m = MagicMock(return_value=1)
    assert m() == 1
`,
		}
		rep := scanTempFiles(t, files, "T608")
		fired := map[string]map[string]bool{}
		for _, g := range rep.Groups {
			if fired[g.Test] == nil {
				fired[g.Test] = map[string]bool{}
			}
			for _, f := range g.Findings {
				fired[g.Test][f.Rule.ID] = true
			}
		}
		if !fired["test_unconfigured_double"]["T608"] {
			t.Errorf("expected T608 on unconfigured MagicMock auto-member, got %v", fired["test_unconfigured_double"])
		}
		if fired["test_configured_double"]["T608"] {
			t.Errorf("expected configured MagicMock to clear T608, got %v", fired["test_configured_double"])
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
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				seen[f.Rule.ID] = true
			}
		}
		if seen["P_EQ"] || seen["P_NOT_EQ"] || seen["P_THROWS"] || seen["P_NOT_THROWS"] {
			t.Errorf("unmodeled condition must preserve Unknown under check_operator(equal/throws) and their negations, got %v", seen)
		}
		if !seen["P_NOT_INERT"] {
			t.Errorf("real unmodeled condition check must still satisfy not check_operator(inert), got %v", seen)
		}
	})

	t.Run("check.positive_constant witness preserved and negated branch requires boolean literal", func(t *testing.T) {
		files := map[string]string{
			"test_const.py": `def test_always_true():
    assert True

def test_negated_false():
    assert not False

def test_negated_non_boolean():
    assert not 1

def test_negated_unresolved():
    assert not unknown_flag()

def test_real_check():
    assert compute(1) == 2
`,
		}
		rep := scanTempFiles(t, files, "T405")
		fired := map[string]bool{}
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T405" {
					fired[g.Test] = true
					if g.Test == "test_always_true" && (f.Witness == nil || f.Witness.Value == "") {
						t.Errorf("expected non-empty T405 witness from primitive proof steps, got %+v", f.Witness)
					}
				}
			}
		}
		if !fired["test_always_true"] {
			t.Errorf("expected T405 on assert True, got %v", fired)
		}
		if fired["test_negated_non_boolean"] {
			t.Errorf("negated non-boolean literal (assert not 1) must NOT fire T405, got %v", fired)
		}
		if fired["test_negated_unresolved"] {
			t.Errorf("negated unresolved call must abstain and NOT fire T405, got %v", fired)
		}
		if fired["test_real_check"] {
			t.Errorf("real check must NOT fire T405, got %v", fired)
		}
	})

	t.Run("normalized_equality rejects locally shadowed set() definition", func(t *testing.T) {
		files := map[string]string{
			"prod.py": `def compute(x):
    return [x, x + 1]
`,
			"test_norm.py": `from prod import compute

def set(xs):
    return xs

def test_shadowed_set():
    assert set(compute(1)) == [1, 2]
`,
		}
		rep := scanTempFiles(t, files, "T641")
		for _, g := range rep.Groups {
			for _, f := range g.Findings {
				if f.Rule.ID == "T641" && g.Test == "test_shadowed_set" {
					t.Errorf("locally shadowed def set(xs) must not trigger T641 normalized_equality")
				}
			}
		}
	})
}
