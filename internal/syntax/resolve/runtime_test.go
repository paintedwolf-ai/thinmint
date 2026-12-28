package resolve

import (
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

type runs struct {
	mark, text string
	fns        string
	complete   bool
}

func expectRuns(t *testing.T, p *Program, file string, wants []runs) {
	t.Helper()
	for _, w := range wants {
		fns, complete, _ := p.Functions(at(t, p, file, w.mark, w.text))
		var got []string
		for _, fn := range fns {
			got = append(got, said(Identity{Outcome: Definite, Decl: fn}))
		}
		if strings.Join(got, ", ") != w.fns || complete != w.complete {
			t.Errorf("%s %s %s runs %q, complete %v; want %q, %v", file, w.mark, w.text, got, complete, w.fns, w.complete)
		}
	}
}

// The class that an object is known to have decides which methods can run.
func TestFunctionsByTheClassOfAnObject(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"t.py": `from other import Outer
class A:
    def go(self): pass
    def stay(self): pass
    def t(self):
        self.go()  #1
        self.stay()  #2
class B(A):
    def go(self): pass
class C(Outer):
    def go(self): pass
def f(a: A):
    a.go()  #3
    made = A()
    made.go()  #4
    C().go()  #5
    A.go(made)  #6
`,
		"a.go": `package m

type S interface{ Get() }
type M struct{}
func (M) Get() {}
type E struct{ M }
func F(s S, m M, e E) {
	s.Get() //1
	m.Get() //2
	e.Get() //3
}
`,
		"go.mod": "module ex.com/m\n",
	})
	expectRuns(t, p, "t.py", []runs{
		{"#1", "self.go", "t.py:3 function, t.py:9 function", true},
		{"#2", "self.stay", "t.py:4 function", true},
		{"#3", "a.go", "t.py:3 function, t.py:9 function", false},
		{"#4", "made.go", "t.py:3 function", true},
		{"#6", "A.go", "t.py:3 function", true},
	})
	expectRuns(t, p, "a.go", []runs{
		{"//1", "s.Get", "", false},
		{"//2", "m.Get", "a.go:5 function", true},
		{"//3", "e.Get", "a.go:5 function", true},
	})
}

// What an annotation in the tree returns is read. One outside is assumed to
// give back what it marks, unless a table lists it.
func TestAnnotationsCanReplace(t *testing.T) {
	t.Parallel()
	p := project(t, rows{"pytest": {"fixture"}}, map[string]string{"t.py": `import pytest
import tools
def other(): pass
def same(f):
    f.seen = True
    return f
def swap(f): return other
def wrap(f):
    def inner(): return f()
    return inner
@same
def a(): pass
@swap
def b(): pass
@wrap
def c(): pass
@tools.cached
def d(): pass
@pytest.fixture
def e(): pass
class P:
    @staticmethod
    def s(): pass
    @property
    def v(self): pass
    @v.setter
    def v(self, x): pass
a()  #1
b()  #2
c()  #3
d()  #4
e()  #5
P.s()  #6
`})
	expect(t, p, "t.py", []want{
		{"#1", "a", "t.py:12 function"},
		{"#2", "b", "t.py:3 function"},
		{"#3", "c", "t.py:16 function assumed"},
		{"#4", "d", "t.py:18 function assumed"},
		{"#5", "e", "t.py:20 function"},
		{"#6", "P.s", "t.py:23 function"},
	})
	expectRuns(t, p, "t.py", []runs{
		{"#1", "a", "t.py:12 function", true},
		{"#3", "c", "t.py:16 function", false},
		{"#5", "e", "t.py:20 function", true},
	})
}

