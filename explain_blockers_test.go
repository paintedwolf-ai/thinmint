package main

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestExplainDecisiveBlockers(t *testing.T) {
	initFactTestRepo(t, map[string]string{
		"test_parts.py": `from numpy.testing import assert_equal, assert_, assert_raises_regex
from outside import fetch, save

def test_parts(source):
    parts = fetch(source)
    assert_equal(parts, [3, 8])
    save(parts)

def test_limit(source):
    with assert_raises_regex(ValueError, 'limit'):
        fetch(9)
        assert_(fetch.total == 9)
`,
		"units_test.go": `package sample
import (
    "testing"
    "github.com/stretchr/testify/assert"
)
func TestUnits(t *testing.T) {
    units := read()
    assert.EqualValues(t, 3, units)
    record(units)
}
`,
	})
	plan := bundledPlanForTests(t)
	probe, err := query.Compile([]query.Source{{Name: "probe.yaml", Data: []byte(`schema: thinmint.rules/v1
rules:
- id: PROBE_EQ
  title: Equal check
  scope: test
  severity: low
  claim: cannot_fail
  select:
    from: test.checks
    as: item
    where:
      fact: [check_operator, item, equal]
  witness: source_span
  risk: Probe.
  advice: Probe.
`)}}, engine.Registry())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		target string
		line   int
	}{
		{"test_parts.py::test_parts", 6},
		{"units_test.go::TestUnits", 8},
	} {
		// The loose comparison leaves the operator unknown even without
		// the unresolved calls that produce and use its operand.
		rep, err := engine.ExplainRule(probe, engine.Options{}, "PROBE_EQ", tc.target)
		if err != nil {
			t.Fatal(err)
		}
		if len(rep.Unknowns) < 2 || len(rep.Bindings) != 1 {
			t.Fatalf("%s: %+v", tc.target, rep)
		}
		b := rep.Bindings[0]
		if b.Span.Line != tc.line || b.Truth != query.Unknown || b.Decisive == nil || b.Decisive.Op != "check_operator" || b.Decisive.Truth != query.Unknown || len(b.Blocking) != 0 {
			t.Errorf("%s: %+v", tc.target, b)
		}
	}

	// A missing provider can block a conclusion. The completeness
	// guard is unknown because that declaration gap exists.
	rep, err := engine.ExplainRule(plan, engine.Options{}, "T409", "test_parts.py::test_limit")
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Bindings) != 2 {
		t.Fatalf("bindings: %+v", rep.Bindings)
	}
	b := rep.Bindings[1]
	if b.Span.Line != 12 || b.Truth != query.Unknown || b.Decisive == nil || b.Decisive.Op != "unknown_hides_check" || b.Decisive.Truth != query.True || len(b.Blocking) != 1 || b.Blocking[0].Span.Line != 9 || b.Blocking[0].Extent != "declaration" {
		t.Errorf("declaration gap: %+v", b)
	}
}
