package resolve

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestPythonNames(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"shop/__init__.py": "from .prices import price as cost\nfrom . import tax\n",
		"shop/prices.py":   "def price(n):\n    return n\n\nrate = price\n",
		"shop/tax.py":      "class Tax:\n    def add(self, n):\n        return n\n",
		"shop/open.py":     "def __getattr__(name): return name\n",
		"shop/some.py":     "__all__ = ['listed']\ndef listed(): pass\ndef left_out(): pass\n",
		"tests/test_shop.py": `import os.path
import unittest.mock
from unittest import mock
import shop
import shop.prices as prices
import missing.part as part
from shop import cost, tax, nothing
from shop.open import anything
from shop.some import *

price = 3

def test_price():
    cost(1)  #1
    shop.cost(1)  #2
    prices.rate(1)  #3
    tax.Tax  #4
    price  #5
    nothing  #6
    anything  #7
    os.path.join  #8
    unittest.mock.patch  #9
    mock.patch  #10
    part.f  #11
    len  #12
    unheard_of  #13
    listed  #14
    left_out  #15

def test_local(price):
    price  #16
    def inner():
        price  #17
    len = 3
    len  #18

class A:
    price = 4
    price  #19
    def run(self):
        price  #20
`,
	}
	p := project(t, nil, files)
	expect(t, p, "tests/test_shop.py", []want{
		{"#1", "cost", "prices.py:1 function assumed"},
		{"#2", "shop.cost", "prices.py:1 function assumed"},
		{"#3", "prices.rate", "prices.py:1 function assumed"},
		{"#4", "tax.Tax", "tax.py:1 class assumed"},
		{"#5", "price", "test_shop.py:11 name"},
		{"#6", "nothing", "unknown"},
		{"#7", "anything", "unknown"},
		{"#8", "os.path.join", "external os.path.join"},
		{"#9", "unittest.mock.patch", "external unittest.mock.patch"},
		{"#10", "mock.patch", "external unittest.mock.patch"},
		{"#11", "part.f", "external missing.part.f"},
		{"#12", "len", "external builtins.len"},
		{"#13", "unheard_of", "unknown"},
		{"#14", "listed", "some.py:2 function assumed"},
		{"#15", "left_out", "unknown"},
		{"#16", "price", "test_shop.py:30 parameter"},
		{"#17", "price", "test_shop.py:30 parameter"},
		{"#18", "len", "test_shop.py:34 name"},
		{"#19", "price", "test_shop.py:38 field"},
		{"#20", "price", "test_shop.py:11 name"},
	})

	files["pyproject.toml"] = "[project]\nname = \"shop\"\n" // the declarations still rely on the search path
	expect(t, project(t, nil, files), "tests/test_shop.py", []want{
		{"#1", "cost", "prices.py:1 function assumed"},
		{"#2", "shop.cost", "prices.py:1 function assumed"},
		{"#3", "prices.rate", "prices.py:1 function assumed"},
		{"#4", "tax.Tax", "tax.py:1 class assumed"},
		{"#14", "listed", "some.py:2 function assumed"},
	})
}

func TestPythonMembers(t *testing.T) {
	t.Parallel()
	p := project(t, rows{"unittest.TestCase": {"assertEqual"}}, map[string]string{
		"base.py": `import unittest
class Base(unittest.TestCase):
    def helper(self): pass
class Plain:
    def shared(self): pass
`,
		"test_it.py": `from base import Base, Plain
class Shop(Plain):
    def __init__(self):
        self.n = 1
    def price(self):
        self.shared()  #1
        self.n  #2
        self.gone  #3
        super().shared  #4

class TestShop(Base):  #0
    def setUp(self):
        self.shop = Shop()
    def test_it(self):
        self.helper()  #5
        self.assertEqual(1, 1)  #6
        self.other()  #7
        self.shop.price()  #8
        shop = Shop()
        shop.shared()  #9

def test_free(shop):
    shop.price()  #10

class Odd(Plain):
    def swapped(self, other):
        self = other
        self.shared()  #11
    def nested(self):
        def inner(self):
            self.shared()  #12
        def kept():
            self.shared()  #13
    @staticmethod
    def free(self):
        self.shared()  #14
`,
	})
	expect(t, p, "test_it.py", []want{
		{"#1", "self.shared", "base.py:5 function"},
		{"#2", "self.n", "test_it.py:4 member"},
		{"#3", "self.gone", "unknown"},
		{"#4", "super().shared", "base.py:5 function"},
		{"#5", "self.helper", "base.py:3 function"},
		{"#6", "self.assertEqual", "external unittest.TestCase.assertEqual"},
		{"#7", "self.other", "unknown"},
		{"#8", "self.shop.price", "test_it.py:5 function"},
		{"#9", "shop.shared", "base.py:5 function"},
		{"#10", "shop.price", "unknown"},
		{"#11", "self.shared", "unknown"},
		{"#12", "self.shared", "unknown"},
		{"#13", "self.shared", "base.py:5 function"},
		{"#14", "self.shared", "unknown"},
	})
	classes, outside, _ := p.Lineage(p.Identity(at(t, p, "test_it.py", "#0", "Base")).Decl)
	if len(classes) != 1 || len(outside) != 1 || outside[0].FullName() != "unittest.TestCase" {
		t.Errorf("lineage of Base: %d classes, outside %v", len(classes), outside)
	}
}