func TestTypesOfMadeObjects(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"t.py": `class C:
    def __new__(cls):
        return super().__new__(cls)
    def __enter__(self): return self
    def go(self): pass
class N:
    def go(self): pass
class D(C):
    def go(self): pass
class Odd:
    def __enter__(self): return make()
with C() as c: c  #1
with D() as d: d  #2
with N() as n: n  #3
with Odd() as o: o  #4
C()
`,
		"a.go": `package m

type Shop struct{}
type Other struct{}
func F() {
	a := new(Shop)
	b := &Shop{}
	_ = a //1
	_ = b //2
	{
		new := func(s *Shop) *Other { return nil }
		c := new(a)
		_ = c //3
	}
}
`,
		"b.go":   "package m\nfunc G() {\n\td := make([]int, 1)\n\t_ = d //1\n}\n",
		"go.mod": "module ex.com/m\n",
	})
	for _, c := range []struct{ file, mark, text, is string }{
		{"t.py", "#1", "c", "t.py:1 class"},
		{"t.py", "#2", "d", "t.py:8 class"},
		{"t.py", "#3", "n", "unknown"},
		{"t.py", "#4", "o", "unknown"},
		{"a.go", "//1", "a", "a.go:3 class"},
		{"a.go", "//2", "b", "a.go:3 class"},
		{"a.go", "//3", "c", "unknown"},
		{"b.go", "//1", "d", "unknown"},
	} {
		if got := said(p.Type(at(t, p, c.file, c.mark, c.text))); got != c.is {
			t.Errorf("%s %s: the type of %s is %s, want %s", c.file, c.mark, c.text, got, c.is)
		}
	}
}

// A name that only code which may not run declares is that declaration if it
// is anything. The answer says what it relies on.
func TestDeclaredOnlyIfTheCodeRan(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"t.py": `import sys
if sys.argv:
    def h(): pass
def k(): pass
h()  #1
k()  #2
`})
	expect(t, p, "t.py", []want{
		{"#1", "h", "t.py:3 function assumed"},
		{"#2", "k", "t.py:4 function"},
	})
	if id := p.Identity(at(t, p, "t.py", "#1", "h")); len(id.Assumed) != 1 || id.Assumed[0].Reason != CodeRan || id.Assumed[0].At.Kind() != syntax.Function {
		t.Errorf("the assumption is %v", id.Assumed)
	}
}

// A function that computes the names of a module answers a read through the
// module, and not one inside it. A table that code writes answers both.
func TestNamesInsideAModuleThatComputesSome(t *testing.T) {
	t.Parallel()
	const guarded = "from typing import TYPE_CHECKING\nif TYPE_CHECKING:\n    from shop import Cart\n"
	const reads = "def pay(cart: Cart):\n    cart.total()  #1\n    gone()  #2\n"
	p := project(t, nil, map[string]string{
		"shop.py":     "class Cart:\n    def total(self): pass\n",
		"computes.py": guarded + "def __getattr__(name): return name\n" + reads,
		"writes.py":   guarded + "for name in ['x']: globals()[name] = 1\n" + reads,
		"plain.py":    guarded + reads,
		"t.py":        "import computes, plain\ncomputes.gone()  #3\nplain.gone()  #4\n",
	})
	for _, file := range []string{"computes.py", "plain.py"} {
		expect(t, p, file, []want{{"#1", "cart.total", "shop.py:2 function assumed"}})
	}
	expect(t, p, "writes.py", []want{{"#1", "cart.total", "unknown"}})
	for _, w := range []struct{ file, mark, text, reason string }{
		{"computes.py", "#2", "gone", undeclared}, {"plain.py", "#2", "gone", undeclared}, {"writes.py", "#2", "gone", unsure},
		{"t.py", "#3", "computes.gone", unsure}, {"t.py", "#4", "plain.gone", absent},
	} {
		if id := p.Identity(at(t, p, w.file, w.mark, w.text)); id.Outcome != Unknown || id.Reason != w.reason {
			t.Errorf("%s %s: got %s (%s), want unknown (%s)", w.file, w.text, said(id), id.Reason, w.reason)
		}
	}
}

