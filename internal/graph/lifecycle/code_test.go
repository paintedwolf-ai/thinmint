package lifecycle

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// TestTestCode asks for the function f of each source, which is no test itself.
func TestTestCode(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ file, source, want string }{
		"go, a file of the tests":        {"a_test.go", "package a\n\nfunc f() {}\n", "test"},
		"go, any other file":             {"a.go", "package a\n\nfunc f() {}\n", "production"},
		"rust, under cfg(test)":          {"src/a.rs", "#[cfg(test)]\nmod tests {\n    fn f() {}\n    #[test]\n    fn a() {}\n}\n", "test"},
		"rust, under more than test":     {"src/a.rs", "#[cfg(all(test, unix))]\nmod tests {\n    fn f() {}\n}\n", "test"},
		"rust, beside cfg(test)":         {"src/a.rs", "fn f() {}\n\n#[cfg(test)]\nmod tests {\n    #[test]\n    fn a() {}\n}\n", "production"},
		"rust, under not(test)":          {"src/a.rs", "#[cfg(not(test))]\nmod other {\n    fn f() {}\n}\n", "production"},
		"rust, under test or a feature":  {"src/a.rs", "#[cfg(any(test, unix))]\nmod other {\n    fn f() {}\n}\n", "production"},
		"python, a name that pytest has": {"test_a.py", "def f():\n    pass\n", "test"},
		"python, a test":                 {"a.py", "import unittest\n\nclass A(unittest.TestCase):\n    def test_a(self):\n        pass\n\ndef f():\n    pass\n", "test"},
		"python, a provider":             {"a.py", "import pytest\n\n@pytest.fixture\ndef db():\n    return 1\n\ndef f():\n    pass\n", "test"},
		"python, neither":                {"a.py", "import pytest\n\ndef f():\n    pass\n", "production"},
		"python, a mark of any kind":     {"a.py", "def g(mark):\n    @mark\n    def h():\n        pass\n\ndef f():\n    pass\n", "production"},
		"python, not understood":         {"a.py", "def f():\n    pass\n\nclass ) A:\n", "unknown"},
		"java, a name not resolved":      {"A.java", "class A { @Test void a() {} void f() {} }", "unknown"},
	} {
		surface, _ := language.ForPath(c.file)
		tree, err := syntax.Parse(c.file, surface, []byte(c.source))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		scan := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		is, known, _ := scan.TestCode(functionNamed(tree.Root(), "f"))
		got := "production"
		if is {
			got = "test"
		}
		if !known {
			got = "unknown"
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}

func functionNamed(n syntax.Node, name string) syntax.Node {
	if n.Kind() == syntax.Function && n.Name() == name {
		return n
	}
	for _, c := range n.Children() {
		if f := functionNamed(c, name); f.Valid() {
			return f
		}
	}
	return syntax.Node{}
}

// TestBorder places the function f of a file between the tests and what they test.
func TestBorder(t *testing.T) {
	const (
		f     = "def f():\n    pass\n"
		tests = "from tests.helpers import f\n\ndef test_a():\n    f()\n"
		goF   = "package p\n\nfunc F() {}\n"
	)
	goTest := func(pkg string, imports ...string) string {
		out := "package " + pkg + "\n\nimport (\n\t\"testing\"\n"
		body := ""
		for _, i := range imports {
			out += "\t\"" + i + "\"\n"
			body += "\tp.F()\n"
		}
		return out + ")\n\nfunc TestA(t *testing.T) {\n" + body + "}\n"
	}
	const module, uses = "module m\n", "package main\n\nimport \"m/p\"\n\nfunc main() { p.F() }\n"
	for name, c := range map[string]struct {
		file  string
		files map[string]string
		want  string
	}{
		"python, only tests import it, beside them": {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": tests}, "production: only tests"},
		"python, below them":                        {"tests/help/one.py", map[string]string{"tests/help/one.py": f, "tests/help/__init__.py": "", "tests/__init__.py": "", "tests/test_a.py": "from tests.help.one import f\n\ndef test_a():\n    f()\n"}, "production: only tests"},
		"python, elsewhere":                         {"shop/helpers.py", map[string]string{"tests/__init__.py": "", "shop/helpers.py": f, "tests/test_a.py": "from shop.helpers import f\n\ndef test_a():\n    f()\n"}, "production"},
		"python, production imports it too":         {"tests/helpers.py", map[string]string{"tests/__init__.py": "", "tests/helpers.py": f, "tests/test_a.py": tests, "run.py": "from tests.helpers import f\n"}, "production"},
		"python, nothing imports it":                {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": "def test_a():\n    pass\n"}, "production"},
		"python, through another like it":           {"tests/deep.py", map[string]string{"tests/__init__.py": "", "tests/deep.py": f, "tests/helpers.py": "from tests.deep import f\n", "tests/test_a.py": tests}, "production: only tests"},
		"python, two that import each other":        {"tests/deep.py", map[string]string{"tests/__init__.py": "", "tests/deep.py": "import tests.helpers\n\n" + f, "tests/helpers.py": "from tests.deep import f\n", "tests/test_a.py": tests}, "production: only tests"},
		"python, through production":                {"tests/deep.py", map[string]string{"tests/__init__.py": "", "tests/deep.py": f, "shop.py": "from tests.deep import f\n", "tests/test_a.py": "from shop import f\n\ndef test_a():\n    f()\n"}, "production"},
		"python, a file that the runner loads":      {"tests/conftest.py", map[string]string{"tests/conftest.py": f, "tests/test_a.py": "def test_a():\n    pass\n"}, "test"},
		"python, an import that may name it":        {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": tests, "run.py": "from missing import helpers\n"}, "production: not known who"},
		"python, a test that may import it":         {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": tests}, "production: not known who"},
		"python, a test loads some module":          {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": "import importlib\n\ndef test_a(name):\n    importlib.import_module(name)\n"}, "production: not known who"},
		"python, production loads some module":      {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": tests, "run.py": "import importlib\n\ndef load(name):\n    importlib.import_module(name)\n"}, "production: not known who"},
		"python, production loads another module":   {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": tests, "run.py": "import importlib\n\nimportlib.import_module('shop.prices')\n"}, "production: only tests"},
		"python, production not understood":         {"tests/helpers.py", map[string]string{"tests/helpers.py": f, "tests/test_a.py": tests, "run.py": "class ) A:\n"}, "production: not known who"},

		"go, only tests import it, no tests of its own": {"p/p.go", map[string]string{"go.mod": module, "p/p.go": goF, "q/q_test.go": goTest("q", "m/p")}, "production: only tests"},
		"go, tests of its own":                          {"p/p.go", map[string]string{"go.mod": module, "p/p.go": goF, "p/p_test.go": goTest("p"), "q/q_test.go": goTest("q", "m/p")}, "production"},
		"go, tests of its own, internal":                {"internal/p/p.go", map[string]string{"go.mod": module, "internal/p/p.go": goF, "internal/p/p_test.go": goTest("p"), "q/q_test.go": goTest("q", "m/internal/p")}, "production: only tests"},
		"go, tests of its own, a name like internal":    {"internals/p/p.go", map[string]string{"go.mod": module, "internals/p/p.go": goF, "internals/p/p_test.go": goTest("p"), "q/q_test.go": goTest("q", "m/internals/p")}, "production"},
		"go, production imports it too":                 {"p/p.go", map[string]string{"go.mod": module, "p/p.go": goF, "q/q_test.go": goTest("q", "m/p"), "main.go": uses}, "production"},
		"go, nothing imports it":                        {"p/p.go", map[string]string{"go.mod": module, "p/p.go": goF, "q/q_test.go": goTest("q")}, "production"},
		"go, production not understood":                 {"p/p.go", map[string]string{"go.mod": module, "p/p.go": goF, "q/q_test.go": goTest("q", "m/p"), "main.go": "package main\n\nfunc ) {\n"}, "production: not known who"},
	} {
		trees, support := []*syntax.Tree{}, map[string][]byte{}
		var at syntax.Node
		for file, source := range c.files {
			surface, ok := language.ForPath(file)
			if !ok {
				support[file] = []byte(source)
				continue
			}
			tree, err := syntax.Parse(file, surface, []byte(source))
			if err != nil {
				t.Fatal(err)
			}
			trees = append(trees, tree)
			if file == c.file {
				at = tree.Root()
			}
		}
		set := frameworks.Builtin()
		scan := New(resolve.New(trees, support, set, nil), set, support)
		is, known, assumed := scan.TestCode(at)
		got := map[bool]string{true: "test", false: "production"}[is]
		if !known {
			got = "unknown"
		}
		for _, a := range assumed {
			got += map[resolve.Assumes]string{ImportedByTests: ": only tests", ImportedByUnknown: ": not known who"}[a.Reason]
		}
		if got != c.want {
			t.Errorf("%s: got %s, want %s", name, got, c.want)
		}
	}
}
