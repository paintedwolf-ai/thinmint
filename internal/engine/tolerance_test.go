package engine

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestMinitestDeltaOmittedAndEpsilonToleranceSemantics(t *testing.T) {
	prodSrc := `class Scorer
  def score(x)
    x
  end
end
`
	testSrc := `require 'minitest/autorun'
require 'scorer'
class ToleranceSemanticsTest < Minitest::Test
  def test_wide_delta
    s = Scorer.new
    assert_in_delta 10.0, s.score(1), 10.0
  end
  def test_omitted_default_delta
    s = Scorer.new
    assert_in_delta 10.0, s.score(1)
  end
  def test_relative_epsilon
    s = Scorer.new
    assert_in_epsilon 10.0, s.score(1), 1.0
  end
  def test_exact_equal
    s = Scorer.new
    assert_equal 10.0, s.score(1)
  end
end
`
	idx := index.New(nil, nil)
	if err := idx.Add("lib/scorer.rb", []byte(prodSrc)); err != nil {
		t.Fatalf("add ruby production file: %v", err)
	}
	if err := idx.Add("test/tolerance_semantics_test.rb", []byte(testSrc)); err != nil {
		t.Fatalf("add ruby test file: %v", err)
	}
	open := idx.Open()
	endIfWaiting(t, "test/tolerance_semantics_test.rb")
	tests := open.Tests("test/tolerance_semantics_test.rb")
	if len(tests) != 4 {
		t.Fatalf("got %d tests, want 4", len(tests))
	}
	for i, tc := range tests {
		if len(tc.Checks) != 1 {
			t.Fatalf("test %d (%s) checks = %d, want 1", i, tc.Name, len(tc.Checks))
		}
	}

	requireProdOrigin := func(label string, c *graph.Check) {
		t.Helper()
		if len(c.Operands) < 2 || c.Operands[0] == nil {
			t.Fatalf("%s check operands = %+v, want >= 2 operands", label, c.Operands)
		}
		if c.Operands[0].Origin == nil || !c.Operands[0].Origin.Production {
			t.Fatalf("%s actual operand origin = %+v, want resolved production origin", label, c.Operands[0].Origin)
		}
	}

	// Explicit broad delta (10.0 ± 10.0 accepts 0 and 1): resolved True.
	requireProdOrigin("wide_delta", tests[0].Checks[0])
	if got := wideTolerance(tests[0], tests[0].Checks[0]); got != query.True {
		t.Errorf("wide assert_in_delta wideTolerance = %v, want True", got)
	}

	// The declared default excludes both zero and the input.
	omitted := tests[1].Checks[0]
	requireProdOrigin("omitted_default_delta", omitted)
	if got := wideTolerance(tests[1], omitted); omitted.Kind != "allclose" || got != query.False {
		t.Errorf("default delta gave %s, %v", omitted.Kind, got)
	}

	// Relative epsilon retains separate unmodeled condition behavior (never equal or abs allclose).
	cEps := tests[2].Checks[0]
	if cEps.Kind != "condition" {
		t.Fatalf("assert_in_epsilon check kind = %q, want condition", cEps.Kind)
	}
	if got := wideTolerance(tests[2], cEps); got != query.Unknown {
		t.Errorf("assert_in_epsilon wideTolerance = %v, want Unknown", got)
	}

	// Exact equality control is neither allclose nor wide tolerance.
	cEq := tests[3].Checks[0]
	if cEq.Kind != "equal" {
		t.Fatalf("assert_equal check kind = %q, want equal", cEq.Kind)
	}
	requireProdOrigin("exact_equal", cEq)
	if got := wideTolerance(tests[3], cEq); got != query.False {
		t.Errorf("assert_equal wideTolerance = %v, want False", got)
	}
}

func TestToleranceOperandRoles(t *testing.T) {
	const table = `framework: metrics
surfaces: [py]
bind: [{import: metrics}]
failure: throw
throws: builtins.AssertionError
names:
  nearby: {effect: check, kind: equal, compares: [close], combines: max, subject: {argument: 0}, operands: [{tolerance: 1, unit: relative}, {expected: 2}, {tolerance: 3, unit: absolute}]}
  strict: {effect: check, kind: equal, compares: [close], subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute, included: false}]}
  twice: {effect: check, kind: equal, compares: [close], combines: max, subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute}, {tolerance: 3, unit: absolute}]}
  untyped: {effect: check, kind: equal, subject: {argument: 0}, operands: [{expected: 1}, {tolerance: 2, unit: absolute}]}
`
	path := filepath.Join(t.TempDir(), "metrics.yaml")
	if err := os.WriteFile(path, []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	rows, err := frameworks.Extended(path)
	if err != nil {
		t.Fatal(err)
	}
	idx := index.New(nil, rows)
	if err := idx.Add("calc.py", []byte("def scale(x): return x * 2\n")); err != nil {
		t.Fatal(err)
	}
	const file = "test_scale.py"
	if err := idx.Add(file, []byte(`import metrics
from calc import scale

def test_limit():
    metrics.nearby(scale(4), 0.5, 8, 1)

def test_strict():
    metrics.strict(scale(4), 8, 4)

def test_duplicate():
    metrics.twice(scale(4), 8, 1, 4)

def test_missing_mode():
    metrics.untyped(scale(4), 8, 4)

def test_exact():
    assert scale(4) == 8
`)); err != nil {
		t.Fatal(err)
	}
	tests := idx.Open().Tests(file)
	if len(tests) != 5 {
		t.Fatalf("discovered %d tests", len(tests))
	}
	for _, test := range tests {
		if len(test.Checks) != 1 {
			t.Fatalf("%s: %d checks", test.Name, len(test.Checks))
		}
		c := test.Checks[0]
		a := newArena()
		n := a.wrap(c)
		wide, equal := query.Unknown, query.Unknown
		switch test.Name {
		case "test_limit":
			wide, equal = query.True, query.False
			if len(c.Operands) != 4 || n.Fields["expected"] != a.wrap(c.Operands[1]) || observationKind(c) != "relationship" {
				t.Fatalf("approximate check: %+v", c)
			}
			for i, want := range []float64{8, 1, 0.5} {
				if v, ok := parseFloatLiteral(c.Operands[i+1]); !ok || v != want {
					t.Errorf("operand %d = %g, known %v", i+1, v, ok)
				}
			}
		case "test_exact":
			wide, equal = query.False, query.True
		}
		if got := wideTolerance(test, c); got != wide {
			t.Errorf("%s: wide %v, want %v", test.Name, got, wide)
		}
		if got := a.fact("check_operator", []any{n, "equal"}); got != equal {
			t.Errorf("%s: equality %v, want %v", test.Name, got, equal)
		}
		if _, _, ok := lower(c); ok != (equal == query.True) {
			t.Errorf("%s: exact replay %v", test.Name, ok)
		}
	}
}