// A module that writes the table of its names can bring any name with a
// wildcard import. One that it nowhere names is assumed not to come from there. A
// name that it gives only if some code ran does not replace an earlier one.
func TestLaterImportOfAFileThatCanHoldAnyName(t *testing.T) {
	t.Parallel()
	const dynamic = "def __getattr__(name): return name\n"
	const table = "for key in found: globals()[key] = found[key]\n"
	later := map[string]string{
		"silent":   dynamic,
		"through":  "from silent import *\n",
		"computes": dynamic,
		"writes":   table,
		"branch":   dynamic + "if key:\n    def sort(): pass\n",
		"tried":    dynamic + "try:\n    from fast import sort\nexcept ImportError: pass\n",
		"inside":   dynamic + "def fill():\n    global sort\n    sort = key\n",
		"deletes":  dynamic + "del sort\n",
		"text":     table + "globals()['sort'] = key\n",
		"label":    table + "globals().update(sort=key)\n",
		"runs":     table + "exec('def sort(): pass')\n",
		"passes":   "from branch import *\n" + dynamic,
		"unread":   "from elsewhere import *\n" + dynamic,
		"set_from": dynamic,
		"listed":   "__all__ = ['other']\n" + table,
		"sure":     "def sort(): pass\n",
		"onward":   "from sure import *\n",
		"may":      "if len:\n    def sort(): pass\n",
		"may_try":  "try:\n    from fast import sort\nexcept ImportError: pass\n",
		"may_pass": "from may import *\n",
		"may_load": "if len:\n    from sure import *\n",
	}
	files := map[string]string{"sets.py": "import set_from\nset_from.sort = len\n"}
	for name, text := range later {
		files[name+".py"] = text
		files["t_"+name+".py"] = "import math\ndef sort(): pass\nfrom " + name + " import *\nsort()  #1\nmath.prod()  #2\n"
	}
	files["other.py"] = "import t_silent, t_branch\nt_silent.sort()  #1\nt_branch.sort()  #2\n"
	files["maybe.py"] = "import sys\nif sys.argv:\n    def sort(): pass\nelse:\n    from fast import sort\nfrom silent import *\nsort()  #1\n"
	files["own.py"] = "import math\nfrom silent import *\ndef sort(): pass\nsort()  #1\n"
	files["asks.py"] = "def sort(): pass\nfrom silent import *\ndef __getattr__(name): return name\n"
	files["reads.py"] = "import asks\nasks.sort()  #1\nasks.gone()  #2\n"
	p := project(t, nil, files)
	own := func(name, more string) string { return "t_" + name + ".py:2 function" + more }
	for name := range later {
		file := "t_" + name + ".py"
		switch name {
		case "silent", "through", "computes":
			expect(t, p, file, []want{{"#1", "sort", own(name, " assumed")}, {"#2", "math.prod", "external math.prod assumed"}})
			for _, a := range p.Identity(at(t, p, file, "#1", "sort")).Assumed {
				if a.Reason != ImportLacks || a.Name != "sort" || a.At.Kind() != syntax.Import {
					t.Errorf("%s: the assumption is %v", file, a)
				}
			}
		case "listed":
			expect(t, p, file, []want{{"#1", "sort", own(name, "")}, {"#2", "math.prod", "external math.prod"}})
		case "sure":
			expect(t, p, file, []want{{"#1", "sort", "sure.py:1 function"}, {"#2", "math.prod", "external math.prod"}})
		case "onward":
			expect(t, p, file, []want{{"#1", "sort", "sure.py:1 function"}})
		default:
			expect(t, p, file, []want{{"#1", "sort", "unknown"}})
		}
	}
	expect(t, p, "other.py", []want{{"#1", "t_silent.sort", own("silent", " assumed")}, {"#2", "t_branch.sort", "unknown"}})
	expect(t, p, "reads.py", []want{{"#1", "asks.sort", "asks.py:1 function assumed"}, {"#2", "asks.gone", "unknown"}})
	expect(t, p, "maybe.py", []want{{"#1", "sort", "unknown"}})
	expect(t, p, "own.py", []want{{"#1", "sort", "own.py:3 function"}})
}

