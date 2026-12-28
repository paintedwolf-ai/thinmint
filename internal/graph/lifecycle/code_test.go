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
		"rust, beside cfg(test)":         {"src/a.rs", "fn f() {}\n\n#[cfg(test)]\nmod tests {\n    #[test]\n    fn a() {}\n}\n", "unknown"},
		"rust, under not(test)":          {"src/a.rs", "#[cfg(not(test))]\nmod other {\n    fn f() {}\n}\n", "unknown"},
		"rust, under test or a feature":  {"src/a.rs", "#[cfg(any(test, unix))]\nmod other {\n    fn f() {}\n}\n", "unknown"},
		"python, a name that pytest has": {"test_a.py", "def f():\n    pass\n", "test"},
		"python, conftest.py":            {"conftest.py", "def f():\n    pass\n", "test"},
		"python, a test":                 {"a.py", "import unittest\n\nclass A(unittest.TestCase):\n    def test_a(self):\n        pass\n\ndef f():\n    pass\n", "test"},
		"python, a provider":             {"a.py", "import pytest\n\n@pytest.fixture\ndef db():\n    return 1\n\ndef f():\n    pass\n", "test"},
		"python, neither":                {"a.py", "import pytest\n\ndef f():\n    pass\n", "production"},
		"python, a mark of any kind":     {"a.py", "def g(mark):\n    @mark\n    def h():\n        pass\n\ndef f():\n    pass\n", "production"},
		"python, not understood":         {"a.py", "def f():\n    pass\n\nclass ) A:\n", "unknown"},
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

// A build guard on the test does not decide whether the target owns its helper.
func TestLibraryOwnership(t *testing.T) {
	const manifest = "[package]\nname='shop'\nedition='2021'\n"
	const code = "pub fn f() {}\n#[cfg(test)] mod tests { #[test] fn runs() {} }"
	for _, c := range []struct {
		name, root, source, extra string
		production                bool
	}{
		{"library", code, "src/lib.rs", "", true},
		{"loose", "", "case.rs", "", false},
		{"harness", "", "tests/check.rs", "", false},
		{"module", "mod util;", "src/util.rs", "", true},
		{"unit", "#[cfg(test)] mod util;", "src/util.rs", "", false},
		{"inline", "mod util {}", "src/util.rs", "", false},
		{"feature", "#[cfg(feature=\"x\")] mod util;", "src/util.rs", "", true},
		{"choice", "#[cfg(any(test,unix))] mod util;", "src/util.rs", "", false},
		{"alias", "#[path=\"other.rs\"] mod util;", "src/other.rs", "", true},
		{"conditional path", "#[cfg_attr(test,path=\"other.rs\")] mod util;", "src/util.rs", "", false},
		{"two files", "mod util;", "src/util.rs", "src/util/mod.rs", false},
		{"alternative owner", "#[cfg(unix)] #[path=\"shared.rs\"] mod a; #[cfg(all(test,not(unix)))] #[path=\"shared.rs\"] mod b;", "src/shared.rs", "", false},
		{"alternative platforms", "#[cfg(unix)] #[path=\"shared.rs\"] mod a; #[cfg(not(unix))] #[path=\"shared.rs\"] mod b;", "src/shared.rs", "", true},
		{"conditional metadata", "#[cfg_attr(unix,doc(hidden))] mod util;", "src/util.rs", "", true},
		{"inline redirect", "#[path=\"elsewhere\"] mod sub { mod util; }", "src/sub/util.rs", "", false},
		{"two paths", "#[path=\"util.rs\"] #[path=\"other.rs\"] mod util;", "src/util.rs", "", false},
		{"two declarations", "#[cfg(unix)] mod util; #[cfg(not(unix))] mod util;", "src/util.rs", "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{"Cargo.toml": manifest, "src/lib.rs": c.root}
			files[c.source] = code
			if c.extra != "" {
				files[c.extra] = ""
			}
			scan, trees := scanOf(t, frameworks.Builtin(), files)
			for _, tree := range trees {
				if tree.Path() != c.source {
					continue
				}
				fn := functionNamed(tree.Root(), "f")
				if !fn.Valid() {
					t.Fatal("missing helper")
				}
				if test, known := scan.TestCode(fn); test || known != c.production {
					t.Errorf("test=%v known=%v, want production=%v", test, known, c.production)
				}
			}
		})
	}
}

