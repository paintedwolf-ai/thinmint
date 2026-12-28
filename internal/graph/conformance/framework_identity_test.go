package conformance_test

import (
	"slices"
	"testing"
)

func TestSourceBehindAssertionImports(t *testing.T) {
	const use = "from numpy.testing import assert_equal as verify\n\ndef test_balance(): verify(4, 8)\n"
	numeric := func(local bool) map[string]string {
		files := python(use)
		if local {
			files["numpy/__init__.py"] = ""
			files["numpy/testing.py"] = "def assert_equal(a, b): pass\n"
		}
		return files
	}
	unit := func(local bool) map[string]string {
		files := python("import unittest\n\nclass TestOrder(unittest.TestCase):\n    def test_total(self): self.assertEqual(4, 8)\n")
		if local {
			files["unittest.py"] = "class TestCase:\n    def assertEqual(self, a, b): pass\n"
		}
		return files
	}
	// An assert in production code is a guard. Reexport actual test helpers
	// through the same names to show which comparison reaches the test.
	numericHelper := numeric(true)
	numericHelper["numpy/testing.py"] = "from test_helpers import assert_equal\n"
	numericHelper["test_helpers.py"] = "def assert_equal(a, b): assert a == 11\n"
	unitHelper := unit(true)
	unitHelper["unittest.py"] = "from test_helpers import TestCase\n"
	unitHelper["test_helpers.py"] = "class TestCase:\n    def assertEqual(self, a, b): assert a == 11\n"
	goCheck := func(local bool) map[string]string {
		files := golang("import (\n    \"testing\"\n    \"github.com/stretchr/testify/assert\"\n)\nfunc TestBalance(t *testing.T) { assert.Equal(t, 8, 4) }\n")
		if local {
			files["go.mod"] += "require github.com/stretchr/testify v1.2.0\nreplace github.com/stretchr/testify => ./stub\n"
			files["stub/go.mod"] = "module github.com/stretchr/testify\n"
			files["stub/assert/verify.go"] = "package assert\nimport \"testing\"\nfunc Equal(t *testing.T, x, y int) bool { return true }\n"
		}
		return files
	}
	alias := golang("import (\n    \"testing\"\n    \"example.com/shop/helpers\"\n)\nfunc TestBalance(t *testing.T) { helpers.Check(t, 8, 4) }\n")
	alias["helpers/check.go"] = "package helpers\nimport \"github.com/stretchr/testify/assert\"\nvar Check = assert.Equal\n"
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"external import":                  {numeric(false), "condition 4, 8"},
		"local import":                     {numeric(true), ""},
		"local import with check":          {numericHelper, "equal 4, 11"},
		"external base":                    {unit(false), "equal 4, 8"},
		"local base":                       {unit(true), ""},
		"local base with check":            {unitHelper, "equal 4, 11"},
		"external package via local alias": {alias, "equal 4, 8"},
		"external package":                 {goCheck(false), "equal 4, 8"},
		"local replacement":                {goCheck(true), ""},
	} {
		t.Run(name, func(t *testing.T) {
			x := lowered(t, c.files)
			if x.Failed() || stated(x) != c.want {
				t.Fatalf("got %q, want %q, unknowns %v", stated(x), c.want, x.Unknowns)
			}
		})
	}
}

// A guard in production code can reject the caller even though it isn't a
// test assertion. The exception alone does not say which inputs it rejects.
func TestLocalAssertionFailureEffects(t *testing.T) {
	for _, c := range []struct {
		body     string
		total    bool
		failures []string
	}{
		{"pass", true, nil},
		{"assert item", false, nil},
		{"if not item: raise AssertionError", false, []string{"builtins.AssertionError"}},
		{"if item: raise AssertionError", false, []string{"builtins.AssertionError"}},
		{"if not item: raise ValueError", false, []string{"builtins.ValueError"}},
	} {
		t.Run(c.body, func(t *testing.T) {
			files := python("from numpy.testing import assert_\n\ndef test_active(): assert_(False)\n")
			files["numpy/__init__.py"] = ""
			files["numpy/testing/__init__.py"] = "from .checks import *\n"
			files["numpy/testing/checks.py"] = "__all__ = ['assert_']\n\ndef assert_(item):\n    " + c.body + "\n"
			x := lowered(t, files)
			if x.Failed() || len(x.Checks) != 0 || len(x.Operations) != 1 {
				t.Fatalf("checks %q, operations %d, unknowns %v", stated(x), len(x.Operations), x.Unknowns)
			}
			op := x.Operations[0]
			if !op.Production || op.Total != c.total || !slices.Equal(op.FailureTypes, c.failures) {
				t.Errorf("production %t, total %t, failures %v, want %v", op.Production, op.Total, op.FailureTypes, c.failures)
			}
		})
	}
}

