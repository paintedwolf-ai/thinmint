package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestNormalizedEqualityBothPolarities(t *testing.T) {
	files := map[string]string{
		"norm.py": `def normalize(xs):
    return [x.lower() for x in xs]

def opaque_norm(xs):
    return external_call(xs)
`,
		"test_builtin.py": `from norm import normalize, opaque_norm

def test_builtin_set():
    assert set(normalize(['A', 'B'])) == {'a', 'b'}

def test_resolved_opaque_producer():
    assert set(opaque_norm(['A', 'B'])) == {'a', 'b'}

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
	want := []struct {
		target string
		truth  query.Truth
	}{
		{"test_builtin.py::test_builtin_set", query.True},
		{"test_builtin.py::test_resolved_opaque_producer", query.True},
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
}