func TestModuleBuildConditions(t *testing.T) {
	const body = "mod leaf; fn value() -> i32 { 42 } #[test] fn checks() { assert_eq!(value(), 42); }"
	const side = "mod sibling { pub fn live() {} }"
	check := func(decl, runs string, test, known bool, child resolve.LibraryRole) [32]byte {
		t.Helper()
		files := map[string]string{
			"Cargo.toml":        "[package]\nname='shop'\nedition='2021'\n",
			"src/lib.rs":        decl + side,
			"src/group/leaf.rs": "pub fn external() {}",
		}
		scan, trees := scanOf(t, frameworks.Builtin(), files)
		byPath := map[string]syntax.Node{}
		for _, tree := range trees {
			if tree.HasLoss() {
				t.Fatalf("%s: loss in %s", decl, tree.Path())
			}
			byPath[tree.Path()] = tree.Root()
		}
		verify := func(root syntax.Node, name string, wantTest, wantKnown bool) syntax.Node {
			t.Helper()
			n := functionNamed(root, name)
			if !n.Valid() {
				t.Fatalf("%s: missing %s", decl, name)
			}
			if is, ok := scan.TestCode(n); is != wantTest || ok != wantKnown {
				t.Errorf("%s: %s test=%v known=%v, want %v %v", decl, name, is, ok, wantTest, wantKnown)
			}
			return n
		}
		fn := verify(byPath["src/group/leaf.rs"], "external", false, child == resolve.DefiniteLibrary)
		if got := scan.program.LibraryMember(fn); got != child {
			t.Errorf("%s: child role %v, want %v", decl, got, child)
		}
		root := byPath["src/lib.rs"]
		verify(root, "value", test, known)
		verify(root, "live", false, true)
		tests, gaps, err := scan.Discover(root.Tree())
		if err != nil || len(gaps) != 0 || len(tests) != 1 || under(tests) != "checks "+runs {
			t.Fatalf("%s: tests %q gaps %v error %v", decl, under(tests), gaps, err)
		}
		return tests[0].SourceHash()
	}

	plain := check("mod group {"+body+"}", "runs", false, true, resolve.DefiniteLibrary)
	outer := check("#[cfg(test)] mod group {"+body+"}", "runs", true, true, resolve.NoLibraryPath)
	inner := check("mod group { #![cfg(test)] "+body+"}", "runs", true, true, resolve.NoLibraryPath)
	disabled := check("mod group { #![cfg(not(test))] "+body+"}", "never", false, false, resolve.PossibleLibrary)
	if inner != outer || inner == plain || inner == disabled || disabled == plain {
		t.Error("the registration hash must distinguish build predicates independently of their placement")
	}
	unix := check("mod group { #![cfg(unix)] "+body+"}", "when", false, true, resolve.DefiniteLibrary)
	windows := check("mod group { #![cfg(windows)] "+body+"}", "when", false, true, resolve.DefiniteLibrary)
	if unix == windows || unix == plain || windows == plain {
		t.Error("the registration hash must distinguish platform build predicates")
	}
	check("mod group { #![cfg(any(test,unix))] "+body+"}", "runs", false, false, resolve.PossibleLibrary)
	mixed := check("#[cfg(unix)] mod group { #![cfg(test)] "+body+"}", "when", true, true, resolve.NoLibraryPath)
	twice := check("mod group { #![cfg(unix)] #![cfg(test)] "+body+"}", "when", true, true, resolve.NoLibraryPath)
	if mixed != twice || twice == inner {
		t.Error("both conditions must contribute to the registration")
	}

	fileHash := func(header string) [32]byte {
		t.Helper()
		files := map[string]string{
			"Cargo.toml": "[package]\nname='shop'\nedition='2021'\n",
			"src/lib.rs": header + "fn value() -> i32 { 42 } #[test] fn checks() { assert_eq!(value(), 42); }\n",
		}
		scan, trees := scanOf(t, frameworks.Builtin(), files)
		tests, gaps, err := scan.Discover(trees[0])
		if err != nil || len(gaps) != 0 || len(tests) != 1 {
			t.Fatalf("%q: tests=%d gaps=%v err=%v", header, len(tests), gaps, err)
		}
		return tests[0].SourceHash()
	}
	filePlain := fileHash("")
	fileUnix := fileHash("#![cfg(unix)]\n")
	fileWindows := fileHash("#![cfg(windows)]\n")
	if fileUnix == fileWindows || fileUnix == filePlain || fileWindows == filePlain {
		t.Error("file-level platform build predicates must produce distinct registration hashes")
	}
}