// A call can run a function while a variable still has an earlier value, if the
// function exists by then.
func TestVariableOfAClosure(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"t.py": `def tax(): pass
def rate(): pass
def use(f): pass

def called():
    price = tax
    def total(): price()  #1
    use(total)
    price = rate
    use(total)

def quiet():
    price = tax
    def total(): price()  #2
    price = rate
    use(total)

def made_later():
    price = tax
    use(price)
    price = rate
    def total(): price()  #3
    use(total)

def made_in_a_loop():
    keep = []
    for n in range(3):
        price = tax
        for f in keep: f()
        price = rate
        def total(): price()  #4
        keep.append(total)
`})
	expect(t, p, "t.py", []want{
		{"#1", "price", "unknown"}, {"#2", "price", "t.py:2 function"}, {"#3", "price", "t.py:2 function"}, {"#4", "price", "unknown"},
	})
}

// A file that writes into the table of its names can have any name.
func TestNamesWrittenIntoATable(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"writes.py": "def tax(): pass\nfor name in ['price']:\n    globals()[name] = tax\nprice()  #1\n",
		"inside.py": "def tax(): pass\ndef fill():\n    globals().update(price=tax)\n    locals()['rate'] = tax\nfill()\n",
		"reads.py":  "def tax(): pass\nif 'price' in globals(): pass\nfound = globals()['tax']\nprice()  #1\n",
		"given.py":  "def tax(): pass\nabout = {}\nset_ = vars(tax)\nexec('x = 1', about)\n",
		"runs.py":   "def tax(): pass\nexec('price = tax')\n",
		"local.py":  "def tax(): pass\ndef fill():\n    locals()['price'] = tax\n",
		"passes.py": "from writes import *\n",
		"class_.py": "def tax(): pass\nclass Open:\n    for name in ['price']:\n        locals()[name] = tax\nclass Shut:\n    names = 1\n",
		"t.py": `import writes, inside, reads, local, passes, class_, given, runs
writes.price  #1
writes.tax  #2
inside.price  #3
reads.price  #4
local.price  #5
passes.price  #6
class_.Open.price  #7
class_.Shut.price  #8
given.price  #9
runs.price  #10
`,
	})
	expect(t, p, "t.py", []want{{"#2", "writes.tax", "writes.py:1 function"}})
	for _, w := range []struct{ file, mark, text, reason string }{
		{"t.py", "#1", "writes.price", unsure}, {"t.py", "#3", "inside.price", unsure}, {"t.py", "#4", "reads.price", absent},
		{"t.py", "#5", "local.price", absent}, {"t.py", "#6", "passes.price", unsure}, {"t.py", "#7", "class_.Open.price", unsure},
		{"t.py", "#8", "class_.Shut.price", absent}, {"t.py", "#9", "given.price", absent}, {"t.py", "#10", "runs.price", unsure}, {"writes.py", "#1", "price", unsure}, {"reads.py", "#1", "price", undeclared},
	} {
		if id := p.Identity(at(t, p, w.file, w.mark, w.text)); id.Outcome != Unknown || id.Reason != w.reason {
			t.Errorf("%s %s: got %s (%s), want unknown (%s)", w.file, w.text, said(id), id.Reason, w.reason)
		}
	}
}

// Names that get their values one by one are what those are.
func TestPythonNamesInARow(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"t.py": `def tax(): pass
def rate(): pass
def both(): return tax, rate

price, cost = tax, rate
price()  #1
cost()  #2
near, *rest = tax, rate
near()  #3
far, off = both()
far()  #4
more, less = (*[tax], rate)
more()  #5
price = rate
price()  #6
cost, price = both, cost
price()  #7
cost()  #8
`})
	expect(t, p, "t.py", []want{
		{"#1", "price", "t.py:1 function"}, {"#2", "cost", "t.py:2 function"}, {"#3", "near", "t.py:8 name"},
		{"#4", "far", "t.py:10 name"}, {"#5", "more", "t.py:12 name"}, {"#6", "price", "t.py:2 function"},
		{"#7", "price", "t.py:2 function"}, {"#8", "cost", "t.py:3 function"},
	})
}