func TestVariablesThatTheProjectRewrites(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"prod.py": "state = 1\nplain = 1\nfrom_out = 1\nat_load = 1\nat_load = 2\nloose = 1\nother = 1\ndef advance():\n    global state\n    state = 2\n    plain = 3\n",
		"uses.py": "import prod, lib, sys\nprod.at_load = 3\nclass Box: pass\ndef go(any, box: Box):\n    prod.from_out = 2\n    sys.stdout = any\n    any.loose = 2\n    box.other = 2\n",
		"peer.py": "state = 1\n",
		"t.py":    "import prod, peer, sys\nprod.state  #1\nprod.plain  #2\nprod.from_out  #3\nprod.at_load  #4\nprod.loose  #5\nprod.other  #6\nsys.stdout  #7\nsys.stderr  #8\npeer.state  #9\n",
	})
	peer := p.Identity(at(t, p, "t.py", "#9", "peer.state"))
	prod := p.Identity(at(t, p, "t.py", "#1", "prod.state"))
	tree, _ := p.Tree("peer.py")
	want := Binding{Scope: tree.Root(), Name: "state"}
	if peer.Outcome != Definite || peer.Decl.Tree() != tree || peer.Binding != want || peer.Binding == prod.Binding {
		t.Errorf("peer.state must resolve to its own declaration, got %s", said(peer))
	}
	for _, c := range []struct {
		mark, text string
		want       bool
	}{
		{"#1", "prod.state", true}, {"#2", "prod.plain", false}, {"#3", "prod.from_out", true}, {"#4", "prod.at_load", false},
		{"#5", "prod.loose", true}, {"#6", "prod.other", false}, {"#7", "sys.stdout", true}, {"#8", "sys.stderr", false},
		{"#9", "peer.state", false},
	} {
		if b := p.Identity(at(t, p, "t.py", c.mark, c.text)).Binding; p.Rewritten(b) != c.want {
			t.Errorf("%s (%s %s): got %v, want %v", c.text, b.Module, b.Name, !c.want, c.want)
		}
	}
}

func TestKeysOfLiterals(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"a.go": `package m

import "net/http"

var limit, one = 3, 1
type C struct{ limit int }
type M map[string]int
type L []C
var a = map[int]C{one: {limit: 1}} //1
var b = map[C]int{{limit: 1}: one} //2
var c = [4]int{limit: 2} //3
var d = L{{limit: 1}} //4
var e = http.Client{Timeout: 1} //5
var f = http.Header{limit: nil} //6
var g = struct{ limit int }{limit: 1} //7
`, "go.mod": "module ex.com/m\n"})
	expect(t, p, "a.go", []want{
		{"//1", "one", "a.go:5 name"},
		{"//1", "limit", "a.go:6 field"},
		{"//2", "limit", "a.go:6 field"},
		{"//3", "limit", "a.go:5 name"},
		{"//4", "limit", "a.go:6 field"},
		{"//5", "Timeout", "external net/http.Client.Timeout"},
		{"//6", "limit", "unknown"},
		{"//7", "limit", "a.go:15 field"},
	})
}

func TestAliasLiteralShape(t *testing.T) {
	p := project(t, nil, map[string]string{
		"go.mod": "module example.com/shop\n",
		"cfg/types.go": `package cfg
type Map = map[string]bool
type Row = struct{Key bool}
type Pair [2]bool
type Ptr = *Pair
type Indirect = Ptr
`,
		"a.go": `package shop
import "example.com/shop/cfg"
const Key = "skip"
var a = cfg.Map{Key:true} //1
var b = []cfg.Row{{Key:true}} //2
var c = []cfg.Indirect{{0:true}} //3
var d = []cfg.Pair{{0:true}} //4
`})
	expect(t, p, "a.go", []want{
		{"//1", "Key", "a.go:3 name"},
		{"//2", "Key", "types.go:3 field"},
	})
	for _, c := range []struct {
		mark, text string
		pointer    bool
	}{{"//3", "cfg.Indirect", true}, {"//4", "cfg.Pair", false}} {
		item := at(t, p, "a.go", c.mark, c.text)
		for item.Valid() && item.Kind() != syntax.Collection {
			item = item.Parent()
		}
		if !item.Valid() {
			t.Fatal("missing collection")
		}
		n := item.One(syntax.PartEntries).One(syntax.PartValue)
		shape, pointer := CollectionShape(n, p.Identity)
		if !shape.Valid() || shape.Attr(syntax.AttrForm) != "array" || pointer != c.pointer {
			t.Errorf("%s: expected array with pointer=%t, got %v pointer=%t", c.text, c.pointer, shape, pointer)
		}
	}
}

