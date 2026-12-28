package resolve

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestDeclarationGroups(t *testing.T) {
	for _, extra := range []int{0, 5, 6, 30} {
		t.Run(fmt.Sprint(extra), func(t *testing.T) {
			var s scope
			first, next, other := &decl{name: "a"}, &decl{name: "a"}, &decl{name: "z"}
			s.insert(first)
			s.insert(other)
			for i := range extra {
				s.insert(&decl{name: fmt.Sprint(i)})
			}
			s.insert(next)
			if !slices.Equal(s.named("a"), []*decl{first, next}) {
				t.Fatal("another declaration changed the order of a")
			}
			s.remove(func(d *decl) bool { return d == first })
			module := &decl{name: "m", kind: imported}
			s.insert(module)
			s.rename(module, "a")
			if !slices.Equal(s.named("a"), []*decl{next, module}) || len(s.named("m")) != 0 {
				t.Fatal("rename lost a declaration or left a stale name")
			}
			s.rename(module, "lib")
			s.remove(func(d *decl) bool { return d == next })
			if len(s.named("a")) != 0 || !slices.Equal(s.named("lib"), []*decl{module}) || !slices.Equal(s.named("z"), []*decl{other}) {
				t.Fatal("pruning a affected an independent name")
			}
		})
	}
}

// Adding independent parameters cannot expose a shadowed declaration.
func TestParameterShadowsOuterName(t *testing.T) {
	for file, c := range map[string]struct{ src, suffix, mark string }{
		"a.go":  {"package a\nvar price int\nfunc read(price int%s) int {\nreturn price //use\n}", " int", "//use"},
		"a.py":  {"price = 0\ndef read(price%s):\n    return price #use\n", "", "#use"},
		"a.rs":  {"fn price() {}\nfn read(price: i32%s) -> i32 {\nprice //use\n}", ": i32", "//use"},
		"a.js":  {"let price = 0;\nfunction read(price%s) {\nreturn price; //use\n}", "", "//use"},
		"a.ts":  {"let price = 0;\nfunction read(price: number%s) {\nreturn price; //use\n}", ": number", "//use"},
		"a.tsx": {"let price = 0;\nfunction read(price: number%s) {\nreturn price; //use\n}", ": number", "//use"},
	} {
		t.Run(file, func(t *testing.T) {
			for _, count := range []int{0, 7, 8} {
				var more strings.Builder
				for i := range count {
					fmt.Fprintf(&more, ", x%d%s", i, c.suffix)
				}
				p := project(t, nil, map[string]string{file: fmt.Sprintf(c.src, more.String())})
				got := p.Identity(at(t, p, file, c.mark, "price"))
				if got.Outcome != Definite || got.Decl.Kind() != syntax.Parameter {
					t.Errorf("with %d others: got %s, want the parameter", count, said(got))
				}
			}
		})
	}
}
