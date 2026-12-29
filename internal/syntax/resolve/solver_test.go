package resolve

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Each write reads what the ones before it gave. The work for all names of such
// a file grows with their number, and an answer that takes too many others is
// unknown for that reason.
func TestManyWritesThatReadTheirVariable(t *testing.T) {
	t.Parallel()
	for name, w := range map[string]struct{ head, start string }{
		"of the tree":   {"class List:\n    def a(self): return self\n    def end(self): pass\n", "List()"},
		"stated result": {"class List:\n    def a(self) -> \"List\": return self\n    def end(self): pass\n", "List()"},
		"outside":       {"from lib import start\n", "start()"},
		"parameter":     {"", "given"},
	} {
		for how, write := range map[string]string{"in a row": "    x = x.a()\n", "conditional": "    if on:\n        x = x.a()\n"} {
			for _, many := range []int{80, 400} {
				t.Run(fmt.Sprintf("%s/%s/%d", name, how, many), func(t *testing.T) {
					t.Parallel()
					var b strings.Builder
					fmt.Fprintf(&b, "%sdef run(given, on):\n    x = %s\n", w.head, w.start)
					b.WriteString(strings.Repeat(write, many))
					b.WriteString("    x.end()  #1\n")
					p := project(t, nil, map[string]string{"t.py": b.String()})
					began := time.Now()
					id := p.Identity(at(t, p, "t.py", "#1", "x.end"))
					if got := said(id); got != "unknown" && got != "t.py:3 function" {
						t.Errorf("got %s", got)
					}
					last := time.Since(began)
					tree, _ := p.Tree("t.py")
					asked := 0
					for _, n := range written(tree.Root()) {
						q := p.query()
						q.identity(n)
						q.typ(n)
						asked += q.tries
					}
					if asked > 60*many {
						t.Errorf("%d writes took %d questions", many, asked)
					}
					t.Logf("the last name %v (%s), all of them %v, %d questions", last, id.Reason, time.Since(began), asked)
				})
			}
		}
	}
}

// Where the declaration fixes the type, what is written later is not asked.
func TestManyWritesOfAVariableWithOneType(t *testing.T) {
	t.Parallel()
	const head = "package m\n\ntype L struct{}\n\nfunc (l L) A() L { return l }\nfunc (l L) End() {}\nfunc F(on bool) {\n\tx := L{}\n"
	for how, write := range map[string]string{"in a row": "\tx = x.A()\n", "conditional": "\tif on {\n\t\tx = x.A()\n\t}\n"} {
		p := project(t, nil, map[string]string{"go.mod": "module ex.com/m\n", "a.go": head + strings.Repeat(write, 2000) + "\tx.End() //1\n}\n"})
		q := p.query()
		if id := q.identity(at(t, p, "a.go", "//1", "x.End")); said(id) != "a.go:6 function" || q.tries > 100 {
			t.Errorf("%s: got %s (%s) after %d questions", how, said(id), id.Reason, q.tries)
		}
	}
}

// A field can have the name of a function or type. What is given to the field is
// not asked for the function, however many places there are.
func TestManyWritesOfAFieldWithTheNameOfAFunction(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"Run", "Config"} {
		asked := map[int]int{}
		for _, many := range []int{20, 200} {
			files := map[string]string{
				"go.mod":    "module ex.com/m\n",
				"shop/a.go": "package shop\n\nfunc Run() {}\n\ntype Config struct{}\n\ntype Job struct{ Run func(); Config any }\n",
				"m/a.go":    "package m\n\nimport \"ex.com/m/shop\"\n\nvar _ = shop." + name + " //1\n",
			}
			for i := range many {
				files[fmt.Sprintf("m/w%d.go", i)] = fmt.Sprintf("package m\n\nimport \"ex.com/m/shop\"\n\nfunc f%d(j *shop.Job) { j.%s = nil }\n", i, name)
			}
			p := project(t, nil, files)
			q := p.query()
			if id := q.identity(at(t, p, "m/a.go", "//1", "shop."+name)); id.Outcome != Definite || len(id.Writes) > 0 {
				t.Errorf("%s: got %s with %d writes", name, said(id), len(id.Writes))
			}
			asked[many] = q.tries
		}
		if asked[200] != asked[20] {
			t.Errorf("%s: %d questions with 20 writes, %d with 200", name, asked[20], asked[200])
		}
	}
}

