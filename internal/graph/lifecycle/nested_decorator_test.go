package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
)

// Local decorated definitions inside a function body execute at runtime rather
// than at collection, so their unresolved decorators do not report possible
// unrecognized tests. Module-level and collected-class-level unresolved
// decorators beside a recognized test still report Unclassified.
func TestNestedDecoratedDefinitionsDoNotReportPossibleTests(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		source    string
		wantTests string
		wantOpen  int
	}{
		"decorated method on local class inside test": {
			source: `def test_default_decorator():
    class C:
        y = make_field()

        @y.default
        def compute(self):
            return 1

    assert C().compute() == 1
`,
			wantTests: "test_default_decorator runs",
			wantOpen:  0,
		},
		"decorated local function inside test": {
			source: `def test_validator_decorator_single():
    a = make_field()

    @a.validator
    def check(self, attr, value):
        pass

    assert check is not None
`,
			wantTests: "test_validator_decorator_single runs",
			wantOpen:  0,
		},
		"local class with test-named method inside test": {
			source: `def test_outer():
    class TestLocal:
        def test_inner(self):
            pass

    assert TestLocal is not None
`,
			wantTests: "test_outer runs",
			wantOpen:  0,
		},
		"module-level unresolved decorator beside recognized test": {
			source: `from external import unknown_reg

@unknown_reg
def helper():
    pass

def test_ok():
    assert 1 == 1
`,
			wantTests: "test_ok runs",
			wantOpen:  1,
		},
		"top-level class method unresolved decorator beside recognized test": {
			source: `from external import unknown_reg

class TestSuite:
    @unknown_reg
    def helper(self):
        pass

    def test_ok(self):
        assert 1 == 1
`,
			wantTests: "TestSuite/test_ok runs",
			wantOpen:  1,
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			tests, open, err := discoverIn(t, frameworks.Builtin(), "", map[string]string{"test_a.py": tc.source})
			if err != nil {
				t.Fatal(err)
			}
			if got := summary(tests); got != tc.wantTests {
				t.Errorf("tests = %q, want %q", got, tc.wantTests)
			}
			if len(open) != tc.wantOpen {
				t.Errorf("open = %d (%+v), want %d", len(open), open, tc.wantOpen)
			}
		})
	}
}
