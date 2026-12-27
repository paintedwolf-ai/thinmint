package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Hypothesis generated inputs lower as unknown values consumed by the test's
// checks: bare `assert x` lowers a truthy check over an unknown operand (so
// unknown-domain checks stay uncertain), relational checks (`assert x > 0`)
// preserve their comparison kind over the unknown operand, and invalid/unmodeled
// bindings remain incomplete rather than fabricating definite bindings.
func TestHypothesisLowerEvidence(t *testing.T) {
	t.Parallel()
	const head = "from hypothesis import given, strategies as st\n\n"
	lowerOne := func(t *testing.T, body string) *graph.Test {
		t.Helper()
		surface, _ := language.ForPath("test_a.py")
		tree, err := syntax.Parse("test_a.py", surface, []byte(head+body))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		tests, _, err := l.File(tree, graph.FileLimit)
		if err != nil {
			t.Fatal(err)
		}
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		return tests[0]
	}

	t.Run("unknown-domain bare truthiness consumes unknown generated value", func(t *testing.T) {
		t.Parallel()
		gt := lowerOne(t, "@given(st.booleans())\ndef test_a(x):\n    assert x\n")
		if gt.Incomplete() {
			t.Fatalf("expected complete test, got unknowns %+v", gt.Unknowns)
		}
		if len(gt.Checks) != 1 || gt.Checks[0].Kind != string(frameworks.Truthy) {
			t.Fatalf("expected single truthy check, got %+v", gt.Checks)
		}
		if ops := gt.Checks[0].Operands; len(ops) != 1 || !ops[0].Unknown {
			t.Errorf("expected truthy check to consume one unknown generated value, got operands=%+v", ops)
		}
	})

	t.Run("relational check consumes unknown generated value with gt kind", func(t *testing.T) {
		t.Parallel()
		gt := lowerOne(t, "@given(st.integers())\ndef test_a(x):\n    assert x > 0\n")
		if gt.Incomplete() {
			t.Fatalf("expected complete test, got unknowns %+v", gt.Unknowns)
		}
		if len(gt.Checks) != 1 || gt.Checks[0].Kind != string(frameworks.Gt) {
			t.Fatalf("expected single gt check, got %+v", gt.Checks)
		}
		if ops := gt.Checks[0].Operands; len(ops) != 2 || !ops[0].Unknown {
			t.Errorf("expected gt check to consume unknown generated LHS, got operands=%+v", ops)
		}
	})

	t.Run("named keyword-only binding lowers cleanly", func(t *testing.T) {
		t.Parallel()
		gt := lowerOne(t, "@given(x=st.integers())\ndef test_a(*, x):\n    assert x > 0\n")
		if gt.Incomplete() {
			t.Fatalf("expected complete test, got unknowns %+v", gt.Unknowns)
		}
		if len(gt.Checks) != 1 || gt.Checks[0].Kind != string(frameworks.Gt) {
			t.Fatalf("expected single gt check, got %+v", gt.Checks)
		}
		if ops := gt.Checks[0].Operands; len(ops) != 2 || !ops[0].Unknown {
			t.Errorf("expected gt check to consume unknown generated LHS, got operands=%+v", ops)
		}
	})

	t.Run("positional strategy on keyword-only stays incomplete", func(t *testing.T) {
		t.Parallel()
		gt := lowerOne(t, "@given(st.integers())\ndef test_a(*, x):\n    assert x > 0\n")
		if !gt.Incomplete() {
			t.Fatalf("expected incomplete test for invalid positional keyword-only @given, got unknowns=%+v", gt.Unknowns)
		}
	})
}