// A literal has the built-in type for its kind, if there is only one.
func TestPythonTypeOfALiteral(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"t.py": `def run(on):
    text = "abc"
    text.startswith("")  #1
    "abc".startswith("")  #2
    number = 7
    number.bit_length()  #3
    raw = b"abc"
    raw.startswith(b"")  #4
    either = "abc"
    if on: either = 7
    either.real  #5
    maybe = None
    if on: maybe = "abc"
    maybe.startswith("")  #6
    f"{on}".startswith("")  #7
    maker = make()
    maker.startswith("")  #8
`})
	expect(t, p, "t.py", []want{
		{"#1", "text.startswith", "external builtins.str.startswith"}, {"#2", `"abc".startswith`, "external builtins.str.startswith"},
		{"#3", "number.bit_length", "external builtins.int.bit_length"}, {"#4", "raw.startswith", "unknown"},
		{"#5", "either.real", "unknown"}, {"#6", "maybe.startswith", "external builtins.str.startswith"},
		{"#7", `f"{on}".startswith`, "external builtins.str.startswith"}, {"#8", "maker.startswith", "unknown"},
	})
}

// A class body names values. The type of the class can turn them into something
// else, and so can the value itself when it is read.
func TestPythonValueInAClass(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{"t.py": `from enum import Enum, IntEnum
from unittest import TestCase
from lib import Model, Field
Lost = make()
class Box:
    def go(self): pass
class Meta(type): pass
class Base:
    text = "abc"
    box = Box()
class Below(Base): pass
class Case(TestCase):
    text = "abc"
    box = Box()
class Named(Enum): pass
class Color(Named):
    text = "abc"
    box = Box()
class Level(IntEnum):
    text: str = "abc"
class Row(Model):
    text = "abc"
    box = Box()
    said: Box = make()
    def __init__(self): self.own = Box()
class Astray(Lost):
    text = "abc"
    box = Box()
class Made(metaclass=Meta):
    text = "abc"
    box = Box()
class Reads:
    def __get__(self, of, kind): return 1
    def go(self): pass
class Reads2(Reads): pass
class Cached(property):
    def go(self): pass
class Outside(Field):
    def go(self): pass
class Fails(Exception):
    def go(self): pass
class Shop:
    reads = Reads2()
    cached = Cached()
    outside = Outside()
    fails = Fails()
    def __init__(self): self.own = Reads2()
Base.text.upper()  #1
Below().box.go()  #2
Case().text.upper()  #3
Case.box.go()  #4
Color.text.upper()  #5
Color.box.go()  #6
Level.text.upper()  #7
Row.text.upper()  #8
Row().box.go()  #9
Row().said.go()  #10
Row().own.go()  #11
Astray.text.upper()  #12
Astray.box.go()  #13
Made.box.go()  #14
Shop.reads.go()  #15
Shop().cached.go()  #16
Shop().outside.go()  #17
Shop().fails.go()  #18
Shop().own.go()  #19
`})
	const upper, box = "external builtins.str.upper", "t.py:6 function"
	expect(t, p, "t.py", []want{
		{"#1", "Base.text.upper", upper}, {"#2", "Below().box.go", box},
		{"#3", "Case().text.upper", upper}, {"#4", "Case.box.go", box},
		{"#5", "Color.text.upper", "unknown"}, {"#6", "Color.box.go", "unknown"}, {"#7", "Level.text.upper", "unknown"},
		{"#8", "Row.text.upper", upper + " assumed"}, {"#9", "Row().box.go", box + " assumed"},
		{"#10", "Row().said.go", box}, {"#11", "Row().own.go", box},
		{"#12", "Astray.text.upper", "unknown"}, {"#13", "Astray.box.go", "unknown"}, {"#14", "Made.box.go", "unknown"},
		{"#15", "Shop.reads.go", "unknown"}, {"#16", "Shop().cached.go", "unknown"},
		{"#17", "Shop().outside.go", "t.py:39 function assumed"}, {"#18", "Shop().fails.go", "t.py:41 function"},
		{"#19", "Shop().own.go", "t.py:34 function"},
	})
	for _, c := range []struct {
		mark, text  string
		fixed       bool
		assumptions int
	}{{"#1", "Base.text", true, 0}, {"#3", "Case().text", true, 0}, {"#5", "Color.text", false, 0}, {"#8", "Row.text", true, 1}, {"#12", "Astray.text", false, 0}} {
		n := at(t, p, "t.py", c.mark, c.text)
		value, ok := p.Constant(n)
		if kinds, assumed := p.Kinds(n); ok != c.fixed || len(kinds) > 0 != c.fixed || len(assumed) != c.assumptions || ok && len(value.Assumed) != c.assumptions {
			t.Errorf("%s: constant %v %v, kinds %v %v", c.text, ok, value.Assumed, kinds, assumed)
		}
	}
}