// written lists the names and members of a tree.
func written(n syntax.Node) (out []syntax.Node) {
	if n.Kind() == syntax.Name || n.Kind() == syntax.Member {
		out = append(out, n)
	}
	for _, c := range n.Children() {
		out = append(out, written(c)...)
	}
	return out
}

// An answer that takes too many questions is found out once, and what is inside
// it can still be asked.
func TestTooManyQuestionsAreAskedOnce(t *testing.T) {
	t.Parallel()
	const many = 3 * deepest
	var b strings.Builder
	b.WriteString("def f0(): pass\n")
	for i := range many {
		fmt.Fprintf(&b, "f%d = f%d\n", i+1, i)
	}
	fmt.Fprintf(&b, "f%d()  #1\nf3()  #2\n", many)
	p := project(t, nil, map[string]string{"t.py": b.String()})
	last := at(t, p, "t.py", "#1", fmt.Sprintf("f%d", many))
	first := p.query()
	if id := first.identity(last); id.Reason != tooMuch {
		t.Fatalf("got %s (%s)", said(id), id.Reason)
	}
	again := p.query()
	if id := again.identity(last); id.Reason != tooMuch || again.tries != 0 {
		t.Errorf("got %s (%s) after %d more questions", said(id), id.Reason, again.tries)
	}
	expect(t, p, "t.py", []want{{"#2", "f3", "t.py:1 function"}})
}

// What was asked before, and by how many at once, does not change an answer.
func TestAnswersDoNotDependOnTheOrder(t *testing.T) {
	t.Parallel()
	sources := map[string]map[string]string{
		"a circle of functions": {"t.py": `def a(n):
    if n: return b(n)
    return Tax()
def b(n):
    if n: return c(n)
    return a(n)
def c(n):
    x = a(n)
    x = x.same()
    return x or b(n)
class Tax:
    def same(self): return self
a(1).same()
b(1).same()
c(1).same()
`},
		"a circle of files": {
			"a.py": "from b import *\nfrom c import *\nprice()\ntax()\nrate\nlost\n",
			"b.py": "from c import *\nfrom a import *\ndef price(): return tax()\nrate\nlost\n",
			"c.py": "from a import *\nfrom elsewhere import *\ndef tax(): return price()\nrate = 1\nlost\nprice()\n",
			"t.py": "import a, b, c\na.price\nb.tax\nc.price\na.lost\nb.lost\nc.lost\na.rate\nb.rate\n",
		},
	}
	files, _ := filepath.Glob("testdata/*.cases")
	for _, file := range files {
		for _, s := range samples(t, file) {
			sources[filepath.Base(file)+" "+s.name] = s.files
		}
	}
	for name, files := range sources {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			trees, support := parsed(t, files)
			forward := asked(New(trees, support, nil, nil), trees, func(p *Program, all []syntax.Node, out []string) {
				for i, n := range all {
					out[i] = whole(p, n)
				}
			})
			backward := asked(New(trees, support, nil, nil), trees, func(p *Program, all []syntax.Node, out []string) {
				for i, n := range slices.Backward(all) {
					out[i] = whole(p, n)
				}
			})
			together := asked(New(trees, support, nil, nil), trees, func(p *Program, all []syntax.Node, out []string) {
				parallel(len(all), func(i int) { out[i] = whole(p, all[i]) })
			})
			for i := range forward {
				if forward[i] != backward[i] || forward[i] != together[i] {
					t.Errorf("forward %s\nbackward %s\ntogether %s", forward[i], backward[i], together[i])
				}
			}
		})
	}
}

