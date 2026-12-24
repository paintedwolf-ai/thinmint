package lifecycle

import (
	"sync"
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
		"python, conftest.py":            {"conftest.py", "def f():\n    pass\n", "test"},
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

// Two scans may reuse a parsed tree but recognize different runners.
func TestTestCodeAcrossScans(t *testing.T) {
	for _, tc := range []struct {
		file, source string
		known        bool
	}{
		{"test_module.py", "def f(): pass\n", true},
		{"test_partial.py", "def f(): pass\n\nclass ) A:\n", false},
	} {
		surface, _ := language.ForPath(tc.file)
		tree, err := syntax.Parse(tc.file, surface, []byte(tc.source))
		if err != nil {
			t.Fatal(err)
		}
		fn := functionNamed(tree.Root(), "f")
		if !fn.Valid() {
			t.Fatal("missing function")
		}
		scan := func(set *frameworks.Set) *Scan {
			return New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		}
		with, without := scan(frameworks.Builtin()), scan(&frameworks.Set{})
		var group sync.WaitGroup
		for range 4 {
			group.Go(func() {
				for range 2 {
					if is, known := with.TestCode(fn); !is || !known {
						t.Errorf("%s with pytest: got (%t, %t), want test", tc.file, is, known)
					}
					if is, known := without.TestCode(fn); is || known != tc.known {
						t.Errorf("%s without runners: got (%t, %t), want (false, %t)", tc.file, is, known, tc.known)
					}
				}
			})
		}
		group.Wait()
	}
}
