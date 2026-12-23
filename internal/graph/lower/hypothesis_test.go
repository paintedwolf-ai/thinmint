package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Hypothesis generated inputs lower as unknown values so unknown-domain checks
// (like bare `assert x`) stay uncertain while relational checks (`assert x > 0`)
// preserve their comparison operator, and unmodeled/invalid bindings remain
// incomplete rather than fabricating definite bindings.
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
		tests, _, err := l.File(tree)
		if err != nil {
			t.Fatal(err)
		}
		if len(tests) != 1 {
			t.Fatalf("got %d tests, want 1", len(tests))
		}
		return tests[0]
	}

	hasUnknownParam := func(gt *graph.Test, name string) bool {
		for _, v := range gt.Values {
			if v.Name == name && v.Unknown {
				return true
			}
		}
		return false
	}

	t.Run("unknown-domain bare truthiness stays unknown", func(t *testing.T) {
		t.Parallel()
		gt := lowerOne(t, "@given(st.booleans())\ndef test_a(x):\n    assert x\n")
		if gt.Incomplete() {
			t.Fatalf("expected complete test, got unknowns %+v", gt.Unknowns)
		}
		if !hasUnknownParam(gt, "x") {
			t.Errorf("expected generated parameter x to lower with Unknown=true, values=%+v", gt.Values)
		}
		if len(gt.Checks) != 1 || gt.Checks[0].Kind != string(frameworks.Truthy) {
			t.Errorf("expected single truthy check, got %+v", gt.Checks)
		}
	})

	t.Run("relational check preserves operator on generated input", func(t *testing.T) {
		t.Parallel()
		gt := lowerOne(t, "@given(st.integers())\ndef test_a(x):\n    assert x > 0\n")
		if gt.Incomplete() {
			t.Fatalf("expected complete test, got unknowns %+v", gt.Unknowns)
		}
		if !hasUnknownParam(gt, "x") {
			t.Errorf("expected generated parameter x to lower with Unknown=true, values=%+v", gt.Values)
		}
		if len(gt.Checks) != 1 || gt.Checks[0].Kind != string(frameworks.Gt) {
			t.Errorf("expected single gt check, got %+v", gt.Checks)
		}
	})

	t.Run("named keyword-only binding lowers cleanly", func(t *testing.T) {
		t.Parallel()
		gt := lowerOne(t, "@given(x=st.integers())\ndef test_a(*, x):\n    assert x > 0\n")
		if gt.Incomplete() {
			t.Fatalf("expected complete test, got unknowns %+v", gt.Unknowns)
		}
		if !hasUnknownParam(gt, "x") {
			t.Errorf("expected generated parameter x to lower with Unknown=true, values=%+v", gt.Values)
		}
		if len(gt.Checks) != 1 || gt.Checks[0].Kind != string(frameworks.Gt) {
			t.Errorf("expected single gt check, got %+v", gt.Checks)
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
