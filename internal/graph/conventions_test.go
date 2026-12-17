package graph

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func withTables(t *testing.T, set *fw.Set, files map[string]string) []*Test {
	t.Helper()
	i := Index{Frameworks: set}
	tracked := map[string]bool{}
	for path, data := range files {
		tracked[path] = true
		if err := i.Add(path, []byte(data)); err != nil {
			t.Fatal(path, err)
		}
	}
	var out []*Test
	i.Tests(tracked, func(x *Test) { out = append(out, x) })
	return out
}

// A project's own table binds its helper only through the module it names.
func TestUserTableBindsThroughImport(t *testing.T) {
	path := filepath.Join(t.TempDir(), "soup.yaml")
	table := "framework: soup\nsurfaces: [py]\nbind:\n  - import: soup\nnames:\n  assertSoup: {effect: check, kind: equal, operands: {actual: 0, expected: 1}}\n"
	if err := os.WriteFile(path, []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := fw.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, src string
		equal     bool
	}{
		{"imported", "from soup import assertSoup\n\ndef test_bowl():\n    got = bowl(1)\n    assertSoup(got, 3)\n", true},
		{"module alias", "import soup as s\n\ndef test_bowl():\n    got = bowl(1)\n    s.assertSoup(got, 3)\n", true},
		{"not imported", "def test_bowl():\n    got = bowl(1)\n    assertSoup(got, 3)\n", false},
		{"other module", "from stew import assertSoup\n\ndef test_bowl():\n    got = bowl(1)\n    assertSoup(got, 3)\n", false},
		{"shadowed", "from soup import assertSoup\n\ndef test_bowl():\n    assertSoup = lambda a, b: None\n    got = bowl(1)\n    assertSoup(got, 3)\n", false},
	}
	for _, c := range cases {
		x := withTables(t, set, map[string]string{"test_bowl.py": c.src})
		if len(x) != 1 {
			t.Fatalf("%s: %d tests", c.name, len(x))
		}
		var eq *Check
		for _, k := range x[0].Checks {
			if k.Kind == "equal" {
				eq = k
			}
		}
		if (eq != nil) != c.equal {
			t.Fatalf("%s: equal check %v, checks %v", c.name, eq != nil, x[0].Checks)
		}
		if eq != nil && (eq.Operands[0].Name != "bowl" || eq.Operands[1].Raw != "3") {
			t.Fatalf("%s: roles %q %q", c.name, eq.Operands[0].Name, eq.Operands[1].Raw)
		}
	}
	// The builtin tables alone leave the helper unbound.
	x := one(t, "test_bowl.py", cases[0].src)
	for _, k := range x.Checks {
		if k.Kind == "equal" {
			t.Fatal("builtin tables bound assertSoup")
		}
	}
}

// Operand order comes from the bound table: Testify puts expected first and
// Tape puts actual first, and both report the actual operand, the result of
// f, first.
func TestOperandOrderFollowsTheTable(t *testing.T) {
	cases := []struct{ name, path, src string }{
		{"testify", "order_test.go", "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/assert\"\n)\nfunc TestOrder(t *testing.T) {\n\tgot := f(1)\n\tassert.Equal(t, 3, got)\n}"},
		{"tape", "order.test.js", "import test from \"tape\";\ntest(\"order\", (t) => {\n  const got = f(1);\n  t.equal(got, 3);\n  t.end();\n});"},
		{"unittest", "test_order.py", "import unittest\nclass T(unittest.TestCase):\n    def test_order(self):\n        got = f(1)\n        self.assertEqual(got, 3)\n"},
	}
	for _, c := range cases {
		x := one(t, c.path, c.src)
		if len(x.Checks) != 1 || x.Checks[0].Kind != "equal" {
			t.Fatalf("%s: checks %v", c.name, x.Checks)
		}
		ops := x.Checks[0].Operands
		if ops[0].Name != "f" || ops[1].Raw != "3" {
			t.Fatalf("%s: operands %q %q", c.name, ops[0].Name, ops[1].Raw)
		}
	}
	// A look-alike without the binding is not a check.
	x := one(t, "order_test.go", "package p\nimport (\n\t\"testing\"\n\t\"example.com/assert\"\n)\nfunc TestOrder(t *testing.T) {\n\tgot := f(1)\n\tassert.Equal(t, 3, got)\n}")
	for _, k := range x.Checks {
		if k.Kind == "equal" {
			t.Fatal("unbound assert.Equal became a check")
		}
	}
}

// require is fatal and assert is not, from the binding alone.
func TestFatalityFollowsTheBinding(t *testing.T) {
	src := "package p\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/%s\"\n)\nfunc TestFatal(t *testing.T) {\n\tgot := f(1)\n\t%s.Equal(t, 3, got)\n}"
	for pkg, fatal := range map[string]bool{"require": true, "assert": false} {
		x := one(t, "fatal_test.go", fmt.Sprintf(src, pkg, pkg))
		if len(x.Checks) != 1 || x.Checks[0].Fatal != fatal {
			t.Fatalf("%s: checks %v", pkg, x.Checks)
		}
	}
}