// A value that is assigned to several names in a row has each of them, also
// where they are names of a package that computes those it does not have.
func TestPythonAssignmentsInARow(t *testing.T) {
	t.Parallel()
	p := project(t, nil, map[string]string{
		"src/shop/__init__.py": `from ._make import price, tax
from ._next import rate
p = cost = price
t = shop = tax
one = price
kept = other = make()
sums = 0
sums += (added := 1)
def _lazy(name): return lambda name: 1
__getattr__ = _lazy(__name__)
def __dir__(): return sorted(set(globals()))
`,
		"src/shop/_make.py":    "def price(default=None): pass\ndef tax(maybe=None): pass\n",
		"src/shop/_next.py":    "def rate(maybe=None): pass\n",
		"src/till/__init__.py": "from shop import price\np = cost = price\n",
		"tests/test_shop.py": `import shop
import till
class Box:
    def go(self): pass
class Till:
    def __init__(self): self.a = self.b = Box()
    def run(self): self.a.go()  #1
def test():
    shop.p()  #2
    shop.t()  #3
    shop.cost()  #4
    shop.one()  #5
    shop.rate()  #6
    shop.gone()  #7
    shop.kept()  #8
    till.p()  #9
    till.gone()  #10
    a = b = shop.price
    a()  #11
    b = shop.tax
    a()  #12
    b()  #13
    c = d = shop.price
    c += 1
    c()  #14
    box, row = Box(), [1]
    e = box.kept = shop.price
    e()  #15
    g = row[0] = shop.tax
    g()  #16
`})
	const price, tax = "_make.py:1 function assumed", "_make.py:2 function assumed"
	expect(t, p, "tests/test_shop.py", []want{
		{"#1", "self.a.go", "test_shop.py:4 function"},
		{"#2", "shop.p", price}, {"#3", "shop.t", tax}, {"#4", "shop.cost", price}, {"#5", "shop.one", price},
		{"#6", "shop.rate", "_next.py:1 function assumed"}, {"#7", "shop.gone", "unknown"},
		{"#8", "shop.kept", "__init__.py:6 name assumed"}, {"#9", "till.p", price}, {"#10", "till.gone", "unknown"},
		{"#11", "a", price}, {"#12", "a", price}, {"#13", "b", tax}, {"#15", "e", price}, {"#16", "g", tax},
	})
	if id := p.Identity(at(t, p, "tests/test_shop.py", "#14", "c")); id.Outcome == Definite && id.Decl.Kind() == syntax.Function {
		t.Errorf("c got another value: got %s", said(id))
	}
	if id := p.Identity(at(t, p, "tests/test_shop.py", "#7", "shop.gone")); id.Reason != unsure {
		t.Errorf("a package that computes names lacks one: got %q", id.Reason)
	}
	if id := p.Identity(at(t, p, "tests/test_shop.py", "#10", "till.gone")); id.Reason != absent {
		t.Errorf("a package that has all its names: got %q", id.Reason)
	}
}

func TestCallableBase(t *testing.T) {
	const base = "class Base:\n    def save(self): pass\nclass Other:\n    def save(self): pass\n"
	for name, c := range map[string]struct {
		prefix, body, object string
		bound                bool
	}{
		"implicit":       {"", "def check(item): ", "super()", true},
		"explicit":       {"", "def check(item): ", "super(Child, item)", true},
		"builtin write":  {"import builtins\nbuiltins.super = lambda: Other()", "def check(item): ", "super()", false},
		"bound builtin":  {"from builtins import super", "def check(item): ", "super()", true},
		"shadow":         {"def super(): return Other()", "def check(item): ", "super()", false},
		"other class":    {"", "def check(item): ", "super(Base, item)", false},
		"other receiver": {"", "def check(item, other): ", "super(Child, other)", false},
		"rebound":        {"", "def check(item): item = Other(); ", "super()", false},
		"no receiver":    {"", "def check(): ", "super()", false},
		"static":         {"", "@staticmethod\n    def check(item): ", "super()", false},
		"nested":         {"", "def check(item):\n        def nested(): ", "super()", false},
		"lambda":         {"", "def check(item): return lambda: ", "super()", false},
	} {
		t.Run(name, func(t *testing.T) {
			name := c.object + ".save"
			src := base + c.prefix + "\nclass Child(Base):\n    " + c.body + name + "() #call\n"
			p := project(t, nil, map[string]string{"order.py": src})
			n := at(t, p, "order.py", "#call", name)
			id := p.Identity(n)
			tree, _ := p.Tree("order.py")
			method := tree.Root().All(syntax.PartItems)[0].One(syntax.PartMembers)
			if !method.Valid() || (id.Decl == method) != c.bound {
				t.Errorf("member resolves to %s (%s)", located(id), id.Reason)
			}
			fns, _, _ := p.Functions(n)
			found := slices.Contains(fns, method)
			if found != c.bound {
				t.Errorf("base implementation among %d candidates: %v", len(fns), found)
			}
		})
	}
}

