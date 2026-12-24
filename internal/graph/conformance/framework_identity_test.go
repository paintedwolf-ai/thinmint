package conformance_test

import "testing"

func TestSourceBehindAssertionImports(t *testing.T) {
	const use = "from numpy.testing import assert_equal as verify\n\ndef test_balance(): verify(4, 8)\n"
	numeric := func(body string) map[string]string {
		files := python(use)
		if body != "" {
			files["numpy/__init__.py"] = ""
			files["numpy/testing.py"] = "def assert_equal(a, b): " + body + "\n"
		}
		return files
	}
	unit := func(body string) map[string]string {
		files := python("import unittest\n\nclass TestOrder(unittest.TestCase):\n    def test_total(self): self.assertEqual(4, 8)\n")
		if body != "" {
			files["unittest.py"] = "class TestCase:\n    def assertEqual(self, a, b): " + body + "\n"
		}
		return files
	}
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
		"external import":         {numeric(""), "condition 4, 8"},
		"local import":            {numeric("pass"), ""},
		"local import with check": {numeric("assert a == 11"), "equal 4, 11"},
		"external base":           {unit(""), "equal 4, 8"},
		"local base":              {unit("pass"), ""},
		"local base with check":   {unit("assert a == 11"), "equal 4, 11"},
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