func TestElidedKeyShape(t *testing.T) {
	p := project(t, nil, map[string]string{
		"a.go": `package m

import "testing/fstest"
import "example.org/remote"

const Mode = 1
type File struct{ Mode int }
type Files map[string]*File
type Index map[string]map[int]int

var a = fstest.MapFS{"x": {Mode: 2}} //external
var b = Files{"x": {Mode: 2}} //field
var c = Index{"x": {Mode: 2}} //value
var d = remote.Table{{Mode: 2}: "x"} //absent
var e = map[File]string{{Mode: 2}: "x"} //known
`, "go.mod": "module ex.com/m\n"})
	expect(t, p, "a.go", []want{
		{"//external", "Mode", "unknown"},
		{"//field", "Mode", "a.go:7 field"},
		{"//value", "Mode", "a.go:6 name"},
		{"//absent", "Mode", "unknown"},
		{"//known", "Mode", "a.go:7 field"},
	})
}

// A file that was not read can hold a class that replaces a method.
func TestFunctionsBesideAFileThatWasNotRead(t *testing.T) {
	t.Parallel()
	files := map[string]string{"t.py": "class A:\n    def go(self): pass\n    def f(self):\n        self.go()  #1\n"}
	trees, _ := parsed(t, files)
	expectRuns(t, New(trees, nil, nil, []string{"other.py"}), "t.py", []runs{{"#1", "self.go", "t.py:2 function", false}})
	expectRuns(t, New(trees, nil, nil, []string{"other.go"}), "t.py", []runs{{"#1", "self.go", "t.py:2 function", true}})
}

func TestMethodSignaturesDoNotDeclareLocalFunctions(t *testing.T) {
	p := project(t, nil, map[string]string{
		"hooks.ts": `function trigger() {}
function start(input: {trigger(n: number): void}) {
 trigger() //outer
}
declare function deliver(): void
deliver() //external
`,
		"hooks.go": `package hooks
func trigger() {}
type Handler struct{}
func (Handler) trigger() {}
func start(input interface{ trigger(n int) }, h Handler) {
 trigger() //outer
 h.trigger() //member
}
`,
		"go.mod": "module example.com/hooks\n",
	})
	expectRuns(t, p, "hooks.ts", []runs{
		{"//outer", "trigger", "hooks.ts:1 function", true},
		{"//external", "deliver", "hooks.ts:5 function", true},
	})
	expectRuns(t, p, "hooks.go", []runs{
		{"//outer", "trigger", "hooks.go:2 function", true},
		{"//member", "h.trigger", "hooks.go:4 function", true},
	})
}

func TestConstantKeyRole(t *testing.T) {
	p := project(t, nil, map[string]string{"go.mod": "module example.com/shop\n", "a.go": `package shop
const Key = "skip"
type Flags map[string]bool
type Row struct{Key bool}
var a = Flags{Key:true} //1
var b = Row{Key:true} //2
var c = []Flags{{Key:true}} //3
var d = []Row{{Key:true}} //4
`})
	for _, c := range []struct{ mark, want string }{{"//1", "skip"}, {"//2", "Key"}, {"//3", "skip"}, {"//4", "Key"}} {
		key := at(t, p, "a.go", c.mark, "Key")
		v, ok := p.Constant(key.Parent().Parent())
		if !ok || len(v.Keys) != 1 || v.Keys[0].Literal.Value != c.want {
			t.Errorf("%s: constant keys %v, want %s", c.mark, v.Keys, c.want)
		}
	}
}
