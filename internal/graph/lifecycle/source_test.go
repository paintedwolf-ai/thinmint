package lifecycle

import (
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// read finds the tests of parsed source with the real resolver.
func read(t *testing.T, files map[string]string) []*Test {
	t.Helper()
	var trees []*syntax.Tree
	support := map[string][]byte{}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		surface, ok := language.ForPath(name)
		if !ok {
			support[name] = []byte(files[name])
			continue
		}
		tree, err := syntax.Parse(name, surface, []byte(files[name]))
		if err != nil {
			t.Fatal(err)
		}
		trees = append(trees, tree)
	}
	set := frameworks.Builtin()
	p := resolve.New(trees, support, set, nil)
	var out []*Test
	for _, tree := range trees {
		tests, _, err := Discover(p, set, tree)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, tests...)
	}
	return out
}

func under(tests []*Test) string {
	var out []string
	for _, x := range tests {
		name := x.Name
		for up := x.Parent; up != nil; up = up.Parent {
			name = up.Name + ">" + name
		}
		out = append(out, name+" "+state(x.Runs))
	}
	return strings.Join(out, ", ")
}

func TestGoSource(t *testing.T) {
	t.Parallel()
	const head = "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/suite\"\n)\n\n"
	const shop = "type Shop struct{ suite.Suite }\n\nfunc (s *Shop) TestA() {}\n\n"
	for name, c := range map[string]struct{ source, want string }{
		"a helper with a body": {
			"func check(t *testing.T) { t.Run(\"sub\", func(t *testing.T) {}) }\n\nfunc TestA(t *testing.T) { check(t) }\n",
			"TestA runs, TestA>sub runs",
		},
		"an interface method, which has none": {
			"type checker interface{ check(t *testing.T) }\n\nfunc use(c checker, t *testing.T) { c.check(t) }\n\nfunc TestA(t *testing.T) { use(nil, t) }\n",
			"TestA runs",
		},
		"a suite that a test runs":  {shop + "func TestShop(t *testing.T) { suite.Run(t, new(Shop)) }\n", "TestA runs, TestShop runs"},
		"a suite made in place":     {shop + "func TestShop(t *testing.T) { suite.Run(t, &Shop{}) }\n", "TestA runs, TestShop runs"},
		"a suite that nothing runs": {shop + "func TestShop(t *testing.T) { new(Shop) }\n", "TestA unknown, TestShop runs"},
	} {
		tests := read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": head + c.source})
		if got := under(tests); got != c.want {
			t.Errorf("%s: got %q", name, got)
		}
	}
}

// The rows of a framework hold in its own source too, by the full name.
func TestAFrameworkInTheTree(t *testing.T) {
	t.Parallel()
	const source = "package suite\n\nimport \"testing\"\n\ntype Suite struct{}\n\nfunc Run(t *testing.T, s any) {}\n"
	const tests = "package suite\n\nimport \"testing\"\n\ntype Shop struct{ Suite }\n\nfunc (s *Shop) TestA() {}\n\nfunc TestShop(t *testing.T) { Run(t, &Shop{}) }\n"
	for module, want := range map[string]string{
		"github.com/stretchr/testify": "TestA runs, TestShop runs",
		"example.com/testify":         "TestShop runs",
	} {
		if got := under(read(t, map[string]string{"go.mod": "module " + module + "\n", "suite/suite.go": source, "suite/suite_test.go": tests})); got != want {
			t.Errorf("%s: got %q", module, got)
		}
	}
}

// Code that finding tests cannot make sense of must not stop it.
func TestCallsWithoutACallee(t *testing.T) {
	t.Parallel()
	if tests := read(t, map[string]string{"a.cpp": "struct A { A(int); };\nint f() { A a(1); A b{2}; return int(3); }\n"}); len(tests) != 0 {
		t.Errorf("got %+v", tests)
	}
}

// A file that cannot be read is an error with its name, and never a file
// without tests.
func TestAFileThatCannotBeRead(t *testing.T) {
	t.Parallel()
	surface, _ := language.ForPath("test_a.py")
	tree, err := syntax.Parse("test_a.py", surface, []byte("def test_a():\n    check()\n"))
	if err != nil {
		t.Fatal(err)
	}
	if tests, _, err := Discover(nil, frameworks.Builtin(), tree); err == nil || !strings.Contains(err.Error(), "test_a.py") || tests != nil {
		t.Errorf("got %v, %v", tests, err)
	}
}

func TestGoExamples(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ body, want, prints string }{
		"with its output":        {"{\n\tprintln(1)\n\t// Output: 1\n}", "Example_a runs", "1"},
		"on more lines":          {"{\n\tprintln(1)\n\t// Output:\n\t// 1\n\t// 2\n}", "Example_a runs", "1\n2"},
		"in any order":           {"{\n\tprintln(1)\n\n\t// Unordered output: 1\n}", "Example_a runs", "1 any"},
		"that prints nothing":    {"{\n\tprintln(1)\n\t// Output:\n}", "Example_a runs", ""},
		"with a note beside it":  {"{\n\tprintln(1) // one\n\t// Output: 1\n}", "Example_a runs", "1"},
		"without a comment":      {"{\n\tprintln(1)\n}", "", ""},
		"with another comment":   {"{\n\tprintln(1)\n\t// prints 1\n}", "", ""},
		"and a comment after it": {"{\n\tprintln(1)\n\t// Output: 1\n\n\t// done\n}", "", ""},
		"with code after it":     {"{\n\t// Output: 1\n\tprintln(1)\n}", "Example_a unknown", ""},
	} {
		tests := read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": "package shop\n\nfunc Example_a() " + c.body + "\n"})
		prints := ""
		if len(tests) == 1 && tests[0].Prints != nil {
			if prints = tests[0].Prints.Text; tests[0].Prints.AnyOrder {
				prints += " any"
			}
		}
		if got := under(tests); got != c.want || prints != c.prints {
			t.Errorf("%s: got %q that prints %q", name, got, prints)
		}
	}
}

// Every escape that a table names exists.
func TestEscapesOfTheTables(t *testing.T) {
	t.Parallel()
	for _, table := range frameworks.Builtin().Tables() {
		for name, rows := range table.Lifecycle {
			for _, r := range rows {
				if r.Convention != nil && r.Convention.Escape != "" && escapes[r.Convention.Escape] == nil {
					t.Errorf("%s: %s names an escape that does not exist", table.Framework, name)
				}
			}
		}
	}
}
