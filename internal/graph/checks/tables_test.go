package checks

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// These tests parse real source and read it by the rows that come with thinmint.

// imported resolves a test name from the specified modules.
type imported struct {
	fake
	surface, runner string
	modules         []string // an empty one stands for the names that a runner supplies
}

func (w imported) Identity(n syntax.Node) resolve.Identity {
	switch n.Kind() {
	case syntax.Call:
		return w.Identity(n.One(syntax.PartCallee))
	case syntax.Member:
		of := w.Identity(n.One(syntax.PartObject))
		return w.Member(of, n)
	case syntax.Name:
	default:
		return resolve.Identity{}
	}
	set := frameworks.Builtin()
	for _, module := range w.modules {
		if n.Name() == "self" {
			return resolve.Identity{Outcome: resolve.External, Module: module}
		}
		id := resolve.Identity{Outcome: resolve.External, Module: module, Members: []string{n.Name()}}
		if _, ok := set.Row(w.surface, id, w.runner); ok {
			return id
		}
		if _, ok := set.AnyMatcher(w.surface, id, w.runner); ok {
			return id
		}
		if module != "" && strings.HasSuffix("."+module, "."+n.Name()) {
			return resolve.Identity{Outcome: resolve.External, Module: module}
		}
	}
	return resolve.Identity{}
}

// readsAll reads each source where the file has HERE. A runner is empty if it is
// not known.
func readsAll(t *testing.T, surface, file, runner string, names Names, cases []reading) {
	t.Helper()
	var runners []string
	if runner != "" {
		runners = []string{runner}
	}
	named := map[string]reading{}
	for _, c := range cases {
		named[c.source] = c
	}
	readsSource(t, surface, file, names, runners, named)
}

func through(surface, runner string, modules ...string) Names {
	return imported{surface: surface, runner: runner, modules: modules}
}

func TestPythonSource(t *testing.T) {
	t.Parallel()
	readsAll(t, "py", "import unittest\n\nclass TestShop(unittest.TestCase):\n    def test_price(self, x, p, f):\n        HERE\n", "", nil, []reading{
		{"assert x", "truthy(x)"},
		{"assert x == 3, 'm'", "truthy(operator message:m)"},
		{"self.assertEqual(x, 3)", "equal(x expected:3)"},
		{"self.assertEqual(second=3, first=x)", "equal(x expected:3)"},
		{"self.assertIn(3, x)", "contains(x expected:3)"},
		{"self.assertCountEqual(x, [3])", "equal ignores_order(x expected:collection)"},
		{"self.assertSequenceEqual(x, 3, 'm', list)", "equal loose(x expected:3 message:m)?"},
		{"self.assertAlmostEqual(x, 3)", "equal close(x expected:3 tolerance:7)"},
		{"self.assertAlmostEqual(x, 3, delta=1)", "equal close(x expected:3 tolerance:1)"},
		{"self.assertAlmostEqual(x, 3, delta=0)", "equal close(x expected:3 tolerance:0)"},
		{"self.assertAlmostEqual(x, 3, delta=None)", "equal close(x expected:3 tolerance:7)"},
		{"self.assertAlmostEqual(x, 3, delta=p)", "equal close(x expected:3)?"},
		{"self.assertNotAlmostEqual(x, 3)", "not equal close(x expected:3 tolerance:7)"},
		{"self.assertNotRegex(x, 'a')", "not pattern(x expected:a)"},
		{"self.assertRaises(ValueError, f, 1)", "must_fail(f applied:1 failure:ValueError)"},
		{"self.assertIsNone(x)", "absent(x)"},
		{"self.assertIsNotNone(x)", "present(x)"},
		{"self.assertNotEqual(x, 3)", "not_equal(x expected:3)"},
		{"self.assertLess(x, 3)", "lt(x bound:3)"},
		{"self.assertLessEqual(x, 3)", "le(x bound:3)"},
		{"self.assertGreater(x, 3)", "gt(x bound:3)"},
		{"self.assertGreaterEqual(x, 3)", "ge(x bound:3)"},
		{"self.assertGreater(3, x)", "gt(3 bound:x)"},
		{"self.assertNotIn(3, x)", "excludes(x expected:3)"},
		{"self.assertListEqual(x, [3])", "equal(x expected:collection)"},
		{"self.assertTupleEqual(x, (3,))", "equal(x expected:collection)"},
		{"self.assertSetEqual(x, {3})", "equal(x expected:collection)"},
		{"self.assertDictEqual(x, {'a': 3})", "equal(x expected:collection)"},
		{"self.assertMultiLineEqual(x, 'a')", "equal(x expected:a)"},
		{"self.assertIsInstance(x, int)", "type(x expected:int)"},
		{"self.assertNotIsInstance(x, int)", "not type(x expected:int)"},
		{"self.assertRegex(x, 'a')", "pattern(x expected:a)"},
		{"self.assertStartsWith(x, 'a')", "prefix(x expected:a)"},
		{"self.assertNotStartsWith(x, 'a')", "not prefix(x expected:a)"},
		{"self.assertEndsWith(x, 'a')", "suffix(x expected:a)"},
		{"self.assertNotEndsWith(x, 'a')", "not suffix(x expected:a)"},
		{"self.assertRaisesRegex(ValueError, 'a+', f, 1)", "pattern must_fail(f applied:1 failure:ValueError expected:a+)"},
		{"self.assertIsSubclass(x, p)", "(x expected:p)?"},
		{"self.assertHasAttr(x, 'a')", "(x expected:a)?"},
		{"self.assertShop(x)", "nothing"},
	})
	readsAll(t, "py", "import unittest\n\nclass TestShop(unittest.TestCase):\n    def test_price(self, f):\n        with HERE:\n            f()\n", "", nil, []reading{
		{"self.assertRaises(ValueError)", "must_fail(block failure:ValueError)"},
		{"self.assertWarns(UserWarning)", "must_have(block expected:UserWarning)"},
		{"self.assertWarnsRegex(UserWarning, 'a')", "must_have(block expected:UserWarning)?"},
		{"self.assertNoLogs('shop')", "(block called)?"},
	})
	readsAll(t, "py", "from unittest import IsolatedAsyncioTestCase as Case\n\nclass TestShop(Case):\n    async def test_price(self, x):\n        HERE\n", "", nil, []reading{
		{"self.assertTrue(x)", "truthy(x)"},
	})
	readsAll(t, "py", "class TestShop:\n    def test_price(self, x):\n        HERE\n", "", nil, []reading{
		{"self.assertTrue(x)", "nothing"},
	})
}