func TestSuppliedReceiverWrites(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			name, setup string
			open        bool
		}{
			{"original", "", false},
			{"direct", "Test.prototype.ok = fail", true},
			{"alias", "const a = Test.prototype; const p = a; p.ok = fail", true},
			{"type alias", "const A = Test; A.prototype.ok = fail", true},
			{"sibling", "Test.prototype.equal = fail", false},
			{"other owner", "class Other {}; Other.prototype.ok = fail", false},
			{"supplied name", "Test.ok = fail", true},
		} {
			t.Run(ext+"/"+tc.name, func(t *testing.T) {
				src := `import test, { Test } from "tape"
function fail() { throw Error() }
` + tc.setup + `
test("read", t => {
  t.ok(true)
  t.end()
})`
				d := lowered(t, map[string]string{"read.test." + ext: src})
				ok, end := false, false
				for _, c := range d.Checks {
					ok = ok || c.Line == 5
					end = end || c.Line == 6
				}
				if !end || ok == tc.open || d.ChecksClosed() == tc.open {
					t.Errorf("ok=%t end=%t closed=%t, want only ok uncertain=%t", ok, end, d.ChecksClosed(), tc.open)
				}
			})
		}
	}
}

func TestAppendedModuleMarkSkipControls(t *testing.T) {
	for _, tc := range []struct {
		name        string
		marks       string
		wantSkipped bool
	}{
		{
			name:        "appended_skip",
			marks:       "pytestmark = [pytest.mark.skipif(False, reason='y')]\npytestmark += [pytest.mark.skip(reason='x')]\n",
			wantSkipped: true,
		},
		{
			name:        "appended_skipif_false",
			marks:       "pytestmark = [pytest.mark.skipif(False, reason='y')]\npytestmark += [pytest.mark.skipif(False, reason='x')]\n",
			wantSkipped: false,
		},
		{
			name:        "absent_pytestmark",
			marks:       "",
			wantSkipped: false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{
				"prod.py":   "def compute(x):\n    return x + 1\n",
				"test_a.py": "from prod import compute\nimport pytest\n" + tc.marks + "def test_a():\n    assert compute(1) == 2\n",
			}
			x := lowered(t, files)
			if x.Failed() {
				t.Fatalf("lowering failed: %v", x.Unknowns)
			}
			if x.Skipped != tc.wantSkipped {
				t.Fatalf("%s: Skipped=%v, want %v", tc.name, x.Skipped, tc.wantSkipped)
			}
		})
	}
}

func TestChaiDeepEqualSemanticsOnCompositeValue(t *testing.T) {
	files := map[string]string{
		"x.test.js": `import { expect } from "chai";
test("x", () => {
  const got = [1, 2];
  expect(got).to.equal([1, 2]);
  expect(got).to.deep.equal([1, 2]);
});
`,
	}
	x := lowered(t, files)
	if x.Failed() || len(x.Checks) != 2 {
		t.Fatalf("expected 2 checks, got %d (failed=%v unknowns=%v)", len(x.Checks), x.Failed(), x.Unknowns)
	}
	plain, deep := x.Checks[0], x.Checks[1]
	if plain.Kind != "equal" || deep.Kind != "equal" {
		t.Fatalf("expected both checks to be equal, got plain=%q deep=%q", plain.Kind, deep.Kind)
	}
	// Reference equality on two distinct array literals is not satisfied, whereas
	// deep equality compares value structure (leaving composite replay conservative
	// rather than conflating deep with reference equality).
	if plain.Pass == deep.Pass && plain.Fail == deep.Fail && plain.Unknown == deep.Unknown {
		t.Fatalf("plain equal and deep.equal produced identical verdicts on distinct array literals: plain=%+v deep=%+v", plain, deep)
	}
}
