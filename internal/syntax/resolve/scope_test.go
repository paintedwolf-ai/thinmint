package resolve

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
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

func TestVariableDeclarationsStayInOrder(t *testing.T) {
	const code = `def left(): pass
def right(): pass

def run(flag):
    action = left
    action()  # before
    if flag:
        action = right
    action()  # either
    action = right
    action()  # after
`
	p := project(t, nil, map[string]string{"a.py": code})
	wantIDs := []want{
		{"# after", "action", "a.py:2 function"},
		{"# either", "action", "unknown"},
		{"# before", "action", "a.py:1 function"},
	}
	expect(t, p, "a.py", wantIDs)
	first := p.Identity(at(t, p, "a.py", "# before", "action"))
	last := p.Identity(at(t, p, "a.py", "# after", "action"))
	if first.Binding == (Binding{}) || last.Binding != first.Binding {
		t.Fatalf("a new value changed the variable: %v, %v", first.Binding, last.Binding)
	}
}

func TestVariableSelectionLeavesScopeIntact(t *testing.T) {
	for _, kinds := range [][]declKind{{parameter, variable, variable}, {variable, function, variable}, {class, variable, function, constant}} {
		var s scope
		var values []*decl
		for _, kind := range kinds {
			d := &decl{name: "x", kind: kind}
			s.insert(d)
			if d.holdsValue() {
				values = append(values, d)
			}
		}
		f := file{scopes: map[syntax.Node]*scope{{}: &s}}
		original := slices.Clone(s.named("x"))
		for _, firstOnly := range []bool{true, false, true} {
			got := f.sameVariable(values[0], firstOnly)
			want := values
			if firstOnly {
				want = values[:1]
			}
			if !slices.Equal(got, want) {
				t.Fatalf("declarations %v, first only %t: got %v, want %v", kinds, firstOnly, got, want)
			}
			extended := append(got, &decl{})
			if len(extended) != len(want)+1 || !slices.Equal(s.named("x"), original) {
				t.Fatal("a filtered result or a later append changed its source scope")
			}
		}
	}
}

func TestFunctionBodyHoistsItsDeclarations(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, header := range []string{"function read(", "const read = ("} {
			t.Run(ext+"/"+header, func(t *testing.T) {
				close := ") {"
				if header == "const read = (" {
					close = ") => {"
				}
				signature := ""
				if ext != "js" {
					signature = "function price(n: number): number;\n"
				}
				path, lib := "shop."+ext, "catalog."+ext
				src := `import {price} from "./catalog"
price(1) //outer
` + header + `
  fallback = price(1) //default
` + close + `
  const a = price(1) //early
  ` + signature + `function price(n) { return n + 1 }
  return price(a) //late
}
price(2) //outside
`
				p := project(t, nil, map[string]string{path: src, lib: "export function price(n) {return n}"})
				var local syntax.Node
				for _, site := range []string{"//early", "//late", "//outer", "//default", "//outside"} {
					got := p.Identity(at(t, p, path, site, "price"))
					want := lib
					if site == "//early" || site == "//late" {
						want = path
					}
					if got.Outcome != Definite || got.Decl.Kind() != syntax.Function || got.Decl.Tree().Path() != want || !got.Decl.One(syntax.PartBody).Valid() {
						t.Errorf("%s resolved to %s, want implementation in %s", site, said(got), want)
					}
					if site == "//early" {
						local = got.Decl
					}
					if site == "//late" && local != got.Decl {
						t.Error("body calls selected different declarations")
					}
				}
			})
		}
	}
}

func TestParameterExpressionsDoNotSeeBody(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, pattern := range []string{"{fallback = price(1)}", "[fallback = price(1)]", "{cart: {fallback = price(1)}}", "{[price(1)]: fallback}"} {
			t.Run(ext+"/"+pattern, func(t *testing.T) {
				file, lib := "cart."+ext, "catalog."+ext
				src := `import {price} from "./catalog"
function direct(` + pattern + `) { //direct
  function price(n) { return n + 1 }
  return price(fallback) //body
}
const run = (` + pattern + `) => { //arrow
  function price(n) { return n + 1 }
  return price(fallback) //closure
}`
				p := project(t, nil, map[string]string{file: src, lib: "export function price(n) {return n}"})
				for _, site := range []string{"//direct", "//arrow", "//body", "//closure"} {
					got := p.Identity(at(t, p, file, site, "price"))
					want := lib
					if site == "//body" || site == "//closure" {
						want = file
					}
					if got.Outcome != Definite || got.Decl.Kind() != syntax.Function || got.Decl.Tree().Path() != want {
						t.Errorf("%s resolved to %s, want function in %s", site, said(got), want)
					}
				}
			})
		}
	}
}