const rustTest = "#[test]\nfn price() {\n    HERE;\n}\n"

func TestRustSource(t *testing.T) {
	t.Parallel()
	readsAll(t, "rs", rustTest, "", through("rs", "", "std"), []reading{
		{"assert_eq!(x, 3)", "equal(x expected:3)"},
		{"debug_assert_ne!(x, 3)", "not_equal(x expected:3)"},
		{`assert!(x, "{}", y)`, "truthy(x item:{} item:y)"},
		{"assert!(x == 3)", "truthy(operator)"},
		{"assert_eq!(x)", "equal(x)?"},
	})
	readsAll(t, "rs", rustTest, "", through("rs", "", "pretty_assertions"), []reading{{"assert_str_eq!(x, y)", "equal(x expected:y)"}})
	readsAll(t, "rs", rustTest, "", through("rs", "", "assert_matches"), []reading{{"assert_matches!(x, Some(3))", "variant(x expected:call)"}})
	readsAll(t, "rs", rustTest, "", through("rs", "", "mine"), []reading{{"assert_eq!(x, 3)", "nothing"}})
}

// TestReturned reads what the call itself gives.
func TestReturned(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ surface, file, source, module, want string }{
		{"rs", rustTest, "matches!(x, Some(3))", "std", "passed"},
	} {
		s := st.Surface(t, c.surface)
		tree, err := syntax.Parse("x"+s.Extensions[0], s, []byte(strings.Replace(c.file, "HERE", c.source, 1)))
		if err != nil {
			t.Fatal(err)
		}
		e, ok := Read(Context{Program: through(c.surface, "", c.module), Set: frameworks.Builtin()}, expressionAt(tree.Root(), strings.Index(c.file, "HERE")))
		if !ok || e.Value.Is != c.want {
			t.Errorf("%s: got %+v", c.source, e.Value)
		}
	}
}
