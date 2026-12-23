package lifecycle

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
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
	scan, trees := scanOf(t, set, files)
	for _, tree := range trees {
		if only != "" && tree.Path() != only {
			continue
		}
		tests, more, err := scan.Discover(tree)
		if err != nil {
			return nil, nil, err
		}
		out, open = append(out, tests...), append(open, more...)
	}
	return out, open, nil
}

// scanOf parses files and prepares a scan of them with the real resolver.
func scanOf(t *testing.T, set *frameworks.Set, files map[string]string) (*Scan, []*syntax.Tree) {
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
	return New(resolve.New(trees, support, set, nil), set, support), trees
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
func TestNamesFromTheRoot(t *testing.T) {
	t.Parallel()
	for name, source := range map[string]string{
		"a.rb": "module Shop\n  Json = ::MultiJSON\n  ::Kernel.puts 'a'\nend\n",
		"a.rs": "fn f() { ::std::process::id(); let a = ::core::f64::MAX; }\n",
	} {
		if tests := read(t, map[string]string{name: source}); len(tests) != 0 {
			t.Errorf("%s: got %q", name, under(tests))
		}
	}
}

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
	if tests, _, err := New(nil, frameworks.Builtin(), nil).Discover(tree); err == nil || !strings.Contains(err.Error(), "test_a.py") || tests != nil {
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
		"nothing reads it":               {nil, "test_a runs"},
		"conftest reads it":              {map[string]string{"conftest.py": "def f(item):\n    return item.get_closest_marker('slow')\n"}, "test_a unknown"},
		"conftest looks it up":           {map[string]string{"conftest.py": "def f(item):\n    return 'slow' in item.keywords\n"}, "test_a unknown"},
		"conftest reads another":         {map[string]string{"conftest.py": "def f(item):\n    return item.get_closest_marker('net')\n"}, "test_a runs"},
		"conftest reads any":             {map[string]string{"conftest.py": "def f(item, name):\n    return item.get_closest_marker(name)\n"}, "test_a unknown"},
		"a plugin module reads it":       {map[string]string{"tools/marks.py": "def pytest_runtest_setup(item):\n    if item.get_closest_marker('slow'):\n        skip()\n"}, "test_a unknown"},
		"a module reads another":         {map[string]string{"tools/marks.py": "def pytest_runtest_setup(item):\n    if item.get_closest_marker('net'):\n        skip()\n"}, "test_a runs"},
		"a module reads any":             {map[string]string{"tools/marks.py": "def pytest_runtest_setup(item):\n    if item.get_closest_marker(NAME):\n        skip()\n"}, "test_a unknown"},
		"another directory reads it":     {map[string]string{"other/conftest.py": "def f(item):\n    return item.get_closest_marker('slow')\n"}, "test_a unknown"},
		"production has the name":        {map[string]string{"shop.py": "def words(query):\n    return query.keywords\n\ndef both(query):\n    return words(query)\n"}, "test_a runs"},
		"a type of its own":              {map[string]string{"conftest.py": "class Query:\n    keywords = ()\n\ndef f(query: Query):\n    return query.keywords\n"}, "test_a runs"},
		"a type of the runner":           {map[string]string{"shop.py": "import pytest\n\ndef words(query: pytest.Item):\n    return query.keywords\n"}, "test_a unknown"},
		"a type that extends it":         {map[string]string{"shop.py": "import pytest\n\nclass Query(pytest.Item):\n    pass\n\ndef words(query: Query):\n    return query.keywords\n"}, "test_a unknown"},
		"a hook hands it on":             {map[string]string{"shop.py": "def words(query):\n    return query.keywords\n\ndef both(query):\n    return words(query)\n", "conftest.py": "from shop import both\n\ndef pytest_runtest_setup(item):\n    both(item)\n"}, "test_a unknown"},
		"a hook makes an object":         {map[string]string{"shop.py": "class Words:\n    def __init__(self, item):\n        self.item = item\n\n    def all(self):\n        return self.item.keywords\n", "conftest.py": "from shop import Words\n\ndef pytest_runtest_setup(item):\n    Words(item).all()\n"}, "test_a unknown"},
		"a hook hands it in an object":   {map[string]string{"shop.py": "def words(query):\n    return query.item.keywords\n", "conftest.py": "from shop import words\n\nclass Query:\n    def __init__(self, item):\n        self.item = item\n\ndef pytest_runtest_setup(item):\n    words(Query(item))\n"}, "test_a unknown"},
		"a hook keeps it in an object":   {map[string]string{"state.py": "current = None\n", "shop.py": "import state\n\ndef words():\n    return state.current.keywords\n", "conftest.py": "import state\n\ndef pytest_runtest_setup(item):\n    state.current = item\n"}, "test_a unknown"},
		"a hook keeps it in a variable":  {map[string]string{"shop.py": "current = None\n\ndef pytest_runtest_setup(item):\n    global current\n    current = item\n", "words.py": "from shop import current\n\ndef words():\n    return current.keywords\n"}, "test_a unknown"},
		"a hook keeps it in a map":       {map[string]string{"shop.py": "SEEN = {}\n\ndef words(name):\n    return SEEN[name].keywords\n", "conftest.py": "from shop import SEEN\n\ndef pytest_runtest_setup(item):\n    SEEN['last'] = item\n"}, "test_a unknown"},
		"a hook adds it to a list":       {map[string]string{"shop.py": "SEEN = []\n\ndef words():\n    for one in SEEN:\n        print(one.keywords)\n", "conftest.py": "from shop import SEEN\n\ndef pytest_runtest_setup(item):\n    SEEN.append(item)\n"}, "test_a unknown"},
		"a function gives what is kept":  {map[string]string{"shop.py": "SEEN = []\n\ndef last():\n    return SEEN[-1]\n\ndef words():\n    one = last()\n    return one.keywords\n", "conftest.py": "from shop import SEEN\n\ndef pytest_runtest_setup(item):\n    SEEN.append(item)\n"}, "test_a unknown"},
		"a hook sets a member by a name": {map[string]string{"shop.py": "import state\n\ndef words():\n    return state.current.keywords\n", "state.py": "", "conftest.py": "import state\n\ndef pytest_runtest_setup(item):\n    setattr(state, 'current', item)\n"}, "test_a unknown"},
		"a hook sets some member":        {map[string]string{"shop.py": "from state import current\n\ndef words():\n    return current.keywords\n", "state.py": "", "conftest.py": "import state\n\ndef pytest_runtest_setup(item):\n    setattr(state, name(), item)\n"}, "test_a unknown"},
		"a hook sets it to a constant":   {map[string]string{"shop.py": "from state import current\n\ndef words():\n    return current.keywords\n", "state.py": "", "conftest.py": "import state\n\ndef pytest_runtest_setup(item):\n    setattr(state, name(), 5)\n"}, "test_a runs"},
		"production sets some member":    {map[string]string{"shop.py": "import state\n\ndef put(name, query):\n    setattr(state, name, query)\n\ndef words():\n    return state.current.keywords\n", "state.py": ""}, "test_a runs"},
		"a hook keeps something else":    {map[string]string{"shop.py": "current = None\n\ndef words(query):\n    return current.keywords\n", "conftest.py": "import shop\n\ndef pytest_runtest_setup(item):\n    shop.current = 'all'\n    shop.other = item\n"}, "test_a runs"},
		"production keeps its own":       {map[string]string{"shop.py": "SEEN = []\n\ndef add(query):\n    SEEN.append(query)\n\ndef words():\n    return SEEN[0].keywords\n"}, "test_a runs"},
		"a hook hands on another":        {map[string]string{"shop.py": "def words(query):\n    return query.keywords\n", "conftest.py": "from shop import words\n\ndef pytest_runtest_setup(item):\n    words('all')\n"}, "test_a runs"},
		"a test hands on its own":        {map[string]string{"shop.py": "def words(query):\n    return 'slow' in query.keywords\n", "tests/test_b.py": "from shop import words\n\ndef test_b(request):\n    words(request.node)\n"}, "test_a unknown, test_b runs"},
		"a test hands on a value":        {map[string]string{"shop.py": "def words(query):\n    return query.keywords\n", "tests/test_b.py": "from shop import words\n\ndef test_b(tmp_path):\n    words(tmp_path)\n"}, "test_a runs, test_b runs"},
		"the options select it":          {map[string]string{"pytest.ini": "[pytest]\naddopts = -q -m \"not slow\"\n"}, "test_a unknown"},
		"options as a list":              {map[string]string{"pyproject.toml": "[tool.pytest.ini_options]\naddopts = [\"-m\", \"not slow\"]\n"}, "test_a unknown"},
		"the options select another":     {map[string]string{"pytest.ini": "[pytest]\naddopts = -m 'not net'\n"}, "test_a runs"},
		"options that cannot be read":    {map[string]string{"tox.ini": "[testenv]\ncommands = pytest -m {env:MARKS}\n"}, "test_a unknown"},
		"a module that python runs":      {map[string]string{"tox.ini": "[testenv]\ncommands = python -m pytest {posargs}\n"}, "test_a runs"},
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

// Hypothesis runs a test with values that nobody knows. What it does not fill is
// supplied as before.
func TestATestUnderHypothesis(t *testing.T) {
	t.Parallel()
	const head = "import unittest\n\nimport pytest\nfrom hypothesis import Phase, example, given, reproduce_failure, settings, strategies as st\n\nQUICK = settings(max_examples=5)\nEXPLICIT = settings(phases=[Phase.explicit])\n\n"
	const open = "the rows of the test are not known"
	const unsure = "whether a mark keeps the test from running is not known"
	for name, c := range map[string]struct{ source, want, inputs, gap string }{
		"one value":            {"@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"every value":          {"@given(st.integers(), st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "x y", ""},
		"by name":              {"@given(y=st.integers(), x=st.text())\ndef test_a(x, y):\n    pass\n", "test_a runs", "y x", ""},
		"a fixture by name":    {"@given(x=st.integers())\ndef test_a(tmp_path, x):\n    pass\n", "test_a runs", "x tmp_path=pathlib.Path", ""},
		"nothing supplies":     {"@given(x=st.integers())\ndef test_a(other, x):\n    pass\n", "test_a runs", "x other", unsupplied},
		"from the right":       {"@given(st.integers())\ndef test_a(tmp_path, x):\n    pass\n", "test_a runs", "", open},
		"another parameter":    {"@given(z=st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "", open},
		"a default":            {"@given(st.integers())\ndef test_a(x=1):\n    pass\n", "test_a runs", "", open},
		"any number":           {"@given(st.integers())\ndef test_a(*x):\n    pass\n", "test_a runs", "", open},
		"strategies in a map":  {"@given(**{'x': st.integers()})\ndef test_a(x):\n    pass\n", "test_a runs", "", open},
		"no strategies":        {"@given()\ndef test_a(x):\n    pass\n", "test_a runs", "", open},
		"a method":             {"class TestA:\n    @given(st.integers())\n    def test_a(self, x):\n        pass\n", "TestA/test_a runs", "x", ""},
		"a method of unittest": {"class A(unittest.TestCase):\n    @given(st.integers())\n    def test_a(self, x):\n        pass\n", "A/test_a runs", "x", ""},
		"a class":              {"@given(st.integers())\nclass TestA:\n    def test_a(self, x):\n        pass\n", "TestA/test_a runs", "", open},
		"beside rows":          {"@pytest.mark.parametrize('y', [1])\n@given(x=st.integers())\ndef test_a(x, y):\n    pass\n", "test_a runs", "x", ""},
		"an example":           {"@example(3)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"an example to fail":   {"@example(3).xfail()\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", "what an annotation does to the test is not known"},
		"settings":             {"@settings(max_examples=5)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"settings by a name":   {"@QUICK\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a runs", "x", ""},
		"phases":               {"@settings(phases=[Phase.explicit])\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure},
		"phases by a name":     {"@EXPLICIT\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure},
		"from other settings":  {"@settings(EXPLICIT, max_examples=5)\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", unsure},
		"a stored failure":     {"@reproduce_failure('6', b'')\n@given(st.integers())\ndef test_a(x):\n    pass\n", "test_a unknown", "x", "what an annotation does to the test is not known"},
	} {
		tests := read(t, map[string]string{"test_a.py": head + c.source})
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q", name, got)
			continue
		}
		var inputs []string
		for _, in := range tests[0].Inputs {
			if in.Provided != "" {
				in.Name += "=" + in.Provided
			}
			inputs = append(inputs, in.Name)
		}
		got := gaps(tests[0])
		if strings.Join(inputs, " ") != c.inputs && c.gap != open || !strings.HasPrefix(got, c.gap) || c.gap == "" && got != "" {
			t.Errorf("%s: inputs %q, gaps %q", name, inputs, got)
		}
	}
}

// The fixtures of pytest-mock differ in how long they live. One of the project with
// the same name goes before them.
func TestTheFixturesOfPytestMock(t *testing.T) {
	t.Parallel()
	const own = "import pytest\n\n@pytest.fixture\ndef mocker():\n    return 3\n\n"
	for name, c := range map[string]struct {
		source, provided string
		shared           bool
	}{
		"for a test":         {"def test_a(mocker):\n    pass\n", "pytest_mock.MockerFixture", false},
		"for a class":        {"def test_a(class_mocker):\n    pass\n", "pytest_mock.MockerFixture", true},
		"for the run":        {"def test_a(session_mocker):\n    pass\n", "pytest_mock.MockerFixture", true},
		"one of the project": {own + "def test_a(mocker):\n    pass\n", "", false},
	} {
		tests := read(t, map[string]string{"test_a.py": c.source})
		if len(tests) != 1 || len(tests[0].Inputs) != 1 {
			t.Errorf("%s: got %q", name, under(tests))
			continue
		}
		if in := tests[0].Inputs[0]; in.Provided != c.provided || in.Shared != c.shared || len(tests[0].Gaps) > 0 {
			t.Errorf("%s: got %q, shared %v, gaps %q", name, in.Provided, in.Shared, gaps(tests[0]))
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

// A class of the project used as a mark: in Python its code can do anything to
// the test, and one that extends a mark that registers tests registers one too.
func TestAMarkThatIsAClassOfTheProject(t *testing.T) {
	t.Parallel()
	set := chainTables(t, sharedName[:strings.Index(sharedName, "  test:")]+"  fact: {registers: test, by: annotation}\n  Mark: {registers: suite, by: base}\n")
	for source, want := range map[string]string{
		"class Own(plugin.fact):\n    pass\n\n@Own\ndef adds():\n    pass\n":         "adds unknown",
		"class Own(plugin.other):\n    pass\n\n@Own\ndef adds():\n    pass\n":        "",
		"class Own:\n    pass\n\n@plugin.fact\n@Own\ndef adds():\n    pass\n":        "adds unknown",
		"class Own:\n    pass\n\n@plugin.fact\ndef adds():\n    pass\n":              "adds runs",
		"class Own(plugin.fact):\n    pass\n\n@plugin.fact\ndef adds():\n    pass\n": "adds runs",
	} {
		tests, _, err := discoverIn(t, set, "", map[string]string{"a.py": "import plugin\n\n" + source})
		if got := summary(tests); err != nil || got != want {
			t.Errorf("%s: got %q, %v", source, got, err)
		}
	}
}

// A call whose name does not resolve may register a test, so it is listed.
func TestACallThatMayRegister(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		source string
		open   int
	}{
		"a bare name":              {"describe 'a' do\n  it 'b' do\n  end\nend\n", 2},
		"a member with a block":    {"RSpec.describe 'a' do\nend\n", 1},
		"a member without a block": {"shop.describe 'a'\n", 0},
		"another name":             {"shelve 'a' do\nend\n", 0},
	} {
		tree, err := syntax.Parse("a_spec.rb", st.Surface(t, "rb"), []byte(c.source))
		if err != nil {
			t.Fatal(err)
		}
		tests, open := discover(&nameless{double{trees: map[string]*syntax.Tree{}}}, frameworks.Builtin(), nil, tree)
		if len(tests) != 0 || len(open) != c.open {
			t.Errorf("%s: got %q and %d that may be tests", name, summary(tests), len(open))
		}
	}
}

// nameless is a resolver that knows no name.
type nameless struct{ double }

func (*nameless) Identity(syntax.Node) resolve.Identity { return resolve.Identity{} }

// A row that asks for a public method takes one that the language makes public
// without a word, and passes over any other.
func TestAMethodThatMustBePublic(t *testing.T) {
	t.Parallel()
	set := chainTables(t, "framework: two\nsurfaces: [java, php]\nbind: [{ambient: true}]\nnames:\n  Shown: {registers: test, by: annotation, modifiers: [public]}\n")
	for name, c := range map[string]struct{ file, source, want string }{
		"written":      {"a.java", "class A { @Shown public void adds() {} }", "A/adds runs"},
		"not written":  {"b.java", "class A { @Shown void adds() {} }", ""},
		"by default":   {"a.php", "<?php class A { #[Shown] function adds() {} }", "A/adds runs"},
		"another word": {"b.php", "<?php class A { #[Shown] protected function adds() {} }", ""},
	} {
		surface, _ := language.ForPath(c.file)
		tree, err := syntax.Parse(c.file, surface, []byte(c.source))
		if err != nil {
			t.Fatal(err)
		}
		tests, _ := discover(&double{ambient: []string{"Shown"}, trees: map[string]*syntax.Tree{c.file: tree}}, set, nil, tree)
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// An argument of a registration that no row explains can choose the test, so
// what is said of the test rests on an assumption.
func TestArgumentsThatNoRowExplains(t *testing.T) {
	t.Parallel()
	for source, want := range map[string]string{
		"it('a') { x }":                                     "a runs:",
		"it('a', :slow) { x }":                              "a runs: slow",
		"it('a', :skip) { x }":                              "a never:",
		"it('a', skip: false) { x }":                        "a runs:",
		"it('a', skip: nil) { x }":                          "a runs:",
		"it('a', skip: why) { x }":                          "a unknown:",
		"it('a', type: :model, skip: true) { x }":           "a never: type",
		"describe('S', 'b') { it('a') { x } }":              "S b/a runs:",
		"describe('S', :slow) { it('a') { x } }":            "S/a runs: slow",
		"describe('S', :slow) { it('a', net: true) { x } }": "S/a runs: net slow",
		"it(\"a\", () => { x })":                            "a runs:",
		"it(\"a\", {skip: true}, () => { x })":              "a never:",
		"it(\"a\", {tags: [\"slow\"]}, () => { x })":        "a runs: tags",
		"it(\"a\", {skip: true, tags: [1]}, () => { x })":   "a never: tags",
	} {
		file, surface := "a_spec.rb", "rb"
		d := &double{ambient: []string{"it", "describe"}}
		if strings.Contains(source, "=>") {
			file, surface, source = "a.test.ts", "ts", "v."+source
			d = &double{imports: map[string]string{"v": "vitest"}}
		}
		tree, err := syntax.Parse(file, st.Surface(t, surface), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		d.trees = map[string]*syntax.Tree{file: tree}
		tests, _ := discover(d, frameworks.Builtin(), nil, tree)
		if len(tests) != 1 {
			t.Errorf("%s: got %q", source, summary(tests))
			continue
		}
		var names []string
		for _, a := range tests[0].Assumed {
			names = append(names, a.Name)
		}
		slices.Sort(names)
		if got := strings.TrimSpace(summary(tests) + ": " + strings.Join(names, " ")); got != want {
			t.Errorf("%s: got %q, want %q", source, got, want)
		}
	}
}

// An expected failure always has a row. What an argument says of the failure and
// no row reads is a gap, so the failure is not taken for any failure.
func TestExpectedFailures(t *testing.T) {
	t.Parallel()
	const reason = "what an argument says of the expected failure is not known"
	for name, c := range map[string]struct {
		file, source string
		gaps         int
	}{
		"xfail":              {"test_a.py", "import pytest\n\n@pytest.mark.xfail(strict=True)\ndef test_a():\n    f()\n", 0},
		"xfail with a type":  {"test_a.py", "import pytest\n\n@pytest.mark.xfail(strict=True, raises=KeyError)\ndef test_a():\n    f()\n", 1},
		"expectedFailure":    {"test_a.py", "import unittest\n\nclass A(unittest.TestCase):\n    @unittest.expectedFailure\n    def test_a(self):\n        f()\n", 0},
		"another annotation": {"test_a.py", "import pytest\n\n@pytest.mark.skipif(x, reason='y')\ndef test_a():\n    f()\n", -1},
	} {
		tests := read(t, map[string]string{c.file: c.source})
		if len(tests) != 1 {
			t.Fatalf("%s: got %q", name, under(tests))
		}
		steps := tests[0].Expects
		if c.gaps < 0 {
			if len(steps) != 0 {
				t.Errorf("%s: expects %+v", name, steps)
			}
			continue
		}
		if len(steps) != 1 || steps[0].Row == nil || steps[0].Row.Use != "must_fail" || steps[0].Row.Kind != steps[0].Kind {
			t.Errorf("%s: got %+v", name, steps)
			continue
		}
		if got := steps[0].Gaps; len(got) != c.gaps || c.gaps > 0 && got[0].Reason != reason {
			t.Errorf("%s: got gaps %+v", name, got)
		}
	}
}

// What keeps every test of a class or file from running.
func TestFlagsAndSkipsOfAScope(t *testing.T) {
	t.Parallel()
	const head = "import pytest\nimport unittest\n\n"
	const test = "    def test_a(self):\n        pass\n"
	for name, c := range map[string]struct{ source, want string }{
		"a class that is off":             {"class TestA:\n    __test__ = False\n" + test, "TestA/test_a never"},
		"a class that is on":              {"class TestA:\n    __test__ = True\n" + test, "TestA/test_a runs"},
		"a class with another value":      {"class TestA:\n    __test__ = ON\n" + test, "TestA/test_a when"},
		"off in the base":                 {"class Base:\n    __test__ = False\n\nclass TestA(Base):\n" + test, "TestA/test_a never"},
		"on again in the class":           {"class Base:\n    __test__ = False\n\nclass TestA(Base):\n    __test__ = True\n" + test, "TestA/test_a runs"},
		"off for pytest only":             {"class TestA(unittest.TestCase):\n    __test__ = False\n" + test, "TestA/test_a unknown"},
		"another field":                   {"class TestA:\n    __tests__ = False\n" + test, "TestA/test_a runs"},
		"the file is off":                 {"__test__ = False\n\ndef test_a():\n    pass\n", "test_a unknown"},
		"the file skips":                  {"pytest.skip('x', allow_module_level=True)\n\ndef test_a():\n    pass\n", "test_a never"},
		"the file raises a skip":          {"raise unittest.SkipTest('x')\n\ndef test_a():\n    pass\n", "test_a never"},
		"the file skips on a condition":   {"if x:\n    pytest.skip('x', allow_module_level=True)\n\ndef test_a():\n    pass\n", "test_a when"},
		"the file skips without a module": {"np = pytest.importorskip('numpy')\n\ndef test_a():\n    pass\n", "test_a unknown"},
		"the file calls another function": {"pytest.fail('x')\n\ndef test_a():\n    pass\n", "test_a runs"},
		"another function skips":          {"def g():\n    pytest.skip('x')\n\ndef test_a():\n    pass\n", "test_a runs"},
	} {
		tests := read(t, map[string]string{"test_a.py": head + c.source})
		if got := summary(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// A method or function that replaces the tests, or is one only at times.
func TestWhatOnlyMayBeATest(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ source, want string }{
		"runTest":        {"class A(unittest.TestCase):\n    def runTest(self):\n        pass\n", "A/runTest unknown"},
		"run_test":       {"class A(unittest.TestCase):\n    def run_test(self):\n        pass\n", ""},
		"load_tests":     {"def load_tests(loader, tests, pattern):\n    return tests\n", "load_tests unknown"},
		"another loader": {"def load_all(loader, tests, pattern):\n    return tests\n", ""},
	} {
		if got := summary(read(t, map[string]string{"a.py": "import unittest\n\n" + c.source})); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

func TestSettings(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		file, source string
		want         []Setting
	}{
		"other files":     {"pytest.ini", "[pytest]\npython_files = check_*.py\n", []Setting{{"pytest.ini", "python_files"}}},
		"as TOML, two":    {"pyproject.toml", "[tool.pytest.ini_options]\npython_classes = [\"Check\"]\npython_functions=[\"check\"]\n", []Setting{{"pyproject.toml", "python_classes"}, {"pyproject.toml", "python_functions"}}},
		"another option":  {"pytest.ini", "[pytest]\ntestpaths = tests\n", nil},
		"in a comment":    {"pytest.ini", "[pytest]\n# python_files = check_*.py\n", nil},
		"in another file": {"notes.ini", "[pytest]\npython_files = check_*.py\n", nil},
	} {
		scan, _ := scanOf(t, frameworks.Builtin(), map[string]string{c.file: c.source, "a.py": "x = 1\n"})
		if got := scan.Settings(); !slices.Equal(got, c.want) {
			t.Errorf("%s: got %v", name, got)
		}
	}
}

// The double that a patch passes is another one if it replaces an async function.
func TestWhatAPatchPasses(t *testing.T) {
	t.Parallel()
	const shop = "async def fetch():\n    pass\n\ndef price():\n    pass\n"
	const mock = "unittest.mock.MagicMock"
	for name, c := range map[string]struct {
		mark, provided string
		assumed, gap   bool
	}{
		"a function":                   {"mock.patch('shop.price')", mock, false, false},
		"an async function":            {"mock.patch('shop.fetch')", "", false, true},
		"an async function, by object": {"mock.patch.object(shop, 'fetch')", "", false, true},
		"a function, by object":        {"mock.patch.object(shop, 'price')", mock, false, false},
		"something outside":            {"mock.patch('requests.get')", mock, true, false},
		"outside, and it says which":   {"mock.patch('requests.get', new_callable=mock.AsyncMock)", "unittest.mock.patch", false, false},
		"no constant":                  {"mock.patch(NAME)", "", false, true},
		"an option that is off":        {"mock.patch('requests.get', autospec=False, spec_set=None)", mock, true, false},
		"an option that is on":         {"mock.patch('requests.get', autospec=True)", "unittest.mock.patch", false, false},
		"several at once":              {"mock.patch.multiple('shop', fetch=mock.DEFAULT)", "", false, true},
	} {
		tests := read(t, map[string]string{"shop.py": shop, "test_a.py": "import shop\nfrom unittest import mock\n\n@" + c.mark + "\ndef test_a(got):\n    pass\n"})
		if len(tests) != 1 {
			t.Fatalf("%s: got %q", name, summary(tests))
		}
		provided := ""
		for _, i := range tests[0].Inputs {
			provided += i.Provided
		}
		if provided != c.provided || (len(tests[0].Assumed) > 0) != c.assumed || (len(tests[0].Gaps) > 0) != c.gap {
			t.Errorf("%s: got %q, assumed %v, gaps %q", name, provided, tests[0].Assumed, gaps(tests[0]))
		}
	}
}

// TestMain runs once around all tests of its directory.
func TestAHookAroundTheFilesOfADirectory(t *testing.T) {
	t.Parallel()
	const one = "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {}\n"
	const hook = "package shop\n\nimport \"testing\"\n\nfunc TestMain(m *testing.M) {\n\topen()\n\tm.Run()\n\tclose()\n}\n"
	for name, c := range map[string]struct {
		file, source string
		hooks        int
	}{
		"in the directory":     {"shop/main_test.go", hook, 1},
		"in another directory": {"till/main_test.go", strings.Replace(hook, "shop", "till", 1), 0},
		"in no file of tests":  {"shop/main.go", hook, 0},
		"with another handle":  {"shop/main_test.go", strings.Replace(hook, "testing.M)", "testing.T)", 1), 0},
	} {
		tests, _, err := discoverIn(t, frameworks.Builtin(), "shop/a_test.go", map[string]string{"go.mod": "module example.com/a\n", "shop/a_test.go": one, c.file: c.source})
		if err != nil || summary(tests) != "TestA runs" {
			t.Fatalf("%s: got %q, %v", name, summary(tests), err)
		}
		x := tests[0]
		if len(x.Before) != c.hooks || len(x.After) != c.hooks || c.hooks == 1 && (!x.Before[0].Around.Valid() || !x.Before[0].Shared) {
			t.Errorf("%s: got %+v before, %+v after, gaps %q", name, x.Before, x.After, gaps(x))
		}
	}
}

// The object of a testify suite registers subtests in a test and nowhere else.
func TestSubtestsOfASuite(t *testing.T) {
	t.Parallel()
	const head = "package shop\n\nimport (\n\t\"testing\"\n\t\"github.com/stretchr/testify/suite\"\n)\n\ntype Shop struct{ suite.Suite }\n\nfunc TestShop(t *testing.T) { suite.Run(t, new(Shop)) }\n\n"
	for name, c := range map[string]struct {
		source, want string
		gap          bool
	}{
		"in a test":            {"func (s *Shop) TestA() { s.Run(\"b\", func() {}) }\n", "TestShop runs, TestA runs, TestA>b runs", false},
		"in no test":           {"func (s *Shop) help() { s.Run(\"b\", func() {}) }\n", "TestShop runs", false},
		"in a method it calls": {"func (s *Shop) help() { s.Run(\"b\", func() {}) }\n\nfunc (s *Shop) TestA() { s.help() }\n", "TestShop runs, TestA runs, TestA>b runs", false},
		"on another object":    {"type Till struct{ suite.Suite }\n\nfunc (s *Till) help() { s.Run(\"b\", func() {}) }\n\nfunc (s *Shop) TestA() { new(Till).help() }\n", "TestShop runs, TestA runs", false},
		"another method":       {"func (s *Shop) TestA() { s.Walk(\"b\", func() {}) }\n", "TestShop runs, TestA runs", false},
		"a hook for subtests":  {"func (s *Shop) SetupSubTest() {}\n\nfunc (s *Shop) TestA() { s.Run(\"b\", func() {}) }\n", "TestShop runs, TestA runs, TestA>b runs", true},
	} {
		tests := read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": head + c.source})
		if got := under(tests); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
		gap := false
		for _, x := range tests {
			gap = gap || strings.Contains(gaps(x), "a hook is registered under a condition")
		}
		if gap != c.gap {
			t.Errorf("%s: a gap is %t", name, gap)
		}
	}
}

// A class can derive from a base that is not in the tree. If no row lists that
// base, each method with the name of a test is kept as one that may be a test.
func TestClassesOnABaseOutsideTheTree(t *testing.T) {
	t.Parallel()
	const methods = "    def setUp(self):\n        pass\n\n    def test_a(self):\n        self.assertEqual(1, 1)\n"
	for name, c := range map[string]struct {
		file, source, want string
		hooks              int
		maybe              string // the declarations that may be tests
	}{
		"unittest's":                  {"a.py", "import unittest\n\nclass Price(unittest.TestCase):\n" + methods, "Price/test_a runs", 1, ""},
		"Django's":                    {"a.py", "from django.test import TestCase\n\nclass Price(TestCase):\n" + methods, "Price/test_a runs", 1, ""},
		"Django's, by its module":     {"a.py", "from django.test import testcases\n\nclass Price(testcases.TransactionTestCase):\n" + methods, "Price/test_a runs", 1, ""},
		"one that derives from it":    {"a.py", "from rest_framework.test import APITestCase\n\nclass Base(APITestCase):\n    pass\n\nclass Price(Base):\n" + methods, "Price/test_a runs", 1, ""},
		"another class of Django":     {"a.py", "from django.test import Client\n\nclass Price(Client):\n" + methods, "", 0, "test_a"},
		"unknown":                     {"a.py", "from shop.testing import Base\n\nclass Price(Base):\n" + methods, "", 0, "test_a"},
		"unknown, one class above":    {"a.py", "from shop.testing import Base\n\nclass Till(Base):\n    pass\n\nclass Price(Till):\n" + methods, "", 0, "test_a"},
		"none":                        {"a.py", "class Price:\n" + methods, "", 0, ""},
		"in the tree":                 {"a.py", "class Base:\n    pass\n\nclass Price(Base):\n" + methods, "", 0, ""},
		"unknown, with a test's name": {"test_a.py", "from shop.testing import Base\n\nclass TestPrice(Base):\n" + methods, "TestPrice/test_a runs", 0, ""},
	} {
		tests, open, err := discoverIn(t, frameworks.Builtin(), "", map[string]string{c.file: c.source})
		if err != nil {
			t.Fatal(err)
		}
		var maybe []string
		for _, u := range open {
			maybe = append(maybe, u.Declaration.Name())
		}
		if got := summary(tests); got != c.want || strings.Join(maybe, " ") != c.maybe {
			t.Errorf("%s: got %q and maybe %q, want %q and %q", name, got, maybe, c.want, c.maybe)
		}
		for _, x := range tests {
			if len(x.Before) != c.hooks {
				t.Errorf("%s: %d hooks before, want %d", name, len(x.Before), c.hooks)
			}
			if name == "unknown, with a test's name" && !strings.Contains(gaps(x), "a base class is outside the tree") {
				t.Errorf("%s: got gaps %q", name, gaps(x))
			}
		}
	}
}

// Django prepares data once for a class, and only its TestCase does so.
func TestDataOfADjangoClass(t *testing.T) {
	t.Parallel()
	for base, want := range map[string]int{"TestCase": 1, "TransactionTestCase": 0, "SimpleTestCase": 0} {
		tests := read(t, map[string]string{"a.py": "from django import test\n\n@test.override_settings(DEBUG=True)\nclass Price(test." + base + "):\n    @classmethod\n    def setUpTestData(cls):\n        pass\n\n    @test.tag('slow')\n    def test_a(self):\n        pass\n\n    @test.skipUnlessDBFeature('x')\n    def test_b(self):\n        pass\n"})
		if got := summary(tests); got != "Price/test_a runs, Price/test_b unknown" {
			t.Fatalf("%s: got %q, gaps %q", base, got, gaps(tests[0]))
		}
		if before := tests[0].Before; len(before) != want || want == 1 && !before[0].Shared {
			t.Errorf("%s: got %+v", base, before)
		}
	}
}

// Async tests need a plugin, which a mark or a setting asks for.
func TestAsyncTests(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ source, want string }{
		"with a mark":            {"import pytest\n\n@pytest.mark.asyncio\nasync def test_a():\n    pass\n", "test_a runs"},
		"with a mark on a file":  {"import pytest\n\npytestmark = pytest.mark.anyio\n\nasync def test_a():\n    pass\n", "test_a runs"},
		"in a class":             {"import pytest\n\n@pytest.mark.asyncio(loop_scope='class')\nclass TestA:\n    async def test_a(self):\n        pass\n", "TestA/test_a runs"},
		"without a mark":         {"async def test_a():\n    pass\n", "test_a unknown"},
		"with another mark":      {"import pytest\n\n@pytest.mark.slow\nasync def test_a():\n    pass\n", "test_a unknown"},
		"without one, not async": {"def test_a():\n    pass\n", "test_a runs"},
		"where nothing waits":    {"import unittest\n\nclass A(unittest.TestCase):\n    async def test_a(self):\n        pass\n", "A/test_a unknown"},
		"where unittest waits":   {"import unittest\n\nclass A(unittest.IsolatedAsyncioTestCase):\n    async def test_a(self):\n        pass\n", "A/test_a runs"},
		"where Django waits":     {"from django.test import TestCase\n\nclass A(TestCase):\n    async def test_a(self):\n        pass\n", "A/test_a runs"},
		"no test":                {"async def fetch():\n    pass\n", ""},
	} {
		if got := summary(read(t, map[string]string{"test_a.py": c.source})); got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

// The call that runs a suite can be written as a member or as a name alone, and
// in another file of the package.
func TestCallsThatRunASuite(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		imports, call string
		runs          bool
	}{
		"a member":       {"\"github.com/stretchr/testify/suite\"", "suite.Run(t, new(ShopSuite))", true},
		"a name alone":   {". \"github.com/stretchr/testify/suite\"", "Run(t, new(ShopSuite))", true},
		"a function":     {"\"github.com/stretchr/testify/suite\"", "run := suite.Run\n\trun(t, new(ShopSuite))", true},
		"another member": {"\"example.com/other\"", "other.Run(t, new(ShopSuite))", false},
	} {
		tests, _, err := discoverIn(t, frameworks.Builtin(), "shop_test.go", map[string]string{
			"go.mod":       "module example.com/shop\n",
			"shop_test.go": "package shop\n\nimport \"github.com/stretchr/testify/suite\"\n\ntype ShopSuite struct{ suite.Suite }\n\nfunc (s *ShopSuite) TestA() {}\n",
			"run_test.go":  "package shop\n\nimport (\n\t\"testing\"\n\n\t" + c.imports + "\n)\n\nfunc TestShop(t *testing.T) {\n\t" + c.call + "\n}\n",
		})
		if err != nil || len(tests) != 1 {
			t.Fatalf("%s: got %q, %v", name, summary(tests), err)
		}
		if found := !strings.Contains(gaps(tests[0]), "nothing found in the tree runs this suite"); found != c.runs {
			t.Errorf("%s: got %q, gaps %q", name, summary(tests), gaps(tests[0]))
		}
	}
}

// Each call of a function that registers a subtest gives one of its own.
func TestSubtestsOfOneHelper(t *testing.T) {
	t.Parallel()
	const head = "package shop\n\nimport \"testing\"\n\nfunc check(t *testing.T, name string) { t.Run(name, func(t *testing.T) {}) }\n\n"
	for name, c := range map[string]struct {
		source string
		via    string // the lines of the calls, by subtest
	}{
		"two tests":      {"func TestA(t *testing.T) { check(t, \"a\") }\n\nfunc TestB(t *testing.T) { check(t, \"b\") }\n", "TestA check(t, \"a\"), TestB check(t, \"b\")"},
		"one test twice": {"func TestA(t *testing.T) {\n\tcheck(t, \"a\")\n\tcheck(t, \"b\")\n}\n", "TestA check(t, \"a\"), TestA check(t, \"b\")"},
		"no helper":      {"func TestA(t *testing.T) { t.Run(\"a\", func(t *testing.T) {}) }\n", "TestA "},
	} {
		var got []string
		for _, x := range read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": head + c.source}) {
			if x.Parent != nil {
				var calls []string
				for _, n := range x.Via {
					calls = append(calls, written(n))
				}
				got = append(got, x.Parent.Name+" "+strings.Join(calls, " > "))
			}
		}
		if s := strings.Join(got, ", "); s != c.via {
			t.Errorf("%s: got %q, want %q", name, s, c.via)
		}
	}
}

// An assumption reaches each test that relies on it, from the mark of its class or
// file and from the test around it. Where the project says it, none is needed.
func TestWhereAssumptionsReach(t *testing.T) {
	t.Parallel()
	const head = "import pytest\nfrom unittest import mock\n\n"
	for name, c := range map[string]struct {
		source string
		want   resolve.Assumes
	}{
		"a mark on the test":   {"@pytest.mark.slow\ndef test_a():\n    pass\n", NoPluginActs},
		"on its class":         {"@pytest.mark.slow\nclass TestA:\n    def test_a(self):\n        pass\n", NoPluginActs},
		"on its file":          {"pytestmark = pytest.mark.slow\n\ndef test_a():\n    pass\n", NoPluginActs},
		"a mark that is known": {"@pytest.mark.usefixtures('x')\ndef test_a():\n    pass\n", ""},
		"on another test":      {"@pytest.mark.slow\ndef test_b():\n    pass\n\ndef test_a():\n    pass\n", ""},
		"a double":             {"@mock.patch('requests.get')\ndef test_a(got):\n    pass\n", ReplacesNoAsync},
		"a double on a class":  {"@mock.patch('requests.get')\nclass TestA:\n    def test_a(self, got):\n        pass\n", ReplacesNoAsync},
	} {
		tests := read(t, map[string]string{"test_a.py": head + c.source})
		got := resolve.Assumes("")
		for _, a := range tests[len(tests)-1].Assumed {
			got += a.Reason
		}
		if got != c.want {
			t.Errorf("%s: got %q, want %q", name, got, c.want)
		}
	}
}

const providerRows = `framework: one
surfaces: [js, py]
bind: [{import: plugin}]
names:
  give: {registers: provider, by: annotation, through: parameter, matched: name, searched: [file]}
`

const takingRows = `framework: one
surfaces: [js, py]
bind: [{ambient: true}]
names:
  Test: {registers: test, by: convention, convention: {prefix: test_, kind: function}, through: parameter, matched: name, searched: [file]}
`

// What a test takes from a provider relies on what finding that provider does.
func TestAssumptionsOfAProvider(t *testing.T) {
	t.Parallel()
	guess := []resolve.Assumption{{Reason: resolve.PathNamesPackage, Name: "plugin"}}
	for _, surface := range []string{"py", "js"} {
		for name, c := range map[string]struct {
			takes []string
			want  int
		}{"it takes it": {[]string{"price"}, 1}, "it takes none": {nil, 0}} {
			fixture := with(st.Func("price"), on(dotted("plugin.give")))
			test := with(st.Func("test_a"), takes(c.takes...))
			tree := st.File(t, st.Surface(t, surface), "a", fixture, test)
			d := &double{imports: map[string]string{"plugin": "plugin"}, assumed: guess, trees: map[string]*syntax.Tree{"a": tree}}
			tests, _ := discover(d, chainTables(t, providerRows, takingRows), nil, tree)
			if len(tests) != 1 || len(tests[0].Assumed) != c.want {
				t.Errorf("%s in %s: got %+v", name, surface, tests)
			}
		}
	}
}

const pickingRows = `framework: one
surfaces: [js, py]
bind: [{ambient: true}]
names:
  pick:
    - {takes: {types: [text, any]}, registers: test, by: call, title: {argument: 0}, body: {argument: 1}}
    - {takes: {types: [integer, any]}, registers: suite, by: call, body: {argument: 1}}
`

// A test relies on what the choice of its row does, and on nothing if the
// source itself settles the choice.
func TestAssumptionsOfTheChoice(t *testing.T) {
	t.Parallel()
	guess := []resolve.Assumption{{Reason: resolve.PathNamesPackage, Name: "plugin"}}
	for _, surface := range []string{"py", "js"} {
		for name, c := range map[string]struct {
			title *syntax.Draft
			want  int
		}{"a name": {st.Name("title"), 1}, "a text": {text("a"), 0}} {
			tree := st.File(t, st.Surface(t, surface), "a", st.Call(st.Name("pick"), c.title, st.N(syntax.Lambda, st.P(syntax.PartBody, st.Block()))))
			d := &double{ambient: []string{"pick"}, kinds: map[string]string{"title": "text"}, assumed: guess, trees: map[string]*syntax.Tree{"a": tree}}
			tests, _ := discover(d, chainTables(t, pickingRows), nil, tree)
			if len(tests) != 1 || len(tests[0].Assumed) != c.want {
				t.Errorf("%s in %s: got %q, %+v", name, surface, summary(tests), tests)
			}
		}
	}
}

// A test that gives its handle to code that is not known may have subtests that
// are not found.
func TestWhereTheHandleGoes(t *testing.T) {
	t.Parallel()
	const head = "package shop\n\nimport (\n\t\"testing\"\n\n\t\"example.com/other\"\n)\n\ntype holder struct{ t *testing.T }\n\nfunc check(t *testing.T) { t.Run(\"a\", func(t *testing.T) {}) }\n\n" +
		"func each[In any](t *testing.T, in In) { t.Run(\"a\", func(t *testing.T) {}) }\n\n"
	for name, c := range map[string]struct {
		body  string
		tests int
		gap   bool
	}{
		"a function":           {"check(t)", 2, false},
		"a generic function":   {"each(t, 1)", 2, false},
		"with its type stated": {"each[int](t, 1)", 2, false},
		"another module":       {"other.Check(t)", 1, false},
		"a field":              {"for _, c := range []struct{ run func(*testing.T) }{{check}} {\n\t\tc.run(t)\n\t}", 1, true},
		"from a field":         {"h := holder{t}\n\tfor _, c := range []struct{ run func(*testing.T) }{{check}} {\n\t\tc.run(h.t)\n\t}", 1, true},
		"without the handle":   {"for _, c := range []struct{ run func(int) }{{nil}} {\n\t\tc.run(1)\n\t}", 1, false},
	} {
		tests := read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": head + "func TestA(t *testing.T) {\n\t" + c.body + "\n}\n"})
		if len(tests) != c.tests || strings.Contains(gaps(tests[0]), "the handle of the test") != c.gap {
			t.Errorf("%s: got %q, gaps %q", name, summary(tests), gaps(tests[0]))
		}
	}
}

// A fixture that a file imports is one of its names, so its tests can take it.
func TestFixturesThatAreImported(t *testing.T) {
	t.Parallel()
	const fixtures = "import pytest\n\n@pytest.fixture\ndef price():\n    return 3\n\n@pytest.fixture(name='rate')\ndef make_rate():\n    return 2\n\n@pytest.fixture(autouse=True)\ndef clean():\n    pass\n\ndef total():\n    pass\n"
	const hidden = "import pytest\n\n@pytest.fixture\ndef _price():\n    return 3\n\n@pytest.fixture(autouse=True)\ndef _clean():\n    pass\n"
	for name, c := range map[string]struct {
		conftest, takes string
		want            string // whether it is found, and whether all is known
		hooks           int
	}{
		"by its name":                {"from fixtures import price\n", "price", "found", 0},
		"by another name":            {"from fixtures import price as cost\n", "cost", "found", 0},
		"by the name it had":         {"from fixtures import price as cost\n", "price", "missing", 0},
		"with a name of its own":     {"from fixtures import make_rate as made\n", "rate", "found", 0},
		"all names":                  {"from fixtures import *\n", "price", "found", 1},
		"one that runs for each":     {"from fixtures import clean, price\n", "price", "found", 1},
		"a function, and no fixture": {"from fixtures import total\n", "total", "missing", 0},
		"the module alone":           {"import fixtures\n", "price", "missing", 0},
		"all names, a private one":   {"from hidden import *\n", "_price", "missing", 0},
		"a private one by its name":  {"from hidden import _price, _clean\n", "_price", "found", 1},
		"all names that are listed":  {"from listed import *\n", "price", "found", 0},
		"all names, some not listed": {"from chosen import *\n", "price", "in doubt", 0}, // the resolver does not say that a name is not there
	} {
		tests, _, err := discoverIn(t, frameworks.Builtin(), "test_a.py", map[string]string{"fixtures.py": fixtures, "hidden.py": hidden, "listed.py": "import pytest\n\n__all__ = ['price']\n\n@pytest.fixture\ndef price():\n    return 3\n", "chosen.py": "__all__ = ['price']\n" + fixtures, "conftest.py": c.conftest, "test_a.py": "def test_a(" + c.takes + "):\n    pass\n"})
		if err != nil || len(tests) != 1 {
			t.Fatalf("%s: got %q, %v", name, summary(tests), err)
		}
		x := tests[0]
		got := "found"
		switch {
		case !x.Inputs[0].Provider.Valid() && gaps(x) != "":
			got = "missing"
		case gaps(x) != "":
			got = "in doubt"
		}
		if got != c.want || len(x.Before) != c.hooks {
			t.Errorf("%s: got %s, %d hooks, gaps %q", name, got, len(x.Before), gaps(x))
		}
	}
}

// Each fixture is read once for a test, on however many ways the test reaches it.
func TestFixturesThatShareOthers(t *testing.T) {
	t.Parallel()
	const levels = 24
	source := "import pytest\n\n"
	for i := range levels {
		for _, name := range []string{"a", "b"} {
			source += fmt.Sprintf("@pytest.fixture\ndef %s%d(a%d, b%d):\n    pass\n\n", name, i, i+1, i+1)
		}
	}
	source += "@pytest.fixture\ndef other():\n    pass\n\n@pytest.mark.usefixtures('other')\n"
	x := read(t, map[string]string{"test_a.py": source + "def test_a(a0):\n    pass\n"})[0]
	depth := 0
	for in := x.Inputs; len(in) > 0; in = in[0].Inputs {
		depth++
	}
	if depth != levels+1 || strings.Count(gaps(x), unsupplied) != 4 || len(x.Before) != 1 {
		t.Errorf("got %d levels, %d hooks, gaps %q", depth, len(x.Before), gaps(x))
	}
}

// A provider that nothing asks for runs from a file around the test too. It
// runs by its name, so a nearer one of that name takes its place.
func TestProvidersThatRunUnasked(t *testing.T) {
	t.Parallel()
	const auto = "import pytest\n\n@pytest.fixture(autouse=True)\ndef clean():\n    %s\n"
	const plain = "import pytest\n\n@pytest.fixture\ndef clean():\n    pass\n\n"
	const test = "def test_a():\n    pass\n"
	outer, inner := fmt.Sprintf(auto, "pass"), fmt.Sprintf(auto, "yield")
	for name, c := range map[string]struct {
		files map[string]string
		want  string
	}{
		"beside the test":        {map[string]string{"shop/test_a.py": outer + "\n" + test}, "shop/test_a.py"},
		"in a file around":       {map[string]string{"conftest.py": outer, "shop/test_a.py": test}, "conftest.py"},
		"in another directory":   {map[string]string{"other/conftest.py": outer, "shop/test_a.py": test}, ""},
		"in a file of no row":    {map[string]string{"helpers.py": outer, "shop/test_a.py": test}, ""},
		"asked for only":         {map[string]string{"conftest.py": plain, "shop/test_a.py": test}, ""},
		"a hook, no provider":    {map[string]string{"conftest.py": "def setup_function():\n    pass\n", "shop/test_a.py": test}, ""},
		"twice, the nearer runs": {map[string]string{"conftest.py": outer, "shop/conftest.py": inner, "shop/test_a.py": test}, "shop/conftest.py after shop/conftest.py"},
		"replaced beside it":     {map[string]string{"conftest.py": outer, "shop/test_a.py": plain + test}, "shop/test_a.py"},
		"replaced in the class":  {map[string]string{"shop/test_a.py": outer + "\nclass TestShop:\n    @pytest.fixture\n    def clean(self):\n        yield\n\n    def test_a(self):\n        pass\n"}, "shop/test_a.py after shop/test_a.py"},
	} {
		tests, _, err := discoverIn(t, frameworks.Builtin(), "shop/test_a.py", c.files)
		if err != nil || len(tests) != 1 {
			t.Fatalf("%s: got %q, %v", name, summary(tests), err)
		}
		var got []string
		for _, h := range tests[0].Before {
			got = append(got, h.Body.Tree().Path())
		}
		for _, h := range tests[0].After {
			got = append(got, "after "+h.Body.Tree().Path())
		}
		if strings.Join(got, " ") != c.want || len(tests[0].Gaps) != 0 {
			t.Errorf("%s: got %q, gaps %q", name, got, gaps(tests[0]))
		}
	}
}

// What a fixture takes is looked up from the test. One that takes its own name
// gets the next one further out.
func TestProvidersThatReplaceOthers(t *testing.T) {
	t.Parallel()
	const head = "import pytest\n\n"
	fixture := func(place, name, takes string) string {
		return "@pytest.fixture\ndef " + name + "(" + takes + "):\n    return '" + place + " " + name + "'\n\n"
	}
	class := func(name, body string) string {
		return "class " + name + ":\n    " + strings.ReplaceAll(strings.TrimSpace(body), "\n", "\n    ") + "\n\n"
	}
	const test, method = "def test_a(total):\n    pass\n", "def test_a(self, total):\n    pass\n"
	total, price, extended := fixture("file", "total", "price"), fixture("file", "price", ""), fixture("file", "price", "price")
	around := fixture("conftest", "total", "price") + fixture("conftest", "price", "")
	for name, c := range map[string]struct {
		conftest, source string
		want             string // the providers from the test inward
		gap              bool
	}{
		"nothing replaced":             {"", total + price + class("TestShop", method), "file total, file price", false},
		"class over file":              {"", total + price + class("TestShop", fixture("class", "price", "self")+method), "file total, class price", false},
		"file over conftest":           {around, price + test, "conftest total, file price", false},
		"class over file and conftest": {around, price + class("TestShop", fixture("class", "price", "self")+method), "conftest total, class price", false},
		"three of one name": {around, extended + class("TestShop", fixture("class", "price", "self, price")+method),
			"conftest total, class price, file price, conftest price", false},
		"through another":    {around, extended + class("TestShop", fixture("class", "price", "self, total")+method), "conftest total, class price", true},
		"its own name alone": {"", total + extended + test, "file total, file price", true},
		"each other":         {"", total + fixture("file", "price", "total") + test, "file total, file price", true},
		"over one of a base": {"", total + class("Base", fixture("base", "price", "self")) + class("TestShop(Base)", fixture("class", "price", "self, price")+method),
			"file total, class price", true},
		"of a base": {"", total + price + class("Base", fixture("base", "price", "self")) + class("TestShop(Base)", method), "file total, base price", false},
	} {
		files := map[string]string{"test_a.py": head + c.source}
		if c.conftest != "" {
			files["conftest.py"] = head + c.conftest
		}
		tests, _, err := discoverIn(t, frameworks.Builtin(), "test_a.py", files)
		if err != nil || len(tests) != 1 {
			t.Fatalf("%s: got %q, %v", name, summary(tests), err)
		}
		var got []string
		for at := tests[0].Inputs; len(at) > 0; at = at[0].Inputs {
			if p := at[0].Provider; p.Valid() {
				_, says, _ := strings.Cut(p.Tree().Source(p.Span()), "'")
				says, _, _ = strings.Cut(says, "'")
				got = append(got, says)
			}
		}
		if strings.Join(got, ", ") != c.want || strings.Contains(gaps(tests[0]), unsupplied) != c.gap {
			t.Errorf("%s: got %q, gaps %q", name, got, gaps(tests[0]))
		}
	}
}

// Helpers that call each other are reached in more ways than can be read.
func TestHelpersThatCallEachOther(t *testing.T) {
	t.Parallel()
	for n, cut := range map[int]bool{5: false, 8: true} {
		source := "package shop\n\nimport \"testing\"\n\nfunc TestA(t *testing.T) {\n\tt.Run(\"a\", func(t *testing.T) { f0(t) })\n\tlate(t)\n}\n\nfunc late(t *testing.T) { t.Run(\"b\", func(t *testing.T) {}) }\n"
		for i := range n {
			source += fmt.Sprintf("\nfunc f%d(t *testing.T) {\n", i)
			for j := range n {
				if j != i {
					source += fmt.Sprintf("\tf%d(t)\n", j)
				}
			}
			source += "}\n"
		}
		tests := read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": source})
		want := 3
		if cut {
			want = 2 // the helper after them is not followed, and the test around it says so
		}
		if len(tests) != want {
			t.Fatalf("%d helpers: got %q", n, summary(tests))
		}
		for _, x := range tests[:2] {
			if strings.Contains(gaps(x), "than are followed") != cut {
				t.Errorf("%d helpers: %s has the gaps %q", n, x.Name, gaps(x))
			}
		}
	}
}

// A mark that the project declares is its own, so no plugin acts on it.
func TestMarksThatTheProjectDeclares(t *testing.T) {
	t.Parallel()
	const slow = "import pytest\n\n@pytest.mark.slow\ndef test_a():\n    pass\n"
	const ini, toml = "[pytest]\nmarkers =\n", "[tool.pytest.ini_options]\nmarkers = [\n"
	conftest := func(line string) string {
		return "NAME = 'slow'\n\ndef pytest_configure(config):\n    config.addinivalue_line(" + line + ")\n"
	}
	for name, c := range map[string]struct {
		file, source string
		assumed      bool
	}{
		"nowhere":                     {"README.md", "slow", true},
		"in the settings":             {"pytest.ini", ini + "    net: uses the network\n    slow: takes long\n", false},
		"with arguments":              {"setup.cfg", "[tool:pytest]\nmarkers =\n    slow(reason): takes long\n", false},
		"by its name alone":           {"tox.ini", ini + "    slow\n", false},
		"on the line of the option":   {"pytest.ini", "[pytest]\nmarkers = slow: takes long\n", false},
		"in a list":                   {"pyproject.toml", toml + "  'net: uses the network',\n  \"slow: takes long\",\n]\n", false},
		"in a long text":              {"pyproject.toml", "[tool.pytest.ini_options]\nmarkers = \"\"\"\nslow: takes long\n\"\"\"\n", false},
		"in a remark in a list":       {"pyproject.toml", toml + "  'net',\n  # \"slow: takes long\",\n]\n", true},
		"another mark":                {"pytest.ini", ini + "    slower: takes long\n    net: slow\n", true},
		"in another option":           {"pytest.ini", "[pytest]\ntestpaths =\n    slow\n", true},
		"for another project":         {"other/pytest.ini", ini + "    slow: takes long\n", true},
		"by a call":                   {"conftest.py", conftest("'markers', 'slow: takes long'"), false},
		"by a call, with arguments":   {"conftest.py", conftest("\"markers\", \"slow(reason): takes long\""), false},
		"by a call, a constant name":  {"conftest.py", conftest("'markers', NAME"), false},
		"by a call, computed":         {"conftest.py", conftest("'markers', name()"), true},
		"by a call for another":       {"conftest.py", conftest("'markers', 'net: slow'"), true},
		"by a call, another option":   {"conftest.py", conftest("'testpaths', 'slow'"), true},
		"by a call in another tree":   {"other/conftest.py", conftest("'markers', 'slow: takes long'"), true},
		"by a call in any other file": {"shop/helpers.py", conftest("'markers', 'slow: takes long'"), true},
	} {
		x := read(t, map[string]string{"shop/test_a.py": slow, c.file: c.source})[0]
		got := slices.ContainsFunc(x.Assumed, func(a resolve.Assumption) bool { return a.Reason == NoPluginActs })
		if got != c.assumed || !x.Runs.Runs {
			t.Errorf("%s: assumed is %t, runs is %t, gaps %q", name, got, x.Runs.Runs, gaps(x))
		}
	}
	both := read(t, map[string]string{"test_a.py": slow, "pytest.ini": ini + "    slow\n", "conftest.py": "def f(item):\n    return item.get_closest_marker('slow')\n"})[0]
	if both.Runs.Runs || len(both.Assumed) != 0 {
		t.Errorf("declared, and read by the project: runs is %t, assumed %v", both.Runs.Runs, both.Assumed)
	}
}

// A fixture is made once for a test, where it is first needed: by one that runs
// unasked, then by one that a mark names, then by the parameters in their order.
func TestTheOrderOfProviders(t *testing.T) {
	t.Parallel()
	const head, fixture = "import pytest\n\n", "@pytest.fixture\ndef %s(%s):\n    return '%s'\n\n"
	conftest := head + fmt.Sprintf(fixture, "total", "", "conftest total")
	shop := head + fmt.Sprintf(fixture, "total", "price", "file total") + fmt.Sprintf(fixture, "price", "", "file price")
	auto := strings.Replace(fmt.Sprintf(fixture, "clean", "total", "clean"), "fixture", "fixture(autouse=True)", 1)
	class := func(mark, takes, params string) string {
		return mark + "class TestShop:\n    @pytest.fixture\n    def price(self, " + takes + "):\n        return 'class price'\n\n    def test_a(self, " + params + "):\n        pass\n"
	}
	const inward = "class price takes conftest total, file total takes class price"
	const outward = "class price takes file total, file total takes file price"
	const own = "class price takes file price, file total takes class price"
	for name, c := range map[string]struct{ source, want string }{
		"the first parameter":    {class("", "total", "total, price"), inward},
		"the other one first":    {class("", "total", "price, total"), outward},
		"one unasked":            {auto + class("", "total", "total, price"), inward},
		"one unasked, turned":    {auto + class("", "total", "price, total"), inward},
		"one of a mark":          {class("@pytest.mark.usefixtures('total')\n", "total", "price, total"), inward},
		"another one of a mark":  {class("@pytest.mark.usefixtures('price')\n", "total", "total, price"), outward},
		"its own name":           {auto + class("", "price", "total, price"), own},
		"its own name, turned":   {auto + class("", "price", "price, total"), own},
		"its own name, no other": {class("", "price", "total, price"), own},
		"its own, none, turned":  {class("", "price", "price, total"), own},
	} {
		tests, _, err := discoverIn(t, frameworks.Builtin(), "test_a.py", map[string]string{"conftest.py": conftest, "test_a.py": shop + c.source})
		if err != nil || len(tests) != 1 || len(tests[0].Gaps) != 0 {
			t.Fatalf("%s: got %q, %v", name, summary(tests), err)
		}
		got := map[string]bool{}
		says := func(n syntax.Node) string { return strings.Split(n.Tree().Source(n.Span()), "'")[1] }
		var walk func(from string, inputs []Input)
		walk = func(from string, inputs []Input) {
			for _, in := range inputs {
				if from != "" {
					got[from+" takes "+says(in.Provider)] = true
				}
				walk(says(in.Provider), in.Inputs)
			}
		}
		walk("", tests[0].Inputs)
		if s := strings.Join(slices.Sorted(maps.Keys(got)), ", "); s != c.want {
			t.Errorf("%s: got %q, want %q", name, s, c.want)
		}
	}
}

// A name that the rows of a test fill has the value of the row for its fixtures too.
func TestRowsThatReplaceAProvider(t *testing.T) {
	t.Parallel()
	const fixtures = "import pytest\n\n@pytest.fixture\ndef price():\n    return 3\n\n@pytest.fixture\ndef total(price):\n    return price\n\n"
	const replaced = "a row of the test replaces what a provider takes"
	for name, c := range map[string]struct {
		source string
		gap    bool
	}{
		"filled by a row":     {"@pytest.mark.parametrize('price', [1, 2])\ndef test_a(price, total):\n    pass\n", true},
		"another name filled": {"@pytest.mark.parametrize('rate', [1, 2])\ndef test_a(rate, total):\n    pass\n", false},
		"no rows":             {"def test_a(price, total):\n    pass\n", false},
	} {
		x := read(t, map[string]string{"test_a.py": fixtures + c.source})[0]
		if strings.Contains(gaps(x), replaced) != c.gap || !c.gap && len(x.Gaps) != 0 {
			t.Errorf("%s: gaps %q", name, gaps(x))
		}
	}
}

// A table with a name can serve several tests. What registers a test only reads it.
func TestTablesThatTestsShare(t *testing.T) {
	t.Parallel()
	const head = "import pytest\nfrom other import prepare\n\nCASES = [1, 2]\n"
	const one = "\n@pytest.mark.parametrize('n', CASES)\ndef test_a(n):\n    pass\n"
	const two = one + "\n@pytest.mark.parametrize('m', CASES)\ndef test_b(m):\n    pass\n"
	for name, c := range map[string]struct {
		source string
		rows   int // of each test, 0 if they are not known
	}{
		"one test":                     {head + one, 2},
		"two tests":                    {head + two, 2},
		"a fixture and a test":         {head + "\n@pytest.fixture(params=CASES)\ndef other(request):\n    pass\n" + one, 2},
		"given to an unknown function": {head + "prepare(CASES)\n" + two, 0},
		"changed before":               {head + "CASES.append(3)\n" + two, 0},
		"written in place":             {strings.ReplaceAll(head+two, "', CASES", "', [1, 2]"), 2},
	} {
		for _, x := range read(t, map[string]string{"test_a.py": c.source}) {
			if unknown := strings.Contains(gaps(x), "the rows of the test are not known"); len(x.Rows) != c.rows || unknown != (c.rows == 0) {
				t.Errorf("%s: %s has %d rows, gaps %q", name, x.Name, len(x.Rows), gaps(x))
			}
		}
	}
}

// A test of a suite gets its handle from the suite, and what it does with it
// counts as for any other test.
func TestTheHandleOfASuite(t *testing.T) {
	t.Parallel()
	const head = "package shop\n\nimport (\n\t\"testing\"\n\n\t\"github.com/stretchr/testify/suite\"\n)\n\ntype box struct{}\n\nfunc (b *box) Run(name string, f func(t *testing.T)) {}\n\n" +
		"type ShopSuite struct{ suite.Suite }\n\nfunc TestShop(t *testing.T) { suite.Run(t, new(ShopSuite)) }\n\n" +
		"func check(t *testing.T) { t.Run(\"a\", func(t *testing.T) {}) }\n\nfunc open(b *box) { b.Run(\"a\", func(t *testing.T) {}) }\n\n"
	const own = "func (s *ShopSuite) T() *box { return nil }\n\n"
	const unknown = "for _, c := range []struct{ run func(*testing.T) }{{check}} {\n\t\tc.run(s.T())\n\t}"
	for name, c := range map[string]struct {
		more, body string
		sub, gap   bool
	}{
		"a subtest":                {"", "s.T().Run(\"a\", func(t *testing.T) {})", true, false},
		"through a variable":       {"", "t := s.T()\n\tt.Run(\"a\", func(t *testing.T) {})", true, false},
		"in a function":            {"", "check(s.T())", true, false},
		"in one that is not known": {"", unknown, false, true},
		"a T of its own":           {own, "s.T().Run(\"a\", func(t *testing.T) {})", false, false},
		"given, of its own":        {own, "open(s.T())", false, false},
		"no handle":                {"", "s.T()", false, false},
	} {
		tests := read(t, map[string]string{"go.mod": "module example.com/shop\n", "shop_test.go": head + c.more + "func (s *ShopSuite) TestA() {\n\t" + c.body + "\n}\n"})
		sub, gap := false, false
		for _, x := range tests {
			sub = sub || x.Name == "a"
			gap = gap || strings.Contains(gaps(x), "the handle of the test")
		}
		if sub != c.sub || gap != c.gap || !strings.Contains(summary(tests), "TestA") {
			t.Errorf("%s: got %q, a gap is %t", name, summary(tests), gap)
		}
	}
}
