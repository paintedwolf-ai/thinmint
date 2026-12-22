package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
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
	idx := &graph.Index{Frameworks: fw.Builtin()}
	if err := idx.Add("lib/scorer.rb", []byte(prodSrc)); err != nil {
		t.Fatalf("add ruby production file: %v", err)
	}
	if err := idx.Add("test/tolerance_semantics_test.rb", []byte(testSrc)); err != nil {
		t.Fatalf("add ruby test file: %v", err)
	}
	lower := idx.Lowerer(map[string]bool{
		"lib/scorer.rb":                    true,
		"test/tolerance_semantics_test.rb": true,
	})
	tests := lower("test/tolerance_semantics_test.rb")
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

	// Omitted Minitest default delta (0.001): stays allclose without fabricating a
	// tolerance operand or degrading to exact equality; wideTolerance stays Unknown.
	cOmitted := tests[1].Checks[0]
	if cOmitted.Kind != "allclose" || len(cOmitted.Operands) != 2 {
		t.Fatalf("omitted-delta check = %+v, want allclose with 2 operands", cOmitted)
	}
	requireProdOrigin("omitted_default_delta", cOmitted)
	if _, _, _, _, st := approxSpec(tests[1], cOmitted); st != query.Unknown {
		t.Errorf("omitted-delta approxSpec state = %v, want Unknown", st)
	}
	if got := wideTolerance(tests[1], cOmitted); got != query.Unknown {
		t.Errorf("omitted-delta wideTolerance = %v, want Unknown", got)
	}

	// Relative epsilon retains separate unmodeled condition behavior (never equal or abs allclose).
	cEps := tests[2].Checks[0]
	if cEps.Kind != "condition" {
		t.Fatalf("assert_in_epsilon check kind = %q, want condition", cEps.Kind)
	}
	if got := wideTolerance(tests[2], cEps); got != query.False {
		t.Errorf("assert_in_epsilon wideTolerance = %v, want False", got)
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
