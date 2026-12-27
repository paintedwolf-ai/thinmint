package lifecycle

import (
	"strings"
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

func TestAmbiguousDescriptors(t *testing.T) {
	const branch = `from typing import TYPE_CHECKING
if TYPE_CHECKING:
    marker = property
else:
    from functools import cached_property as marker
`
	custom := lifecycleTables(t, `framework: items
surfaces: [py]
bind: [{import: functools}]
names:
  cached_property: {registers: test, by: annotation}
`)
	const plain = "from choice import marker\nclass Product:\n    @marker\n    def value(self): return 1\n"
	for _, tc := range []struct {
		name, choice, consumer string
		set                    *frameworks.Set
		open, tests            int
	}{
		{"descriptor", branch, plain, nil, 0, 0},
		{"renamed", branch, "from choice import marker as apply\n@apply\ndef item(): pass\n", nil, 0, 0},
		{"unknown", strings.Replace(branch, "property\n", "missing\n", 1), plain, nil, 1, 0},
		{"alternative", strings.Replace(branch, "marker = property", "from runner import register as marker", 1), plain, nil, 1, 0},
		{"transformed", strings.Replace(branch, "marker = property", "marker = adapt(property)", 1), plain, nil, 1, 0},
		{"factory", branch, strings.Replace(plain, "@marker", "@marker()", 1), nil, 1, 0},
		{"registered", branch, plain, custom, 1, 0},
		{"direct registration", "from functools import cached_property as marker\n", "from choice import marker\n@marker\ndef item(): pass\n", custom, 0, 1},
		{"test", branch, "from choice import marker\n@marker\ndef test_item(): pass\n", nil, 0, 1},
		{"shadow", "def property(x): return x\n" + branch, plain, nil, 1, 0},
		{"modified module", "import functools\nfunctools.cached_property=register\n" + branch, plain, nil, 1, 0},
		{"dynamic exporter", branch + "globals()['marker']=register\n", plain, nil, 1, 0},
		{"dynamic reader", branch, strings.Replace(plain, "class Product", "globals()['marker']=register\nclass Product", 1), nil, 1, 0},
		{"changed", branch + "marker = transform(marker)\n", plain, nil, 1, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := tc.set
			if set == nil {
				set = frameworks.Builtin()
			}
			tests, open, err := discoverIn(t, set, "test_mod.py", map[string]string{"choice.py": tc.choice, "test_mod.py": tc.consumer})
			if err != nil || len(tests) != tc.tests || len(open) != tc.open {
				t.Fatalf("tests=%s open=%+v err=%v", summary(tests), open, err)
			}
			if tc.name == "test" && len(tests[0].Gaps) == 0 {
				t.Error("unknown decorator on a collected test lost its gap")
			}
		})
	}
}

func TestClassArgumentsAndDecorators(t *testing.T) {
	const body = `class Base(metaclass=Meta):
    pass

class TestValue(Base):
    def test_value(self):
        assert 1
`
	for _, mark := range []string{"", "@external\n"} {
		source := "class Meta(type): pass\n" + mark + body
		tests := read(t, map[string]string{"test_value.py": source})
		if len(tests) != 1 || (len(tests[0].Gaps) > 0) != (mark != "") {
			t.Errorf("mark %q: %s", mark, summary(tests))
		}
	}
}
