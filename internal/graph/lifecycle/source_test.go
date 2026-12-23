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
	tests, _, err := discoverIn(t, frameworks.Builtin(), "", files)
	if err != nil {
		t.Fatal(err)
	}
	return tests
}

// discoverIn reads one of some files, or all of them, by the rows of a set.
func discoverIn(t *testing.T, set *frameworks.Set, only string, files map[string]string) (out []*Test, open []Unclassified, err error) {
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
	p := resolve.New(trees, support, set, nil)
	for _, tree := range trees {
		if only != "" && tree.Path() != only {
			continue
		}
		tests, more, err := Discover(p, set, support, tree)
		if err != nil {
			return nil, nil, err
		}
		out, open = append(out, tests...), append(open, more...)
	}
	return out, open, nil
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
	if tests, _, err := Discover(nil, frameworks.Builtin(), nil, tree); err == nil || !strings.Contains(err.Error(), "test_a.py") || tests != nil {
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

func TestPytestMarks(t *testing.T) {
	t.Parallel()
	const marked = "import pytest\n\n@pytest.mark.slow\ndef test_a():\n    pass\n"
	const assumed = "no installed plugin acts on this mark"
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"nothing reads it":            {nil, "test_a runs"},
		"conftest declares it only":   {map[string]string{"conftest.py": "def pytest_configure(config):\n    config.addinivalue_line('markers', 'slow: x')\n"}, "test_a runs"},
		"conftest reads it":           {map[string]string{"conftest.py": "def f(item):\n    return item.get_closest_marker('slow')\n"}, "test_a unknown"},
		"conftest looks it up":        {map[string]string{"conftest.py": "def f(item):\n    return 'slow' in item.keywords\n"}, "test_a unknown"},
		"conftest reads another":      {map[string]string{"conftest.py": "def f(item):\n    return item.get_closest_marker('net')\n"}, "test_a runs"},
		"conftest reads any":          {map[string]string{"conftest.py": "def f(item, name):\n    return item.get_closest_marker(name)\n"}, "test_a unknown"},
		"a plugin module reads it":    {map[string]string{"tools/marks.py": "def pytest_runtest_setup(item):\n    if item.get_closest_marker('slow'):\n        skip()\n"}, "test_a unknown"},
		"a module reads another":      {map[string]string{"tools/marks.py": "def pytest_runtest_setup(item):\n    if item.get_closest_marker('net'):\n        skip()\n"}, "test_a runs"},
		"a module reads any":          {map[string]string{"tools/marks.py": "def pytest_runtest_setup(item):\n    if item.get_closest_marker(NAME):\n        skip()\n"}, "test_a unknown"},
		"another directory reads it":  {map[string]string{"other/conftest.py": "def f(item):\n    return item.get_closest_marker('slow')\n"}, "test_a runs"},
		"the options select it":       {map[string]string{"pytest.ini": "[pytest]\naddopts = -q -m \"not slow\"\n"}, "test_a unknown"},
		"options as a list":           {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\naddopts = [\"-m\", \"not slow\"]\n"}, "test_a unknown"},
		"the options select another":  {map[string]string{"pytest.ini": "[pytest]\naddopts = -m 'not net'\n"}, "test_a runs"},
		"options that cannot be read": {map[string]string{"tox.ini": "[testenv]\ncommands = pytest -m {env:MARKS}\n"}, "test_a unknown"},
		"a module that python runs":   {map[string]string{"tox.ini": "[testenv]\ncommands = python -m pytest {posargs}\n"}, "test_a runs"},
	} {
		files := map[string]string{"tests/test_a.py": marked}
		maps.Copy(files, c.files)
		tests := read(t, files)
		if got := under(tests); got != c.want {
			t.Errorf("%s: got %q, gaps %q", name, got, gaps(tests[0]))
		}
		if a := tests[0].Assumed; len(a) != 1 || a[0].Reason != assumed || a[0].Name != "slow" {
			t.Errorf("%s: got %+v", name, a)
		}
	}
}

func TestUsefixtures(t *testing.T) {
	t.Parallel()
	const db = "import pytest\n\n@pytest.fixture\ndef db():\n    connect()\n    yield\n    close()\n\n"
	const reason = "which providers the test asks for is not known"
	for name, c := range map[string]struct {
		source, gaps  string
		before, after int
	}{
		"on the test":            {"@pytest.mark.usefixtures('db')\ndef test_a():\n    pass\n", "", 1, 1},
		"on the class":           {"@pytest.mark.usefixtures('db')\nclass TestA:\n    def test_a(self):\n        pass\n", "", 1, 1},
		"on the file":            {"pytestmark = pytest.mark.usefixtures('db')\n\ndef test_a():\n    pass\n", "", 1, 1},
		"not asked for":          {"def test_a():\n    pass\n", "", 0, 0},
		"also as a parameter":    {"@pytest.mark.usefixtures('db')\ndef test_a(db):\n    pass\n", "", 0, 0},
		"twice":                  {"@pytest.mark.usefixtures('db', 'db')\ndef test_a():\n    pass\n", "", 1, 1},
		"one of pytest's own":    {"@pytest.mark.usefixtures('tmp_path')\ndef test_a():\n    pass\n", "", 0, 0},
		"a name that is unknown": {"@pytest.mark.usefixtures(pick())\ndef test_a():\n    pass\n", reason, 0, 0},
		"a name that is missing": {"@pytest.mark.usefixtures('net')\ndef test_a():\n    pass\n", unsupplied, 0, 0},
	} {
		tests := read(t, map[string]string{"test_a.py": db + c.source})
		if len(tests) != 1 {
			t.Errorf("%s: got %q", name, under(tests))
			continue
		}
		if got := tests[0]; !got.Runs.Runs || gaps(got) != c.gaps || len(got.Before) != c.before || len(got.After) != c.after {
			t.Errorf("%s: got %d before and %d after, gaps %q, %+v", name, len(got.Before), len(got.After), gaps(got), got.Runs)
		}
	}
}

// What a hook registers through the object of the test is part of that hook, and
// says nothing by itself about the other tests of the class.
func TestACleanupInAHook(t *testing.T) {
	t.Parallel()
	const head = "import unittest\n\nclass TestA(unittest.TestCase):\n"
	const test = "    def test_a(self):\n        pass\n"
	for name, source := range map[string]string{
		"in setUp":     "    def setUp(self):\n        self.addCleanup(close)\n\n" + test,
		"in a helper":  "    def setUp(self):\n        pass\n\n    def help(self):\n        self.addCleanup(close)\n\n" + test,
		"in no method": "    def setUp(self):\n        pass\n\n" + test,
	} {
		tests := read(t, map[string]string{"test_a.py": head + source})
		if len(tests) != 1 || len(tests[0].Gaps) > 0 || len(tests[0].Before) != 1 || len(tests[0].After) != 0 {
			t.Errorf("%s: got %q, gaps %q", name, under(tests), gaps(tests[0]))
		}
	}
}
