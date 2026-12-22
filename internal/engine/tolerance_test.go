package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestMinitestDeltaOmittedAndEpsilonToleranceSemantics(t *testing.T) {
	src := `require 'minitest/autorun'
class ToleranceSemanticsTest < Minitest::Test
  def test_wide_delta
    assert_in_delta 10.0, score(1), 10.0
  end
  def test_omitted_default_delta
    assert_in_delta 10.0, score(1)
  end
  def test_relative_epsilon
    assert_in_epsilon 10.0, score(1), 1.0
  end
  def test_exact_equal
    assert_equal 10.0, score(1)
  end
end
`
	idx := &graph.Index{Frameworks: fw.Builtin()}
	if err := idx.Add("tolerance_semantics_test.rb", []byte(src)); err != nil {
		t.Fatalf("add ruby test: %v", err)
	}
	lower := idx.Lowerer(map[string]bool{"tolerance_semantics_test.rb": true})
	tests := lower("tolerance_semantics_test.rb")
	if len(tests) != 4 {
		t.Fatalf("got %d tests, want 4", len(tests))
	}

	// Explicit broad delta (10.0 ± 10.0 accepts 0 and 1): resolved True.
	if got := wideTolerance(tests[0], tests[0].Checks[0]); got != query.True {
		t.Errorf("wide assert_in_delta wideTolerance = %v, want True", got)
	}

	// Omitted Minitest default delta (0.001): stays allclose without fabricating a
	// tolerance operand or degrading to exact equality; wideTolerance stays Unknown.
	if c := tests[1].Checks[0]; c.Kind != "allclose" || len(c.Operands) != 2 {
		t.Fatalf("omitted-delta check = %+v, want allclose with 2 operands", c)
	}
	if _, _, _, _, st := approxSpec(tests[1], tests[1].Checks[0]); st != query.Unknown {
		t.Errorf("omitted-delta approxSpec state = %v, want Unknown", st)
	}
	if got := wideTolerance(tests[1], tests[1].Checks[0]); got != query.Unknown {
		t.Errorf("omitted-delta wideTolerance = %v, want Unknown", got)
	}

	// Relative epsilon retains separate unmodeled condition behavior (never equal or abs allclose).
	if c := tests[2].Checks[0]; c.Kind != "condition" {
		t.Fatalf("assert_in_epsilon check kind = %q, want condition", c.Kind)
	}
	if got := wideTolerance(tests[2], tests[2].Checks[0]); got != query.False {
		t.Errorf("assert_in_epsilon wideTolerance = %v, want False", got)
	}

	// Exact equality control is neither allclose nor wide tolerance.
	if c := tests[3].Checks[0]; c.Kind != "equal" {
		t.Fatalf("assert_equal check kind = %q, want equal", c.Kind)
	}
	if got := wideTolerance(tests[3], tests[3].Checks[0]); got != query.False {
		t.Errorf("assert_equal wideTolerance = %v, want False", got)
	}
}
