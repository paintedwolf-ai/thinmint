package resolve

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// An import can stop anywhere in a path, so the place where it stops says
// nothing about what the name refers to.
func TestInComparesFullPaths(t *testing.T) {
	t.Parallel()
	dotted := style{separator: "."}
	patch := Identity{Outcome: External, Module: "unittest.mock", Members: []string{"patch"}, style: dotted}
	longer := Identity{Outcome: External, Module: "unittest", Members: []string{"mock", "patch"}, style: dotted}
	for _, c := range []struct {
		name   string
		id     Identity
		module string
		want   []string
		in     bool
	}{
		{"the import names the module", patch, "unittest.mock", []string{"patch"}, true},
		{"the import stops above the module", longer, "unittest.mock", []string{"patch"}, true},
		{"the module is above the import", patch, "unittest", nil, false},
		{"a name that only starts the same", longer, "unittest.mo", nil, false},
		{"nothing is known", Identity{Reason: "a parameter"}, "unittest", nil, false},
	} {
		got, in := c.id.In(c.module)
		if in != c.in || !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q %t", c.name, got, in)
		}
	}
	if patch.FullName() != longer.FullName() {
		t.Errorf("full names: %s, %s", patch.FullName(), longer.FullName())
	}
}

// Local declarations retain their full names and reexports. A project's own
// package that only ends the same is another one.
func TestDeclarationsHaveFullNames(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"go.mod":                    "module example.com/shop\n",
		"testing/t.go":              "package testing\n\ntype T struct{}\n\nfunc (T) Run() {}\n\nfunc Short() bool { return true }\n",
		"vendor/lib.org/check/c.go": "package check\n\nfunc Equal(a, b int) { local := a; _ = local }\n",
		"a.go": `package shop

import (
	"example.com/shop/testing"
	"lib.org/check"
)

func use(t testing.T) {
	testing.Short() //1
	t.Run() //2
	check.Equal(1, 2) //3
	local := 1
	_ = local //4
}
`,
		"pytest/__init__.py":  "from _pytest.raises import raises\n",
		"_pytest/__init__.py": "",
		"_pytest/raises.py":   "class Info:\n    def match(self):\n        pass\n\ndef raises():\n    pass\n",
		"shop/__init__.py":    "",
		"shop/mock.py":        "def patch():\n    pass\n",
		"tests/mock.py":       "def patch():\n    pass\n",
		"tests/test_a.py": `import pytest
import mock
from shop import mock as ours
from _pytest.raises import Info

pytest.raises()  #1
mock.patch()  #2
ours.patch()  #3
Info.match  #4
`,
	})
	for _, c := range []struct {
		file, mark, text, module string
		want                     string
		assumed                  bool
	}{
		{"a.go", "//1", "testing.Short", "example.com/shop/testing", "Short", false},
		{"a.go", "//1", "testing.Short", "testing", "", false},
		{"a.go", "//2", "t.Run", "example.com/shop/testing", "T.Run", false},
		{"a.go", "//3", "check.Equal", "lib.org/check", "Equal", false},
		{"a.go", "//4", "local", "example.com/shop", "", false},
		{"tests/test_a.py", "#1", "pytest.raises", "pytest", "raises", false},
		{"tests/test_a.py", "#1", "pytest.raises", "_pytest.raises", "raises", false},
		{"tests/test_a.py", "#2", "mock.patch", "mock", "patch", true},
		{"tests/test_a.py", "#3", "ours.patch", "shop.mock", "patch", false},
		{"tests/test_a.py", "#3", "ours.patch", "mock", "", false},
		{"tests/test_a.py", "#4", "Info.match", "_pytest.raises", "Info.match", false},
	} {
		id := p.Identity(at(t, p, c.file, c.mark, c.text))
		names, in := id.In(c.module)
		if id.Outcome != Definite || in != (c.want != "") || strings.Join(names, ".") != c.want || c.assumed != (len(id.Placed) > 0) {
			t.Errorf("%s %s in %s: got %q %t %s, placed %v (%s)", c.file, c.text, c.module, names, in, said(id), id.Placed, id.Reason)
		}
	}
}

func TestImplicitNameResolution(t *testing.T) {
	t.Parallel()
	p := project(t, rows{"": {"pick", "fallback"}}, map[string]string{"client.py": "pass\n"})
	tree, _ := p.Tree("client.py")
	for _, sep := range []string{".", "::", "∙:"} {
		rules := tree.Surface().Rules
		rules.NamePath.Separator = sep
		rules.ImportImplicit = language.Implicit{
			Modules: []string{"global"},
			Ambient: []string{
				"first" + sep + "unpick", "middle" + sep + sep + "pick" + sep,
				"last" + sep + "pick", "global", "absent", "other" + sep + "λ",
			},
		}
		rules.ValueNullName = "global" + sep + "absent"
		f := &file{tree: tree, rules: &rules}
		for _, c := range []struct {
			name, module string
			members      []string
			null         bool
		}{
			{"pick", "middle", []string{"pick"}, false},
			{"global", "global", nil, false},
			{"absent", "global", []string{"absent"}, true},
			{"λ", "other", []string{"λ"}, false},
			{"fallback", "", []string{"fallback"}, false},
		} {
			got, ok := p.implicit(f, c.name)
			want := Binding{Module: c.module, Name: c.name}
			if !ok || got.Outcome != External || got.Binding != want || got.Module != c.module ||
				!slices.Equal(got.Members, c.members) || (got.flags&flagAmbientNull != 0) != c.null {
				t.Errorf("separator %q, %q: got %+v, %t", sep, c.name, got, ok)
			}
		}
		for _, miss := range []string{"ick", "first", "middle" + sep + "pick"} {
			if got, ok := p.implicit(f, miss); ok {
				t.Errorf("separator %q, %q unexpectedly resolved to %+v", sep, miss, got)
			}
		}
	}
}

