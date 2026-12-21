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
		if seen["P_EQ"] || seen["P_NOT_EQ"] {
			t.Errorf("unmodeled condition must preserve Unknown under check_operator(equal) and not check_operator(equal), got %v", seen)
		}
		if !seen["P_NOT_INERT"] {
			t.Errorf("real unmodeled condition check must still satisfy not check_operator(inert), got %v", seen)
		}
	})
}
