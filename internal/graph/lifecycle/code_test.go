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
		"go, a file of the tests":             {"a_test.go", "package a\n\nfunc f() {}\n", "test"},
		"go, any other file":                  {"a.go", "package a\n\nfunc f() {}\n", "production"},
		"rust, under cfg(test)":               {"src/a.rs", "#[cfg(test)]\nmod tests {\n    fn f() {}\n    #[test]\n    fn a() {}\n}\n", "test"},
		"rust, under more than test":          {"src/a.rs", "#[cfg(all(test, unix))]\nmod tests {\n    fn f() {}\n}\n", "test"},
		"rust, beside cfg(test)":              {"src/a.rs", "fn f() {}\n\n#[cfg(test)]\nmod tests {\n    #[test]\n    fn a() {}\n}\n", "production"},
		"rust, under not(test)":               {"src/a.rs", "#[cfg(not(test))]\nmod other {\n    fn f() {}\n}\n", "production"},
		"rust, under test or a feature":       {"src/a.rs", "#[cfg(any(test, unix))]\nmod other {\n    fn f() {}\n}\n", "production"},
		"python, a name that pytest has":      {"test_a.py", "def f():\n    pass\n", "test"},
		"python, a test":                      {"a.py", "import unittest\n\nclass A(unittest.TestCase):\n    def test_a(self):\n        pass\n\ndef f():\n    pass\n", "test"},
		"python, a provider":                  {"a.py", "import pytest\n\n@pytest.fixture\ndef db():\n    return 1\n\ndef f():\n    pass\n", "test"},
		"python, neither":                     {"a.py", "import pytest\n\ndef f():\n    pass\n", "production"},
		"python, a mark of any kind":          {"a.py", "def g(mark):\n    @mark\n    def h():\n        pass\n\ndef f():\n    pass\n", "production"},
		"python, not understood":              {"a.py", "def f():\n    pass\n\nclass ) A:\n", "unknown"},
		"python, tests on an unlisted base":   {"a.py", "from shop.testing import Base\n\nclass A(Base):\n    def test_a(self):\n        pass\n\ndef f():\n    pass\n", "unknown"},
		"python, tests on a wildcard's base":  {"a.py", "from shop.testing import *\n\nclass A(Base):\n    def test_a(self):\n        pass\n\ndef f():\n    pass\n", "unknown"},
		"python, no tests on such a base":     {"a.py", "from shop.testing import Base\n\nclass A(Base):\n    def run(self):\n        pass\n\ndef f():\n    pass\n", "production"},
		"python, test's name, project's base": {"a.py", "class Base:\n    pass\n\nclass A(Base):\n    def test_a(self):\n        pass\n\ndef f():\n    pass\n", "production"},
		"python, an unlisted mark":            {"a.py", "from shop.web import route\n\n@route\ndef test_a():\n    pass\n\ndef f():\n    pass\n", "production"},
		"java, a name not resolved":           {"A.java", "class A { @Test void a() {} void f() {} }", "unknown"},
	} {
		surface, _ := language.ForPath(c.file)
		tree, err := syntax.Parse(c.file, surface, []byte(c.source))
		if err != nil {
			t.Fatal(err)
		}
		set := frameworks.Builtin()
		scan := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		is, known := scan.TestCode(functionNamed(tree.Root(), "f"))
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
