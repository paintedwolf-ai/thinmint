package conformance_test

import "testing"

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
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"external import":         {numeric(false), "condition 4, 8"},
		"local import":            {numeric(true), ""},
		"local import with check": {numericHelper, "equal 4, 11"},
		"external base":           {unit(false), "equal 4, 8"},
		"local base":              {unit(true), ""},
		"local base with check":   {unitHelper, "equal 4, 11"},
		"external package":        {goCheck(false), "equal 4, 8"},
		"local replacement":       {goCheck(true), ""},
	} {
		t.Run(name, func(t *testing.T) {
			x := lowered(t, c.files)
			if x.Failed() || stated(x) != c.want {
				t.Fatalf("got %q, want %q, unknowns %v", stated(x), c.want, x.Unknowns)
			}
		})
	}
}