func TestParameterDefaultsRespectPosition(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		file := "cart." + ext
		p := project(t, nil, map[string]string{file: `function price(n) {return n}
function before(price,
  {fallback = price(1)} //earlier
) { return fallback }
function after(
  {fallback = price(1)}, //later
  price = n => n
) { return fallback }`})
		if got := p.Identity(at(t, p, file, "//earlier", "price")); got.Outcome != Definite || got.Decl.Kind() != syntax.Parameter {
			t.Errorf("%s earlier parameter: %s", file, said(got))
		}
		if got := p.Identity(at(t, p, file, "//later", "price")); got.Outcome != Unknown {
			t.Errorf("%s later parameter: %s", file, said(got))
		}
	}
}

func TestPatternParameterBindingOrder(t *testing.T) {
	for _, ext := range []string{"js", "ts", "tsx"} {
		for _, tc := range []struct {
			pattern string
			ready   bool
		}{
			{"{amount, total = %s}", true},
			{"{total = %s, amount}", false},
			{"[amount, total = %s]", true},
			{"[total = %s, amount]", false},
			{"{amount, [%s]: total}", true},
			{"{[%s]: total, amount}", false},
			{"{item: {amount}, total = %s}", true},
			{"{amount = %s}", false},
			{"{amount} = %s", false},
			{"[{amount} = %s]", false},
		} {
			file := "cart." + ext
			pattern := fmt.Sprintf(tc.pattern, "\namount //use\n")
			src := "const amount = 1;\nfunction read(" + pattern + "){return amount //body\n}"
			p := project(t, nil, map[string]string{file: src})
			got := p.Identity(at(t, p, file, "//use", "amount"))
			body := p.Identity(at(t, p, file, "//body", "amount"))
			if body.Outcome != Definite || body.Decl.Kind() == syntax.Binding {
				t.Fatalf("%s %s: missing parameter in body: %s", file, tc.pattern, said(body))
			}
			if tc.ready && (got.Outcome != Definite || got.Decl != body.Decl) || !tc.ready && got.Outcome != Unknown {
				t.Errorf("%s %s: %s, ready %t", file, tc.pattern, said(got), tc.ready)
			}
		}
	}
}

func TestDeclarationSiteIdentity(t *testing.T) {
	// Distinct names can share a span in generated syntax.
	build := func() *syntax.Tree {
		root := st.N(syntax.Module, st.P(syntax.PartItems, st.Name("x"), st.Name("y"), st.Name("z")))
		tree, err := syntax.Build("same.py", st.Surface(t, "py"), "", root)
		if err != nil {
			t.Fatal(err)
		}
		return tree
	}
	tree := build()
	items := tree.Root().All(syntax.PartItems)
	foreign := build().Root().All(syntax.PartItems)[0]
	f := &file{tree: tree}
	put := func(n syntax.Node) *decl {
		d := &decl{from: tree.Root(), saidPos: tree.Position(n)}
		f.recordSite(d)
		return d
	}
	put(items[2])
	first := put(items[0])
	last := put(items[2])
	put(syntax.Node{})
	f.orderSites()
	allocs := testing.AllocsPerRun(20, func() {
		if f.saidAt(items[0]) != first || f.saidAt(items[2]) != last {
			t.Fatal("expected the last declaration at each distinct site")
		}
		if f.saidAt(items[1]) != nil || f.saidAt(foreign) != nil || f.saidAt(syntax.Node{}) != nil {
			t.Fatal("an unbound, foreign or absent name acquired a declaration")
		}
	})
	if allocs != 0 {
		t.Fatalf("site lookups allocated %v times", allocs)
	}
}

func TestDelayedDeclarationSites(t *testing.T) {
	for _, tc := range []struct{ statement, owner string }{
		{"nonlocal row", "outer"},
		{"pass", "inner"},
	} {
		trees, _ := parsed(t, map[string]string{"scope.py": fmt.Sprintf(`def outer():
    row = 1
    def inner():
        %s
        row = 2
        other = 3
    return inner
`, tc.statement)})
		f := newFile(trees[0])
		found := 0
		for _, n := range f.tree.Preorder() {
			if n.Kind() != syntax.Name || (n.Name() != "row" && n.Name() != "other") {
				continue
			}
			want := map[int]string{2: "outer", 5: tc.owner, 6: "inner"}[n.Span().Line]
			if want == "" {
				continue
			}
			d := f.saidAt(n)
			if d == nil || d.said() != n || d.home.Name() != want {
				t.Fatalf("%s line %d: missing declaration owned by %s", tc.statement, n.Span().Line, want)
			}
			found++
		}
		if found != 3 {
			t.Fatalf("%s: found %d assignment targets", tc.statement, found)
		}
	}
}

func TestReexportSite(t *testing.T) {
	trees, _ := parsed(t, map[string]string{"prices.js": "export {price as rate} from './store';"})
	f := newFile(trees[0])
	if len(f.exports) != 1 {
		t.Fatal("expected a single re-export")
	}
	for _, d := range f.exports {
		if f.saidAt(d.said()) != d || f.saidAt(d.from) != nil {
			t.Fatal("only the export entry should declare the name")
		}
	}
}