func TestImplicitMissCost(t *testing.T) {
	p := New(nil, nil, nil, nil)
	for _, surface := range language.Surfaces() {
		f := &file{rules: &surface.Rules}
		var found bool
		allocs := testing.AllocsPerRun(20, func() {
			_, found = p.implicit(f, "missingAmbientName")
		})
		if found || allocs != 0 {
			t.Errorf("%s: missing name resolved %t, allocations per lookup %.1f", surface.Name, found, allocs)
		}
	}
}

func TestFinalNameComponent(t *testing.T) {
	t.Parallel()
	for _, sep := range []string{".", "::", "∙:"} {
		s := style{separator: sep}
		for _, c := range []struct{ name, want string }{
			{"", ""},
			{sep + sep, ""},
			{"Cart", "Cart"},
			{sep + "Cart" + sep, "Cart"},
			{"shop" + sep + sep + "λ" + sep, "λ"},
		} {
			if got := s.lastComponent(c.name); got != c.want {
				t.Errorf("separator %q, %q ended in %q, want %q", sep, c.name, got, c.want)
			}
		}
	}
}

func TestExtensionKeyCost(t *testing.T) {
	for _, surface := range language.Surfaces() {
		f := &file{rules: &surface.Rules}
		name := "shop" + surface.Rules.NamePath.Separator + "Cart"
		var key string
		allocs := testing.AllocsPerRun(20, func() {
			key = f.style().lastComponent(name)
		})
		if key != "Cart" || allocs != 0 {
			t.Errorf("%s: extension key %q, allocations per lookup %.1f", surface.Name, key, allocs)
		}
	}
}

func TestRustHolderEvidence(t *testing.T) {
	t.Parallel()
	const box, arc = "std::boxed::Box", "std::sync::Arc"
	for typ, want := range map[string][]string{
		"A":           nil,
		"Box<A>":      {box},
		"Arc<A>":      {arc},
		"Box<Arc<A>>": {box, arc},
		"Arc<Box<A>>": {arc, box},
		"Box<Box<A>>": {box, box},
	} {
		t.Run(typ, func(t *testing.T) {
			const file = "src/lib.rs"
			src := "use std::sync::Arc;\nstruct A;\nimpl A { fn go(&self) {} }\nfn run(a: " + typ + ") { a.go(); } //use\n"
			p := project(t, nil, map[string]string{file: src})
			member := at(t, p, file, "//use", "a.go")
			id := p.Identity(member)
			if id.Outcome != Definite || id.Decl.Name() != "go" || len(id.Assumed) != len(want) {
				t.Fatalf("resolved %s with %v", said(id), id.Assumed)
			}
			for i, name := range want {
				a := id.Assumed[i]
				if a.Reason != HolderLacks || a.Name != name || a.At.Tree() != member.Tree() || a.At.Tree().Source(a.At.Span()) != typ {
					t.Errorf("layer %d: got %+v, want %s at %s", i, a, name, typ)
				}
				_, inner, _ := strings.Cut(typ, "<")
				typ = strings.TrimSuffix(inner, ">")
			}
		})
	}
}

func TestRustInherentModuleAccess(t *testing.T) {
	t.Parallel()
	const root = "src/lib.rs"
	for _, c := range []struct {
		name, visibility, caller, importPath string
		visible                              bool
	}{
		{"child", "", "src/data/child.rs", "super::A", true},
		{"sibling", "", "src/client.rs", "super::data::A", false},
		{"same crate", "pub(crate)", "src/client.rs", "super::data::A", true},
		{"other crate", "pub(crate)", "tests/case.rs", "shop::data::A", false},
		{"public", "pub", "tests/case.rs", "shop::data::A", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			files := map[string]string{
				"Cargo.toml":  "[package]\nname='shop'\nversion='0.1.0'\nedition='2021'\n",
				root:          "pub mod data;\n",
				"src/data.rs": "pub struct A {}\nimpl A { " + c.visibility + " fn verify(&self) {} }\n",
				c.caller:      "use " + c.importPath + " as Item;\ntrait Check { fn verify(&self); }\nimpl<T> Check for T { fn verify(&self) {} }\nfn run() { let a = Item {}; a.verify(); } //use\n",
			}
			switch c.caller {
			case "src/data/child.rs":
				files["src/data.rs"] += "mod child;\n"
			case "src/client.rs":
				files[root] += "mod client;\n"
			}
			p := project(t, nil, files)
			call := at(t, p, c.caller, "//use", "a.verify")
			id := p.Identity(call)
			bodies, complete, _ := p.Functions(call)
			if c.visible {
				if said(id) != "data.rs:2 function" || !complete || len(bodies) != 1 || bodies[0] != id.Decl {
					t.Fatalf("wanted the inherent method, got %s and %v (complete %v)", said(id), bodies, complete)
				}
			} else if id.Outcome != Unknown || complete {
				t.Fatalf("wanted open dispatch, got %s and %v (complete %v)", said(id), bodies, complete)
			}
		})
	}
}