func asked(p *Program, trees []*syntax.Tree, ask func(*Program, []syntax.Node, []string)) []string {
	var all []syntax.Node
	for _, tree := range trees {
		all = append(all, written(tree.Root())...)
	}
	out := make([]string, len(all))
	ask(p, all, out)
	return out
}

// whole describes everything that an answer says about a node and its type.
func whole(p *Program, n syntax.Node) string {
	line := func(n syntax.Node) string {
		if !n.Valid() {
			return "-"
		}
		return fmt.Sprintf("%s:%d:%d", n.Tree().Path(), n.Span().Line, n.Span().Column)
	}
	out := line(n)
	for _, id := range []Identity{p.Identity(n), p.Type(n)} {
		var more []string
		for _, a := range id.Assumed {
			more = append(more, fmt.Sprintf("%s %s %s", a.Reason, a.Name, line(a.At)))
		}
		for _, c := range id.Candidates {
			more = append(more, line(c))
		}
		for _, w := range id.Writes {
			more = append(more, "write "+line(w))
		}
		for _, r := range id.routes() {
			more = append(more, "route "+id.style.write(r))
		}
		slices.Sort(more)
		out += fmt.Sprintf("; %d %s %s %q %s.%s %v", id.Outcome, line(id.Decl), id.FullName(), id.Reason, line(id.Binding.Scope), id.Binding.Name, more)
	}
	return out
}

// Where files pass on each other's names, a guess that lacked an assumption is
// not the last word.
func TestAssumptionsComeRoundACircle(t *testing.T) {
	t.Parallel()
	n := func(name string) Identity { return Identity{Outcome: External, Members: []string{name}} }
	leans := n("x").assuming([]Assumption{{Reason: ImportSupplies, Name: "x"}})
	if n("x").equal(leans) || !leans.equal(leans) || leans.equal(n("y").assuming(leans.Assumed)) {
		t.Error("an answer without an assumption passes for one with it")
	}
	p := project(t, nil, map[string]string{
		"a.py": "from b import *\nrate  #1\nown  #2\n",
		"b.py": "from a import *\nfrom elsewhere import *\nrate  #1\nown  #2\ndef own(): pass\n",
		"t.py": "import a, b\na.rate  #1\nb.rate  #2\na.own  #3\n",
	})
	expect(t, p, "a.py", []want{{"#1", "rate", "external elsewhere.rate assumed"}, {"#2", "own", "b.py:5 function"}})
	expect(t, p, "b.py", []want{{"#1", "rate", "external elsewhere.rate assumed"}})
	expect(t, p, "t.py", []want{{"#1", "a.rate", "external elsewhere.rate assumed"}, {"#2", "b.rate", "external elsewhere.rate assumed"}, {"#3", "a.own", "b.py:5 function"}})
}

// A class that many ways lead to is visited once.
func TestClassesWithSharedBases(t *testing.T) {
	t.Parallel()
	const levels = 40
	var py, golang strings.Builder
	py.WriteString("class A0:\n    def end(self): pass\nclass B0:\n    def end(self): pass\n")
	golang.WriteString("package m\n\ntype A0 struct{ End int }\n\ntype B0 struct{}\n\n")
	for i := range levels {
		for _, name := range []string{"A", "B"} {
			fmt.Fprintf(&py, "class %s%d(A%d, B%d): pass\n", name, i+1, i, i)
			fmt.Fprintf(&golang, "type %s%d struct {\n\tA%d\n\tB%d\n}\n\n", name, i+1, i, i)
		}
	}
	fmt.Fprintf(&py, "A%d().end()  #1\nA%d().gone()  #2\n", levels, levels)
	golang.WriteString("func F(a A1) {\n\t_ = a.End //1\n\t_ = a.Gone //2\n}\n")
	p := project(t, nil, map[string]string{"t.py": py.String(), "go.mod": "module ex.com/m\n", "a.go": golang.String()})
	for _, class := range []string{"t.py", "a.go"} {
		tree, _ := p.Tree(class)
		checked := 0
		for _, n := range tree.Root().Children() {
			if n.Kind() == syntax.Class && n.Name() == fmt.Sprintf("A%d", levels) {
				checked++
				if classes, _, _ := p.Lineage(n); len(classes) != 2*levels+1 {
					t.Errorf("%s: %d classes", class, len(classes))
				}
			}
		}
		if checked != 1 {
			t.Errorf("%s: checked %d classes named A%d, want 1", class, checked, levels)
		}
	}
	expect(t, p, "t.py", []want{{"#1", fmt.Sprintf("A%d().end", levels), "t.py:2 function"}, {"#2", fmt.Sprintf("A%d().gone", levels), "unknown"}})
	expect(t, p, "a.go", []want{{"//1", "a.End", "a.go:3 field"}, {"//2", "a.Gone", "unknown"}})
}