func TestDeclarationModifiers(t *testing.T) {
	t.Parallel()
	hash := func(file, source string) [32]byte {
		t.Helper()
		scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{file: source})
		tests, open, err := scan.Discover(trees[0])
		if err != nil || trees[0].HasLoss() || len(tests) != 1 || len(open) != 0 {
			t.Fatalf("%s: %q, loss %t, tests %s, open %d, %v", file, source, trees[0].HasLoss(), summary(tests), len(open), err)
		}
		return tests[0].SourceHash()
	}
	for _, file := range []string{"shop.test.ts", "shop.test.tsx"} {
		member := func(body string) [32]byte {
			return hash(file, "import {test} from '@jest/globals'; test('price', () => { class Shop { n?: number; price() { return 1 } } abstract class Fake extends Shop { "+body+" } })")
		}
		plain := member("price() { return 2 }")
		if plain != member("override price() { return 2 }") || plain == member("price() { return 3 }") || plain == member("static price() { return 2 }") {
			t.Errorf("%s: override should preserve the method identity, changing the body or receiver should change it", file)
		}
		for _, suffix := range []string{"n: number", "n?: number"} {
			if member("constructor("+suffix+") { super() }") == member("constructor(override "+suffix+") { super() }") {
				t.Errorf("%s: parameter property missing for %s", file, suffix)
			}
		}
		if member("abstract value: number") == member("value: number") {
			t.Errorf("%s: lost the distinction between abstract and concrete fields", file)
		}
	}
}

// A submodule owns its own children, even beside a harness with a matching name.
func TestNestedModuleOwnership(t *testing.T) {
	for _, name := range []string{"a", "z"} {
		dir := "src/" + name + "/"
		for _, c := range []struct {
			name, extra, middle, entry string
			child, sibling             resolve.LibraryRole
		}{
			{"ordinary", "", "b.rs", "mod b;", resolve.DefiniteLibrary, resolve.NoLibraryPath},
			{"guard", "", "b.rs", "mod b; #[cfg(test)] mod c;", resolve.DefiniteLibrary, resolve.NoLibraryPath},
			{"directory", "", "b/mod.rs", "mod b;", resolve.DefiniteLibrary, resolve.NoLibraryPath},
			{"redirect", "", "b.rs", "#[path=\"" + name + "/b.rs\"] mod alt;", resolve.NoLibraryPath, resolve.DefiniteLibrary},
			{"shared", "#[path=\"" + name + "/b.rs\"] mod alt;", "b.rs", "mod b;", resolve.PossibleLibrary, resolve.PossibleLibrary},
		} {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				scan, trees := scanOf(t, frameworks.Builtin(), map[string]string{
					"Cargo.toml":          "[package]\nname='shop'\nedition='2021'\n",
					"src/lib.rs":          "mod " + name + ";" + c.extra,
					"src/" + name + ".rs": c.entry,
					dir + c.middle:        "mod c;",
					dir + "b/c.rs":        "pub fn f() {}",
					dir + "c.rs":          "pub fn f() {} #[test] fn checks() { f() }",
				})
				want := map[string]resolve.LibraryRole{dir + "b/c.rs": c.child, dir + "c.rs": c.sibling}
				for _, tree := range trees {
					role, ok := want[tree.Path()]
					if !ok {
						continue
					}
					fn := functionNamed(tree.Root(), "f")
					if !fn.Valid() || scan.program.LibraryMember(fn) != role {
						t.Fatalf("%s: want helper with library role %v", tree.Path(), role)
					}
					if test, known := scan.TestCode(fn); test || known != (role == resolve.DefiniteLibrary) {
						t.Errorf("%s: test=%v known=%v for role %v", tree.Path(), test, known, role)
					}
					delete(want, tree.Path())
				}
				if len(want) != 0 {
					t.Fatal("missing files", want)
				}
			})
		}
	}
}