func TestPythonExportFinalBinding(t *testing.T) {
	t.Parallel()
	funcDefs := func(t *testing.T, p *Program, file, name string) []syntax.Node {
		t.Helper()
		tree, ok := p.Tree(file)
		if !ok {
			t.Fatalf("no tree for %s", file)
		}
		var out []syntax.Node
		var walk func(syntax.Node)
		walk = func(n syntax.Node) {
			if n.Kind() == syntax.Function && n.Name() == name {
				out = append(out, n)
			}
			for _, c := range n.Children() {
				walk(c)
			}
		}
		walk(tree.Root())
		return out
	}

	t.Run("overloads", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"mod.py": `import typing as t

@t.overload
def f(x: int) -> int: ...

@t.overload
def f(x: str) -> str: ...

def f(x):
    return x
`,
			"reader.py": "from mod import f\nf(1)  #1\n",
		})
		defs := funcDefs(t, p, "mod.py", "f")
		if len(defs) != 3 {
			t.Fatalf("got %d defs of f, want 3", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != defs[2] {
			t.Errorf("got %s (%s), want %s", said(id), id.Reason, located(Identity{Outcome: Definite, Decl: defs[2]}))
		}
	})

	t.Run("plain redefinition", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"mod.py":    "def f():\n    return 1\n\ndef f():\n    return 2\n",
			"reader.py": "from mod import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "mod.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != defs[1] {
			t.Errorf("got %s (%s), want %s", said(id), id.Reason, located(Identity{Outcome: Definite, Decl: defs[1]}))
		}
	})

	t.Run("conditional second definition", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"mod.py":    "def f():\n    return 1\n\nif flag:\n    def f():\n        return 2\n",
			"reader.py": "from mod import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "mod.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("use between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"mod.py":    "def f():\n    return 1\n\nx = f()  #inside\n\ndef f():\n    return 2\n",
			"reader.py": "from mod import f\nf()  #outside\n",
		})
		defs := funcDefs(t, p, "mod.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		inside := p.Identity(at(t, p, "mod.py", "#inside", "f"))
		if inside.Outcome != Definite || inside.Decl != defs[0] {
			t.Errorf("inside: got %s (%s), want first def", said(inside), inside.Reason)
		}
		outside := p.Identity(at(t, p, "reader.py", "#outside", "f"))
		if outside.Outcome != Unknown || outside.Reason != several || !slices.Equal(outside.Candidates, defs) {
			t.Errorf("outside: got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(outside), outside.Reason, len(outside.Candidates), several)
		}
	})

	t.Run("decorator registers first definition", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"mod.py":    "@register\ndef f():\n    return 1\n\ndef f():\n    return 2\n",
			"reader.py": "from mod import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "mod.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != defs[1] {
			t.Errorf("got %s (%s), want last def", said(id), id.Reason)
		}
	})

	t.Run("del after wildcard import", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"other.py":  "def f():\n    return 0\n",
			"mod.py":    "from other import *\ndef f():\n    return 1\ndel f\n",
			"reader.py": "from mod import f\nf()  #1\n",
		})
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != absent {
			t.Errorf("got %s (%s), want unknown (%s)", said(id), id.Reason, absent)
		}
	})

	t.Run("wildcard import after del", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"other.py":  "def f():\n    return 0\n",
			"mod.py":    "def f():\n    return 1\ndel f\nfrom other import *\n",
			"reader.py": "from mod import f\nf()  #1\n",
		})
		otherDefs := funcDefs(t, p, "other.py", "f")
		if len(otherDefs) != 1 {
			t.Fatalf("got %d defs of f in other.py, want 1", len(otherDefs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != otherDefs[0] {
			t.Errorf("got %s (%s), want other.f", said(id), id.Reason)
		}
	})

	t.Run("module level import between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "from a import f\n",
			"a.py":      "def f():\n    return 1\nimport b\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("import inside class between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "from a import f\n",
			"a.py":      "def f():\n    return 1\nclass C:\n    import b\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("import inside function between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "from a import f\n",
			"a.py":      "def f():\n    return 1\ndef g():\n    import b\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != defs[1] {
			t.Errorf("got %s (%s), want last def", said(id), id.Reason)
		}
	})

	t.Run("reexport alias to same name", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"pkg/__init__.py":   "from .decorators import command as command\n",
			"pkg/decorators.py": "def command():\n    return 1\n",
			"reader.py":         "from pkg import command\ncommand()  #1\n",
		})
		defs := funcDefs(t, p, "pkg/decorators.py", "command")
		if len(defs) != 1 {
			t.Fatalf("got %d defs of command, want 1", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "command"))
		if id.Outcome != Definite || id.Decl != defs[0] {
			t.Errorf("got %s (%s), want decorators.command", said(id), id.Reason)
		}
	})

	t.Run("del beside submodule does not fall through to earlier wildcard", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"other.py":        "def f():\n    return 0\n",
			"pkg/__init__.py": "__all__ = ['f']\ndef f():\n    return 1\ndel f\n",
			"pkg/f.py":        "x = 1\n",
			"reader.py":       "from other import *\nfrom pkg import *\nf  #1\n",
			"direct.py":       "from pkg import f\nf  #1\n",
		})
		sub, ok := p.Tree("pkg/f.py")
		if !ok {
			t.Fatal("no tree for pkg/f.py")
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown {
			t.Errorf("wildcard reader: got %s (%s), want unknown", said(id), id.Reason)
		}
		direct := p.Identity(at(t, p, "direct.py", "#1", "f"))
		if direct.Outcome != Unknown || direct.Reason != either || !slices.Contains(direct.Candidates, sub.Root()) {
			t.Errorf("direct reader: got %s (%s, %d candidates), want unknown (%s) with pkg/f.py", said(direct), direct.Reason, len(direct.Candidates), either)
		}
	})

	t.Run("del without submodule allows earlier wildcard", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"other.py":        "def f():\n    return 0\n",
			"pkg/__init__.py": "__all__ = ['f']\ndef f():\n    return 1\ndel f\n",
			"reader.py":       "from other import *\nfrom pkg import *\nf  #1\n",
		})
		otherDefs := funcDefs(t, p, "other.py", "f")
		if len(otherDefs) != 1 {
			t.Fatalf("got %d defs of f in other.py, want 1", len(otherDefs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != otherDefs[0] {
			t.Errorf("got %s (%s), want other.f", said(id), id.Reason)
		}
	})

	t.Run("import before del keeps earlier definition over wildcard", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"other.py": "def f():\n    return 0\n",
			"a.py":     "def f():\n    return 1\nimport b\ndel f\n",
			"b.py":     "from other import *\nfrom a import *\nf()  #1\n",
		})
		otherDefs := funcDefs(t, p, "other.py", "f")
		if len(otherDefs) != 1 {
			t.Fatalf("got %d defs of f in other.py, want 1", len(otherDefs))
		}
		id := p.Identity(at(t, p, "b.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != "several imports supply it" || !slices.Equal(id.Candidates, otherDefs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (several imports supply it) with other.f", said(id), id.Reason, len(id.Candidates))
		}
	})

	t.Run("del without import allows earlier wildcard", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"other.py": "def f():\n    return 0\n",
			"a.py":     "def f():\n    return 1\ndel f\n",
			"b.py":     "from other import *\nfrom a import *\nf()  #1\n",
		})
		otherDefs := funcDefs(t, p, "other.py", "f")
		if len(otherDefs) != 1 {
			t.Fatalf("got %d defs of f in other.py, want 1", len(otherDefs))
		}
		id := p.Identity(at(t, p, "b.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != otherDefs[0] {
			t.Errorf("got %s (%s), want other.f", said(id), id.Reason)
		}
	})

	t.Run("module level call between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def run():\n    from a import f\n    f()\n",
			"a.py":      "import b\ndef f():\n    return 1\nb.run()\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("importlib import_module call between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "from a import f\n",
			"a.py":      "import importlib\ndef f():\n    return 1\nimportlib.import_module('b')\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("call after last definition", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def run():\n    from a import f\n    f()\n",
			"a.py":      "import b\ndef f():\n    return 1\ndef f():\n    return 2\nb.run()\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != defs[1] {
			t.Errorf("got %s (%s), want last def", said(id), id.Reason)
		}
	})

	t.Run("call inside function body between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def run():\n    from a import f\n    f()\n",
			"a.py":      "import b\ndef f():\n    return 1\ndef g():\n    b.run()\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != defs[1] {
			t.Errorf("got %s (%s), want last def", said(id), id.Reason)
		}
	})

	t.Run("overloads with call decorators", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"mod.py": `def wrap(arg):
    return lambda fn: fn

@wrap("int")
def f(x: int) -> int: ...

@wrap("str")
def f(x: str) -> str: ...

def f(x):
    return x
`,
			"reader.py": "from mod import f\nf(1)  #1\n",
		})
		defs := funcDefs(t, p, "mod.py", "f")
		if len(defs) != 3 {
			t.Fatalf("got %d defs of f, want 3", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 3 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("class local overload shadows typing.overload in import cycle", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a.py": `from typing import overload
import b

def f():
    return 1

class C:
    overload = b.dec

    @overload
    def m(self):
        return 0

def f():
    return 2
`,
			"b.py": `import a

def dec(fn):
    a.f()  #1
    return fn
`,
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "b.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("method overload from typing still exempts decorator", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a.py": `from typing import overload

def f():
    return 1

class C:
    @overload
    def m(self, x: int) -> int: ...

    @overload
    def m(self, x: str) -> str: ...

    def m(self, x):
        return x

def f():
    return 2
`,
			"reader.py": "from a import C, f\nC().m(1)  #1\nf()  #2\n",
		})
		defs := funcDefs(t, p, "a.py", "m")
		if len(defs) != 3 {
			t.Fatalf("got %d defs of m, want 3", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "m"))
		if id.Outcome != Definite || id.Decl != defs[2] {
			t.Errorf("got %s (%s), want %s", said(id), id.Reason, located(Identity{Outcome: Definite, Decl: defs[2]}))
		}
		fDefs := funcDefs(t, p, "a.py", "f")
		if len(fDefs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(fDefs))
		}
		fid := p.Identity(at(t, p, "reader.py", "#2", "f"))
		if fid.Outcome != Definite || fid.Decl != fDefs[1] {
			t.Errorf("class-local @overload must not count as a call; got f=%s (%s), want %s", said(fid), fid.Reason, located(Identity{Outcome: Definite, Decl: fDefs[1]}))
		}
	})

	t.Run("project local typing_extensions module is not exempt", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"typing_extensions.py": `import a

def overload(fn):
    a.f()  #1
    return fn
`,
			"a.py": `from typing_extensions import overload

def f():
    return 1

@overload
def g():
    return 0

def f():
    return 2
`,
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "typing_extensions.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("project-local typing_extensions.overload must not be exempt; got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("external typing_extensions remains exempt", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"a.py": `from typing_extensions import overload

def f():
    return 1

@overload
def g():
    return 0

def f():
    return 2
`,
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Definite || id.Decl != defs[1] {
			t.Errorf("external typing_extensions.overload must stay exempt; got %s (%s), want %s", said(id), id.Reason, located(Identity{Outcome: Definite, Decl: defs[1]}))
		}
	})

	t.Run("mismatched typing import forms count as calls", func(t *testing.T) {
		t.Parallel()
		for name, mod := range map[string]string{
			"whole module aliased as overload": `import typing as overload

def f():
    return 1

@overload
def g():
    return 0

def f():
    return 2
`,
			"named typing member used as module": `from typing import Any as t

def f():
    return 1

@t.overload
def g():
    return 0

def f():
    return 2
`,
		} {
			t.Run(name, func(t *testing.T) {
				t.Parallel()
				p := project(t, nil, map[string]string{
					"mod.py":    mod,
					"reader.py": "from mod import f\nf()  #1\n",
				})
				defs := funcDefs(t, p, "mod.py", "f")
				if len(defs) != 2 {
					t.Fatalf("got %d defs of f, want 2", len(defs))
				}
				id := p.Identity(at(t, p, "reader.py", "#1", "f"))
				if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
					t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
				}
			})
		}
	})

	t.Run("bare type annotation after function keeps function for value and annotation for type", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"mod.py":    "def f():\n    return 1\nf: object\n",
			"direct.py": "from mod import f\nf()  #1\nx: f  #2\n",
			"star.py":   "from mod import *\nf()  #1\nx: f  #2\n",
		})
		defs := funcDefs(t, p, "mod.py", "f")
		if len(defs) != 1 {
			t.Fatalf("got %d defs of f, want 1", len(defs))
		}
		for _, file := range []string{"direct.py", "star.py"} {
			val := p.Identity(at(t, p, file, "#1", "f"))
			if val.Outcome != Definite || val.Decl != defs[0] {
				t.Errorf("%s value: got %s (%s), want mod.py:1 function", file, said(val), val.Reason)
			}
			typ := p.Identity(at(t, p, file, "#2", "f"))
			if got := said(typ); got != "mod.py:3 name" {
				t.Errorf("%s type: got %s (%s), want mod.py:3 name", file, got, typ.Reason)
			}
		}
	})

	t.Run("bare type annotation after intervening call keeps function", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def run():\n    from a import f\n    f()\n",
			"a.py":      "import b\ndef f():\n    return 1\ndef f():\n    return 2\nb.run()\nf: object\n",
			"direct.py": "from a import f\nf()  #1\n",
			"star.py":   "from a import *\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		for _, file := range []string{"direct.py", "star.py"} {
			id := p.Identity(at(t, p, file, "#1", "f"))
			if id.Outcome != Definite || id.Decl != defs[1] {
				t.Errorf("%s: got %s (%s), want a.py:4 function", file, said(id), id.Reason)
			}
		}
	})

	t.Run("typed assignment and plain reassignment replace function", func(t *testing.T) {
		t.Parallel()
		for _, tc := range []struct {
			name, stmt string
		}{
			{"annotated with value", "f: object = k"},
			{"plain assignment", "f = k"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				t.Parallel()
				p := project(t, nil, map[string]string{
					"mod.py":    "def k():\n    return 2\ndef f():\n    return 1\n" + tc.stmt + "\n",
					"direct.py": "from mod import f\nf()  #1\n",
					"star.py":   "from mod import *\nf()  #1\n",
				})
				ks := funcDefs(t, p, "mod.py", "k")
				if len(ks) != 1 {
					t.Fatalf("got %d defs of k, want 1", len(ks))
				}
				for _, file := range []string{"direct.py", "star.py"} {
					id := p.Identity(at(t, p, file, "#1", "f"))
					if id.Outcome != Definite || id.Decl != ks[0] {
						t.Errorf("%s: got %s (%s), want mod.py:1 function", file, said(id), id.Reason)
					}
				}
			})
		}
	})

	t.Run("parameter default call between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def run():\n    from a import f\n    f()\n",
			"a.py":      "import b\ndef f():\n    return 1\ndef g(x=b.run()):\n    return x\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("decorator call between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def dec():\n    from a import f\n    f()\n    return lambda fn: fn\n",
			"a.py":      "import b\ndef f():\n    return 1\n@b.dec()\ndef g():\n    pass\ndef f():\n    return 2\n",
			"reader.py": "from a import f\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		id := p.Identity(at(t, p, "reader.py", "#1", "f"))
		if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
			t.Errorf("got %s (%s, %d candidates), want unknown (%s, 2 candidates)", said(id), id.Reason, len(id.Candidates), several)
		}
	})

	t.Run("bare decorator between definitions", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def dec(fn):\n    from a import f\n    f()\n    return fn\n",
			"a.py":      "import b\ndef f():\n    return 1\n@b.dec\ndef g():\n    pass\ndef f():\n    return 2\n",
			"direct.py": "from a import f\nf()  #1\n",
			"star.py":   "from a import *\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		for _, file := range []string{"direct.py", "star.py"} {
			id := p.Identity(at(t, p, file, "#1", "f"))
			if id.Outcome != Unknown || id.Reason != several || !slices.Equal(id.Candidates, defs) {
				t.Errorf("%s: got %s (%s, %d candidates), want unknown (%s, 2 candidates)", file, said(id), id.Reason, len(id.Candidates), several)
			}
		}
	})

	t.Run("bare decorator inside function body stays certain", func(t *testing.T) {
		t.Parallel()
		p := project(t, nil, map[string]string{
			"b.py":      "def dec(fn):\n    return fn\n",
			"a.py":      "import b\ndef f():\n    return 1\ndef helper():\n    @b.dec\n    def inner():\n        pass\ndef f():\n    return 2\n",
			"direct.py": "from a import f\nf()  #1\n",
			"star.py":   "from a import *\nf()  #1\n",
		})
		defs := funcDefs(t, p, "a.py", "f")
		if len(defs) != 2 {
			t.Fatalf("got %d defs of f, want 2", len(defs))
		}
		for _, file := range []string{"direct.py", "star.py"} {
			id := p.Identity(at(t, p, file, "#1", "f"))
			if id.Outcome != Definite || id.Decl != defs[1] {
				t.Errorf("%s: got %s (%s), want last def", file, said(id), id.Reason)
			}
		}
	})
}