func TestLineageSeparatesLocalAndOutsideBases(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		source string
		local  bool
	}{
		{"class Added: pass", true},
		{"def Added(): pass", false},
	} {
		t.Run(tc.source, func(t *testing.T) {
			p := project(t, nil, map[string]string{"m.py": `from library import Outer
class Root: pass
` + tc.source + `
class Child(Root, Outer, Added): pass
Child()  #1
`})
			child := p.Identity(at(t, p, "m.py", "#1", "Child")).Decl
			for range 2 {
				classes, outside, _ := p.Lineage(child)
				if len(classes) < 2 || classes[0] != child || classes[1].Name() != "Root" {
					t.Fatalf("local classes: %v", classes)
				}
				if len(outside) == 0 || outside[0].Outcome != External || outside[0].FullName() != "library.Outer" || outside[0].At.One(syntax.PartName).Name() != "Outer" {
					t.Fatalf("external base: %v", outside)
				}
				if tc.local {
					if len(classes) != 3 || classes[2].Name() != "Added" || len(outside) != 1 {
						t.Fatalf("local base: %v, outside %v", classes, outside)
					}
				} else if len(classes) != 2 || len(outside) != 2 || outside[1].At.One(syntax.PartName).Name() != "Added" || outside[1].Outcome != Unknown || outside[1].Reason == "" {
					t.Fatalf("unresolved base: %v, outside %v", classes, outside)
				}
				outside[0].Identity = Identity{} // the caller owns this copy
			}
		})
	}
}

// A call near the limit may not have room to check every earlier module.
// Neither a remembered answer nor a subsequent root can borrow that budget.
func TestTextualMacroFanout(t *testing.T) {
	const many = 256
	var modules strings.Builder
	for i := range many {
		fmt.Fprintf(&modules, "#[macro_use] mod scope%d {}\n", i)
	}
	modules.WriteString("fn first() { assert_eq!(1, 1); } //1\nfn other() { assert_eq!(2, 2); } //2\n")
	for _, warm := range []bool{false, true} {
		p := project(t, nil, map[string]string{"src/lib.rs": modules.String()})
		first := at(t, p, "src/lib.rs", "//1", "assert_eq")
		other := at(t, p, "src/lib.rs", "//2", "assert_eq")
		q := p.query()
		if warm && q.identity(first).FullName() != "std::assert_eq" {
			t.Fatal("the independent call should resolve")
		}
		id := solve(q.solver, ask{first.Tree().Root(), false}, unknown(itsOwn), func() Identity {
			q.count(longest - many)
			return q.identity(first)
		})
		if id.Outcome != Unknown || id.Reason != tooMuch {
			t.Errorf("warm %v: expected work limit, got %+v", warm, id)
		}
		if got := q.identity(other); got.FullName() != "std::assert_eq" {
			t.Errorf("warm %v: next root lost the standard assertion: %+v", warm, got)
		}
	}
}
