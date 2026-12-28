package conformance_test

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// A response sequence can raise before control reaches the try block.
// Creating the double, or an unobserved awaitable, does not draw an answer.
func TestCaughtAssertionAfterDouble(t *testing.T) {
	plan := *pairPlan(t)
	for _, tc := range []struct{ name, setup, want string }{
		{"unused", "m = Mock(side_effect=[])", "match"},
		{"data", "Mock(return_value=ValueError())()", "match"},
		{"direct raise", "Mock(side_effect=ValueError())()", "clear"},
		{"exhaustion", "Mock(side_effect=[])()", "unknown"},
		{"exception", "Mock(side_effect=[ValueError(), 2])()", "unknown"},
		{"assigned", "m = Mock()\n    m.side_effect = [1]\n    m()\n    m()", "unknown"},
		{"dormant", "pending = AsyncMock(side_effect=[])()", "match"},
		{"opaque target", "with patch(\"vendor.fetch\", side_effect=[]) as fetch:\n        await fetch()", "unknown"},
		{"observed", "await AsyncMock(side_effect=[])()", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := "from unittest.mock import Mock, AsyncMock, patch\nimport pytest\n@pytest.mark.asyncio\nasync "
			text += "def test_case():\n    " + tc.setup + `
    try:
        assert False
    except AssertionError:
        pass
`
			got, detail, _ := answer(plan, pair{Surface: "py", Rule: "T624"}, &pairCase{Expect: tc.want, files: map[string]string{"test_answers.py": text}})
			if got != tc.want {
				t.Fatalf("caught check: got %s, want %s (%s)", got, tc.want, detail)
			}
		})
	}
}

func TestSequentialDoubleRoutes(t *testing.T) {
	files := map[string]string{"test_answers.py": `from unittest.mock import Mock
def test_case():
    assert "ready"
    read = Mock(side_effect=[ValueError(), 2])
    try:
        actual = read()
        assert actual == 2
    except ValueError:
        assert read.called
`}
	x := lowered(t, files)
	if len(x.Checks) != 3 {
		t.Fatalf("expected checks before and on both continuations, got %d", len(x.Checks))
	}
	before := x.Checks[0]
	if on, known := x.OnModeledPath(before); !known || !on {
		t.Error("later uncertainty hid the earlier check")
	}
	for _, c := range x.Checks[1:] {
		if !slices.ContainsFunc(x.Paths, func(p *graph.Path) bool { return slices.Contains(p.Checks, c) }) {
			t.Errorf("line %d missing from possible paths", c.Line)
		}
		if _, known := x.OnModeledPath(c); known {
			t.Errorf("line %d has definite reachability", c.Line)
		}
	}
	tryCheck, exceptCheck := x.Checks[1], x.Checks[2]
	var tryOnly, exceptOnly bool
	for _, p := range x.Paths {
		hasTry := slices.Contains(p.Checks, tryCheck)
		hasExcept := slices.Contains(p.Checks, exceptCheck)
		if hasTry && hasExcept {
			t.Errorf("single path conflated try continuation (line %d) and except continuation (line %d)", tryCheck.Line, exceptCheck.Line)
		}
		if hasTry && !hasExcept {
			tryOnly = true
		}
		if hasExcept && !hasTry {
			exceptOnly = true
		}
		if p.IsSuccessful() {
			t.Error("an open answer gave a successful witness")
		}
	}
	if !tryOnly || !exceptOnly {
		t.Errorf("expected separate continuation paths: tryOnly=%t exceptOnly=%t", tryOnly, exceptOnly)
	}
	got, detail, _ := answer(*pairPlan(t), pair{Surface: "py", Rule: "T405"}, &pairCase{Expect: "match", files: files})
	if got != "match" {
		t.Fatalf("independent constant: got %s (%s)", got, detail)
	}
}
