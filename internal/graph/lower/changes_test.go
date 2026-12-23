package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// The answers to whether a test returns at a statement.
const (
	always = "always"
	never  = "never"
	maybe  = "maybe"
)

// surrounding is what the tests of a surface stand in. The body takes the place
// of BODY and declarations that of REST.
var surrounding = map[string]struct{ path, source, indent string }{
	"go":         {"a_test.go", "package a\n\nimport \"testing\"\n\nREST\n\nfunc TestA(t *testing.T) {\nBODY\n}\n", "\t"},
	"py":         {"test_a.py", "REST\n\n\ndef test_a():\nBODY\n", "    "},
	"py recwarn": {"test_a.py", "REST\n\n\ndef test_a(recwarn):\nBODY\n", "    "},
}

// change is a body in which something may have changed a value, and one that is
// like it but changes nothing that is asked for. Where nothing changed the
// definite answer has to stay.
type change struct {
	name, surface, rest string
	changed, now        string // the body, and whether it returns
	control, still      string
	controlRest         string // if it is not rest
}

func (c change) returns(t *testing.T, body, rest string) string {
	t.Helper()
	in := surrounding[c.surface]
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for i := range lines {
		lines[i] = in.indent + lines[i]
	}
	source := strings.NewReplacer("BODY", strings.Join(lines, "\n"), "REST", rest).Replace(in.source)
	surface, ok := language.ForPath(in.path)
	if !ok {
		t.Fatalf("no surface for %s", in.path)
	}
	tree, err := syntax.Parse(in.path, surface, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	set := frameworks.Builtin()
	p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	l := New(p, set, lifecycle.New(p, set, nil))
	if len(tree.Losses()) > 0 {
		t.Fatalf("the grammar cannot read\n%s", source)
	}
	tests, _, err := l.File(tree)
	if err != nil || len(tests) != 1 {
		t.Fatalf("%d tests and %v from\n%s", len(tests), err, source)
	}
	return returned(tests[0])
}

// returned says whether the paths of a test end in a return.
func returned(t *graph.Test) string {
	is, not := 0, 0
	for _, p := range t.Paths {
		if slices.ContainsFunc(p.Exits, func(e *graph.Exit) bool { return e.Kind == byReturn }) {
			is++
		} else {
			not++
		}
	}
	switch {
	case not == 0 && is > 0:
		return always
	case is == 0:
		return never
	}
	return maybe
}

func TestWhatMayHaveChanged(t *testing.T) {
	for _, c := range changes {
		t.Run(c.surface+"/"+c.name, func(t *testing.T) {
			if got := c.returns(t, c.changed, c.rest); got != c.now {
				t.Errorf("returns %s, not %s:\n%s", got, c.now, c.changed)
			}
			rest := c.rest
			if c.controlRest != "" {
				rest = c.controlRest
			}
			if got := c.returns(t, c.control, rest); got != c.still {
				t.Errorf("where nothing changed, returns %s, not %s:\n%s", got, c.still, c.control)
			}
		})
	}
}

const (
	goCounter = "type C struct{ n int }\nfunc (c *C) Inc() { c.n++ }\nfunc (c *C) Get() int { return c.n }"
	pyCounter = "class C:\n    def __init__(self):\n        self.n = 0\n    def inc(self):\n        self.n += 1\n    def get(self):\n        return self.n"
)

var changes = []change{
	// An address leads to the variable.
	{name: "address given away", surface: "go",
		changed: "n := 0\nscan(&n)\nif n == 0 { return }", now: maybe,
		control: "n := 0\nscan(n)\nif n == 0 { return }", still: always},
	{name: "loop over what an address filled", surface: "go",
		changed: "got := []int{}\nfill(&got)\nfor range got { return }", now: maybe,
		control: "got := []int{}\nother := []int{}\nfill(&other)\nfor range got { return }", still: never},
	{name: "address in a structure", surface: "go", rest: "type Options struct{ Out *int }",
		changed: "n := 0\nrun(Options{Out: &n})\nif n == 0 { return }", now: maybe,
		control: "n := 0\nm := 0\nrun(Options{Out: &m})\nif n == 0 { return }", still: always},
	{name: "write through a pointer", surface: "go",
		changed: "n := 0\np := &n\n*p = 1\nif n == 1 { return }", now: always,
		control: "n := 0\nm := 0\np := &m\n*p = 1\nif n == 1 { return }", still: never},
	{name: "member through a pointer", surface: "go", rest: goCounter,
		changed: "c := C{n: 1}\np := &c\np.n = 2\nif c.n == 1 { return }", now: never,
		control: "c := C{n: 1}\nd := C{n: 1}\np := &d\np.n = 2\nif c.n == 1 { return }", still: always},
	{name: "member of a pointer to a literal", surface: "go", rest: goCounter,
		changed: "c := &C{n: 1}\nfill(c)\nif c.n == 1 { return }", now: maybe,
		control: "c := &C{n: 1}\nd := &C{n: 1}\nfill(d)\nif c.n == 1 { return }", still: always},

	// Code that the walk does not see runs what the project has.
	{name: "variable that only the project writes", surface: "py", rest: "on = False\ndef turn():\n    global on\n    on = True",
		changed: "if on:\n    repair()\n    if not on:\n        return", now: maybe,
		control: "if on:\n    repair()\n    if not on:\n        return", still: never, controlRest: "on = False\ndef turn():\n    on = True"},
	{name: "variable that only the project writes", surface: "go", rest: "var on = start()\nfunc turn() { on = true }",
		changed: "if on {\n\trepair()\n\tif !on { return }\n}", now: maybe,
		control: "if on {\n\trepair()\n\tif !on { return }\n}", still: never, controlRest: "var on = start()\nfunc turn() { on := true; use(on) }"},

	// A literal says what a collection holds until something changes it.
	{name: "list given away", surface: "py",
		changed: "out = []\ncollect(out)\nfor x in out:\n    return", now: maybe,
		control: "out = []\ncollect(len(out))\nfor x in out:\n    return", still: never},
	{name: "method of a list", surface: "py",
		changed: "out = []\nout.append(1)\nfor x in out:\n    return", now: maybe,
		control: "out = []\nother = []\nother.append(1)\nfor x in out:\n    return", still: never},
	{name: "another name for a list", surface: "py",
		changed: "out = []\nsame = out\nsame.append(1)\nfor x in out:\n    return", now: maybe,
		control: "out = []\nsame = out\nsame = []\nsame.append(1)\nfor x in out:\n    return", still: never},
	{name: "key of a map", surface: "go",
		changed: "m := map[string]int{}\nm[\"a\"] = 1\nfor range m { return }", now: maybe,
		control: "m := map[string]int{}\nk := map[string]int{}\nk[\"a\"] = 1\nfor range m { return }", still: never},
	{name: "element at an unknown place", surface: "py",
		changed: "xs = [1, 2]\nxs[place()] = 5\nif xs[0] == 1:\n    return", now: maybe,
		control: "xs = [1, 2]\nxs[1] = 5\nif xs[0] == 1:\n    return", still: always},
	{name: "element that was written", surface: "py",
		changed: "xs = [1, 2]\nxs[0] = 5\nif xs[0] == 1:\n    return", now: never,
		control: "xs = [1, 2]\nys = [1, 2]\nys[0] = 5\nif xs[0] == 1:\n    return", still: always},
	{name: "on one path only", surface: "py",
		changed: "xs = []\nif flag():\n    xs.append(1)\nfor x in xs:\n    return", now: maybe,
		control: "xs = []\nys = []\nif flag():\n    ys.append(1)\nfor x in xs:\n    return", still: never},
	{name: "list inside a list", surface: "py",
		changed: "inner = [1]\nouter = [inner]\ninner[0] = 2\nif outer[0][0] == 1:\n    return", now: never,
		control: "inner = [1]\nouter = [inner]\ninner = [2]\nif outer[0][0] == 1:\n    return", still: always},
	{name: "one of several elements", surface: "py",
		changed: "xs = [[1], [1]]\nxs[place()].clear()\nif xs[0][0] == 1:\n    return", now: maybe,
		control: "xs = [[1], [1]]\nys = [[1], [1]]\nys[place()].clear()\nif xs[0][0] == 1:\n    return", still: always},
	{name: "truth of an object that changed", surface: "py",
		changed: "xs = given()\nif xs:\n    pass\nelse:\n    xs.append(1)\n    if xs:\n        return", now: maybe,
		control: "xs = given()\nys = []\nif xs:\n    pass\nelse:\n    ys.append(1)\n    if xs:\n        return", still: never},
	{name: "removed element", surface: "py",
		changed: "d = {'a': 1}\ndel d['a']\nfor k in d:\n    return", now: maybe,
		control: "d = {'a': 1}\ne = {'a': 1}\ndel e['a']\nfor k in d:\n    return", still: always},
	{name: "tuple given away", surface: "py",
		changed: "xs = [1]\nuse(xs)\nif xs[0] == 1:\n    return", now: maybe,
		control: "xs = (1,)\nuse(xs)\nif xs[0] == 1:\n    return", still: always},
	{name: "structure given by value", surface: "go", rest: goCounter,
		changed: "c := C{n: 1}\nuse(&c)\nif c.n == 1 { return }", now: maybe,
		control: "c := C{n: 1}\nuse(c)\nif c.n == 1 { return }", still: always},
	{name: "either of two objects", surface: "py",
		changed: "a = {'n': 1}\nb = {'n': 1}\no = a if flag() else b\no['n'] = 2\nif a['n'] == 1:\n    return", now: maybe,
		control: "a = {'n': 1}\nb = {'n': 1}\no = b if flag() else b\no['n'] = 2\nif a['n'] == 1:\n    return", still: always},

	// Each place has a structure of its own, and shares what the structure leads to.
	{name: "copy of a structure", surface: "go", rest: goCounter,
		changed: "a := C{n: 1}\nb := &a\nb.n = 2\nif a.n == 1 { return }", now: never,
		control: "a := C{n: 1}\nb := a\nb.n = 2\nif a.n == 1 { return }", still: always},
	{name: "structure that was copied before it changed", surface: "go", rest: goCounter,
		changed: "a := C{n: 1}\nb := &a\na.n = 2\nif b.n == 1 { return }", now: never,
		control: "a := C{n: 1}\nb := a\na.n = 2\nif b.n == 1 { return }", still: always},
	{name: "copy of an array", surface: "go",
		changed: "a := []int{1, 5}\nb := a\nb[0] = 2\nif a[0] == 1 { return }", now: never,
		control: "a := [2]int{1, 5}\nb := a\nb[0] = 2\nif a[0] == 1 { return }", still: always},
	{name: "structure from a list", surface: "go", rest: goCounter,
		changed: "a := []C{{n: 1}}\na[0].n = 2\nif a[0].n == 1 { return }", now: never,
		control: "a := []C{{n: 1}}\nb := a[0]\nb.n = 2\nif a[0].n == 1 { return }", still: always},
	{name: "pointer in a list", surface: "go", rest: goCounter,
		changed: "a := []*C{{n: 1}}\nb := a[0]\nb.n = 2\nif a[0].n == 1 { return }", now: never,
		control: "a := map[string]C{\"k\": {n: 1}}\nb := a[\"k\"]\nb.n = 2\nif a[\"k\"].n == 1 { return }", still: always},
	{name: "variable of a loop over structures", surface: "go", rest: goCounter,
		changed: "a := []*C{{n: 1}}\nfor _, x := range a { x.n = 2 }\nif a[0].n == 1 { return }", now: never,
		control: "a := []C{{n: 1}}\nfor _, x := range a { x.n = 2 }\nif a[0].n == 1 { return }", still: always},
	{name: "structure in a structure", surface: "go", rest: goCounter + "\ntype O struct{ in C; to *C }",
		changed: "a := C{n: 1}\no := O{to: &a}\no.to.n = 2\nif a.n == 1 { return }", now: never,
		control: "a := C{n: 1}\no := O{in: a}\no.in.n = 2\nif a.n == 1 { return }", still: always},
	{name: "copy of the structure around one", surface: "go", rest: goCounter + "\ntype O struct{ in C; to *C }",
		changed: "o := O{to: &C{n: 1}}\nq := o\nq.to.n = 2\nif o.to.n == 1 { return }", now: never,
		control: "o := O{in: C{n: 1}}\nq := o\nq.in.n = 2\nif o.in.n == 1 { return }", still: always},
	{name: "structure in an interface", surface: "go", rest: goCounter,
		changed: "a := C{n: 1}\nvar i any = &a\na.n = 2\nif i.(*C).n == 1 { return }", now: never,
		control: "a := C{n: 1}\nvar i any = a\na.n = 2\nif i.(C).n == 1 { return }", still: always},
	{name: "structure as a parameter", surface: "go", rest: goCounter,
		changed: "a := C{n: 1}\nfunc(b *C) { b.n = 2 }(&a)\nif a.n == 1 { return }", now: never,
		control: "a := C{n: 1}\nfunc(b C) { b.n = 2 }(a)\nif a.n == 1 { return }", still: always},
	{name: "structure as a receiver", surface: "go",
		rest:        "type C struct{ n int }\nfunc (c *C) Set(t *testing.T) { c.n = 2; if c.n != 2 { t.Fatal() } }",
		controlRest: "type C struct{ n int }\nfunc (c C) Set(t *testing.T) { c.n = 2; if c.n != 2 { t.Fatal() } }",
		changed:     "a := C{n: 1}\nb := a\nb.Set(t)\nif b.n == 1 { return }", now: never,
		control: "a := C{n: 1}\nb := &a\nb.Set(t)\nif a.n == 1 { return }", still: always},
	{name: "receiver that is one of two copies", surface: "go",
		rest:    "type C struct{ n int }\nfunc (c *C) Set(t *testing.T) { c.n = 2; if c.n != 2 { t.Fatal() } }",
		changed: "a := C{n: 1}\nb := &a\nb.Set(t)\nif a.n == 1 { return }", now: never,
		control: "a := C{n: 1}\nb := a\nb.Set(t)\nif a.n == 1 { return }", still: always},
	{name: "value whose type is not known", surface: "go",
		changed: "a := away()\na.n = 1\nb := a\nb.n = 2\nif a.n == 1 { return }", now: maybe,
		control: "a := away()\na.n = 1\nb := away()\nb.n = 2\nif a.n == 1 { return }", still: always},
	{name: "pointer to a field", surface: "go", rest: goCounter,
		changed: "a := C{n: 1}\np := &a.n\n*p = 2\nif a.n == 1 { return }", now: never,
		control: "a := C{n: 1}\nb := a\np := &b.n\n*p = 2\nif a.n == 1 { return }", still: always},
	{name: "pointer to an element", surface: "go",
		changed: "a := []int{1, 5}\np := &a[0]\na[1] = 6\n*p = 2\nif a[0] == 1 { return }", now: never,
		control: "a := []int{1, 5}\np := &a[1]\n*p = 2\nif a[0] == 1 { return }", still: always},
	{name: "pointer that is copied", surface: "go", rest: goCounter,
		changed: "a := &C{n: 1}\np := new(a)\n(*p).n = 2\nif a.n == 1 { return }", now: never,
		control: "a := C{n: 1}\np := new(a)\np.n = 2\nif a.n == 1 { return }", still: always},

	// An array is as long as its type says.
	{name: "elements that an array does not write", surface: "go",
		changed: "for range [3]int{} { return }", now: always,
		control: "for range []int{} { return }", still: never},
	{name: "length by the last place", surface: "go",
		changed: "for i := range [3]int{7} { if i == 0 { continue }; return }", now: maybe,
		control: "for i := range []int{7} { if i == 0 { continue }; return }", still: never},

	// Only whole numbers are certain not to divide by zero.
	{name: "remainder that is a format", surface: "py",
		changed: "try:\n    '%d' % 0\nexcept:\n    return", now: maybe,
		control: "try:\n    7 % 0\nexcept:\n    return", still: always},
	{name: "remainder under a type above its failure", surface: "py",
		changed: "try:\n    '%d' % 0\nexcept Exception:\n    return", now: maybe,
		control: "try:\n    7 % 0\nexcept Exception:\n    return", still: always},
	{name: "division under a type above its failure", surface: "py",
		changed: "try:\n    away() / 0\nexcept Exception:\n    return", now: maybe,
		control: "try:\n    1 / 0\nexcept Exception:\n    return", still: always},
	{name: "division under another type", surface: "py",
		changed: "try:\n    1 / 0\nexcept ValueError:\n    return", now: never,
		control: "try:\n    1 / 0\nexcept ArithmeticError:\n    return", still: always},
	{name: "division by a type that is not known", surface: "py",
		changed: "try:\n    away() / 0\nexcept:\n    return", now: maybe,
		control: "try:\n    1 / 0\nexcept:\n    return", still: always},

	// What zip and enumerate give is empty after it was gone through.
	{name: "iterator that was used", surface: "py",
		changed: "p = enumerate(['a'])\nfor x in p:\n    pass\nfor x in p:\n    return", now: maybe,
		control: "p = enumerate(['a'])\nfor x in p:\n    return", still: always},
	{name: "iterator over a list that is used twice", surface: "py",
		changed: "p = zip([1], [2])\nlist(p)\nfor x in p:\n    return", now: maybe,
		control: "p = ['a']\nfor x in enumerate(p):\n    pass\nfor x in enumerate(p):\n    return", still: always},

	// A function changes what it is given, or does not.
	{name: "method that writes", surface: "go", rest: goCounter,
		changed: "c := &C{n: 1}\nc.Inc()\nif c.n == 1 { return }", now: maybe,
		control: "c := &C{n: 1}\nc.Get()\nif c.n == 1 { return }", still: always},
	{name: "function that writes a member", surface: "py",
		rest:        "def rename(u):\n    u['n'] = 2",
		controlRest: "def rename(u):\n    return u['n']",
		changed:     "u = {'n': 1}\nrename(u)\nif u['n'] == 1:\n    return", now: maybe,
		control: "u = {'n': 1}\nrename(u)\nif u['n'] == 1:\n    return", still: always},
	{name: "function that writes through another name", surface: "py",
		rest:        "def rename(u):\n    v = u\n    v['n'] = 2",
		controlRest: "def rename(u):\n    v = {}\n    v['n'] = 2",
		changed:     "u = {'n': 1}\nrename(u)\nif u['n'] == 1:\n    return", now: maybe,
		control: "u = {'n': 1}\nrename(u)\nif u['n'] == 1:\n    return", still: always},
	{name: "function that hands on what it got", surface: "py",
		rest:        "def deep(u):\n    u['n'] = 2\ndef rename(u):\n    deep(u)",
		controlRest: "def deep(u):\n    u['n'] = 2\ndef rename(u):\n    deep({})",
		changed:     "u = {'n': 1}\nrename(u)\nif u['n'] == 1:\n    return", now: maybe,
		control: "u = {'n': 1}\nrename(u)\nif u['n'] == 1:\n    return", still: always},
	{name: "function that writes to what it got, beside another value", surface: "py",
		rest:    "def rename(u):\n    u['n'] = 2",
		changed: "u, o = {'n': 1}, {'n': 1}\nrename(u)\nif u['n'] == 1:\n    return", now: maybe,
		control: "u, o = {'n': 1}, {'n': 1}\nrename(u)\nif o['n'] == 1:\n    return", still: always},
	{name: "function that drops a value", surface: "go",
		rest:        "func rename(u map[string]int) { _ = len(u); u[\"n\"] = 2 }",
		controlRest: "func rename(u map[string]int) { _ = len(u) }",
		changed:     "u := map[string]int{\"n\": 1}\nrename(u)\nif u[\"n\"] == 1 { return }", now: maybe,
		control: "u := map[string]int{\"n\": 1}\nrename(u)\nif u[\"n\"] == 1 { return }", still: always},
	{name: "method that calls one that writes", surface: "py",
		rest:        pyCounter + "\n    def twice(self):\n        self.inc()\n        self.inc()",
		controlRest: pyCounter + "\n    def twice(self):\n        self.get()\n        self.get()",
		changed:     "c = C()\nc.n = 1\nc.twice()\nif c.n == 1:\n    return", now: maybe,
		control: "c = C()\nc.n = 1\nc.twice()\nif c.n == 1:\n    return", still: always},

	// An operator, a text and a member can run code of a class.
	{name: "operator that changes its object", surface: "py",
		rest: "class Box:\n    def __iadd__(self, o):\n        self.n = 2\n        return self", controlRest: "class Box:\n    def __iadd__(self, o):\n        return self",
		changed: "b = Box()\nb.n = 1\nc = b\nb += 1\nif c.n == 1:\n    return", now: maybe,
		control: "b = Box()\nb.n = 1\nc = b\nb += 1\nif c.n == 1:\n    return", still: always},
	{name: "operator that writes a list", surface: "py",
		rest: "rows = []\nclass Box:\n    def __iadd__(self, o):\n        rows.append(o)\n        return self", controlRest: "rows = []\nclass Box:\n    def __iadd__(self, o):\n        return self",
		changed: "rows.clear()\nb = Box()\nb += 1\nif len(rows) == 0:\n    return", now: maybe,
		control: "xs = []\nb = Box()\nb += 1\nif len(xs) == 0:\n    return", still: always},
	{name: "comparison that changes its object", surface: "py",
		rest: "class Box:\n    def __eq__(self, o):\n        self.n = 2", controlRest: "class Box:\n    def __eq__(self, o):\n        return o.n == 1",
		changed: "b = Box()\nb.n = 1\nb == 3\nif b.n == 1:\n    return", now: maybe,
		control: "b = Box()\nb.n = 1\nb == 3\nif b.n == 1:\n    return", still: always},
	{name: "operator of a base that changes the object", surface: "py",
		rest: "class Box:\n    def __add__(self, o):\n        self.n = 2\nclass Sub(Box):\n    pass", controlRest: "class Box:\n    def __add__(self, o):\n        return 2\nclass Sub(Box):\n    pass",
		changed: "b = Sub()\nb.n = 1\nb + 3\nif b.n == 1:\n    return", now: maybe,
		control: "b = Sub()\nb.n = 1\nb + 3\nif b.n == 1:\n    return", still: always},
	{name: "text that changes its object", surface: "py",
		rest: "class Box:\n    def __str__(self):\n        self.n = 2", controlRest: "class Box:\n    def __str__(self):\n        return ''",
		changed: "b = Box()\nb.n = 1\nstr(b)\nif b.n == 1:\n    return", now: maybe,
		control: "b = Box()\nb.n = 1\nstr(b)\nif b.n == 1:\n    return", still: always},
	{name: "text in a template that changes its object", surface: "py",
		rest: "class Box:\n    def __str__(self):\n        self.n = 2", controlRest: "class Box:\n    def __str__(self):\n        return ''",
		changed: "b = Box()\nb.n = 1\nf'{b}'\nif b.n == 1:\n    return", now: maybe,
		control: "b = Box()\nb.n = 1\nf'{b}'\nif b.n == 1:\n    return", still: always},
	{name: "member that code of the class sets", surface: "py",
		rest: "class Box:\n    @property\n    def n(self):\n        return self.m\n    @n.setter\n    def n(self, v):\n        self.m = v + 1", controlRest: "class Box:\n    pass",
		changed: "b = Box()\nb.n = 1\nif b.n == 1:\n    return", now: maybe,
		control: "b = Box()\nb.n = 1\nif b.n == 1:\n    return", still: always},
	{name: "member that code of the class gives", surface: "py",
		rest: "class Box:\n    k = 0\n    @property\n    def n(self):\n        self.k += 1\n        return self.k", controlRest: "class Box:\n    @property\n    def n(self):\n        return 1",
		changed: "b = Box()\na = b.n\nif a == b.n:\n    return", now: maybe,
		control: "b = Box()\na = b.n\nif a == b.n:\n    return", still: maybe},
	{name: "annotation with a row", surface: "py",
		rest:    "import dataclasses\nimport make",
		changed: "@make.dataclass\nclass A:\n    n: int = 0\nreturn", now: maybe,
		control: "@dataclasses.dataclass\nclass A:\n    n: int = 0\nreturn", still: always},

	// What stands on a function or class, and in the head of a class, is code.
	{name: "class that stands on a function", surface: "py",
		rest:    "class Q:\n    def __init__(self, f):\n        self.f = f\n    def __call__(self):\n        return 1",
		changed: "@Q\ndef get():\n    return 2\nif get() == 2:\n    return", now: maybe,
		control: "def get():\n    return 2\nif get() == 2:\n    return", still: always},
	{name: "call in the head of a class", surface: "py",
		rest: "def base():\n    raise ValueError()", controlRest: "def base():\n    return object",
		changed: "class A(base()):\n    pass\nreturn", now: never,
		control: "class A(base()):\n    pass\nreturn", still: always},
	{name: "function that stands on a class", surface: "py",
		rest: "def mark(c):\n    raise ValueError()", controlRest: "def mark(c):\n    return c",
		changed: "@mark\nclass A:\n    pass\nreturn", now: never,
		control: "@mark\nclass A:\n    pass\nreturn", still: always},
	{name: "function that stands on a method", surface: "py",
		rest: "def mark(c):\n    raise ValueError()", controlRest: "def mark(c):\n    return c",
		changed: "class A:\n    @mark\n    def go(self):\n        pass\nreturn", now: never,
		control: "class A:\n    @mark\n    def go(self):\n        pass\nreturn", still: always},
	{name: "unknown function that stands on a method", surface: "py",
		changed: "class A:\n    @make\n    def p(self):\n        return 1\nreturn", now: maybe,
		control: "class A:\n    @property\n    def p(self):\n        return 1\n    @p.setter\n    def p(self, v):\n        pass\nreturn", still: always},

	// What a resource does with a failure in its block, and what it gives.
	{name: "resource whose method returns true", surface: "py",
		rest: "class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        return True", controlRest: "class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        print(a)",
		changed: "with Q():\n    raise ValueError()\nreturn", now: always,
		control: "with Q():\n    raise ValueError()\nreturn", still: never},
	{name: "resource whose method decides", surface: "py",
		rest: "class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        return a[0] is ValueError", controlRest: "class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        return False",
		changed: "with Q():\n    raise ValueError()\nreturn", now: maybe,
		control: "with Q():\n    raise ValueError()\nreturn", still: never},
	{name: "resource with the method of its base", surface: "py",
		rest: "class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        return True\nclass R(Q):\n    pass", controlRest: "class Q:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        return None\nclass R(Q):\n    pass",
		changed: "r = R()\nwith r:\n    raise ValueError()\nreturn", now: always,
		control: "r = R()\nwith r:\n    raise ValueError()\nreturn", still: never},
	{name: "resource that nothing describes", surface: "py",
		changed: "with make():\n    raise ValueError()\nreturn", now: maybe,
		control: "with open('a'):\n    raise ValueError()\nreturn", still: never},
	{name: "file in a variable", surface: "py",
		changed: "f = make('a')\nwith f:\n    raise ValueError()\nreturn", now: maybe,
		control: "f = open('a')\nwith f:\n    raise ValueError()\nreturn", still: never},
	{name: "what a resource gives", surface: "py",
		rest: "class Box:\n    def __enter__(self):\n        return 5\n    def __exit__(self, *a):\n        pass", controlRest: "class Box:\n    def __enter__(self):\n        return 6\n    def __exit__(self, *a):\n        pass",
		changed: "with Box() as b:\n    if b == 5:\n        return", now: always,
		control: "with Box() as b:\n    if b == 5:\n        return", still: never},
	{name: "resource that writes when it is closed", surface: "py",
		rest: "class Box:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        self.n = 2", controlRest: "class Box:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        print(a)",
		changed: "b = Box()\nb.n = 1\nwith b:\n    pass\nif b.n == 1:\n    return", now: maybe,
		control: "b = Box()\nb.n = 1\nwith b:\n    pass\nif b.n == 1:\n    return", still: always},
	{name: "resource that fails when it is opened", surface: "py",
		rest: "class Box:\n    def __enter__(self):\n        raise ValueError()\n    def __exit__(self, *a):\n        pass", controlRest: "class Box:\n    def __enter__(self):\n        return self\n    def __exit__(self, *a):\n        pass",
		changed: "with Box():\n    return", now: never,
		control: "with Box():\n    return", still: always},

	// Code that is not known can write what stands outside the functions.
	{name: "variable outside the functions", surface: "go", rest: "var n int",
		changed: "n = 1\naway()\nif n == 1 { return }", now: maybe,
		control: "away()\nn = 1\nif n == 1 { return }", still: always},
	{name: "variable outside the functions, on one path", surface: "go", rest: "var n int",
		changed: "c := given()\nn = 1\nif c { away() }\nif n == 1 { return }", now: maybe,
		control: "c := given()\nn = 1\nif c { away(); n = 1 }\nif n == 1 { return }", still: always},
	{name: "variable outside the functions, written on one path before a call", surface: "go", rest: "var n int",
		changed: "c := given()\nif c { n = 1 }\naway()\nif n == 1 { return }", now: maybe,
		control: "c := given()\naway()\nif c { n = 1 } else { n = 1 }\nif n == 1 { return }", still: always},
	{name: "member lost on one path and written again, lost on the other", surface: "py",
		changed: "a = make()\na.n = 1\nif flag():\n    touch(a)\n    a.n = 1\nelse:\n    send(a)\nif a.n == 1:\n    return", now: maybe,
		control: "a = make()\na.n = 1\nif flag():\n    touch(a)\n    a.n = 1\nelse:\n    send(a)\n    a.n = 1\nif a.n == 1:\n    return", still: always},
	{name: "variable of the module", surface: "py", rest: "n = 0",
		changed: "global n\nn = 1\naway()\nif n == 1:\n    return", now: maybe,
		control: "global n\naway()\nn = 1\nif n == 1:\n    return", still: always},
	{name: "variable of the module, read between two calls", surface: "py", rest: "n = 0",
		changed: "global n\nn = 1\naway()\nm = n\naway()\nif n == 1:\n    return", now: maybe,
		control: "global n\nn = 1\nm = n\naway()\nif m == 1:\n    return", still: always},

	// A goroutine runs beside the test.
	{name: "goroutine that writes", surface: "go",
		changed: "done := false\ngo func() { done = true }()\nif !done { return }", now: maybe,
		control: "done := false\ngo func() { done := true; _ = done }()\nif !done { return }", still: always},
	{name: "goroutine without an end", surface: "go",
		changed: "n := 0\ngo func() { for { n = 1 } }()\nif n == 0 { return }", now: maybe,
		control: "n := 0\nm := 0\ngo func() { for { m = 1 } }()\nif n == 0 { return }", still: always},

	// A loop starts where any iteration before it may have ended.
	{name: "call in a loop that writes", surface: "py",
		changed: "n = 0\ndef inc():\n    nonlocal n\n    n = 1\nfor x in things():\n    if n == 1:\n        return\n    inc()", now: maybe,
		control: "n = 0\ndef inc():\n    n = 1\nfor x in things():\n    if n == 1:\n        return\n    inc()", still: never},
	{name: "method in a loop that writes", surface: "go", rest: goCounter,
		changed: "c := &C{n: 0}\nfor range things() {\nif c.n == 1 { return }\nc.Inc()\n}", now: maybe,
		control: "c := &C{n: 0}\nfor range things() {\nif c.n == 1 { return }\nc.Get()\n}", still: never},
	{name: "list filled in a loop", surface: "py",
		changed: "out = []\nfor x in things():\n    for y in out:\n        return\n    out.append(x)", now: maybe,
		control: "out = []\nother = []\nfor x in things():\n    for y in out:\n        return\n    other.append(x)", still: never},
	{name: "cases that a loop hands on", surface: "py",
		changed: "cases = [{'n': 1}, {'n': 2}]\nfor c in cases:\n    use(cases)\nfor c in cases:\n    return", now: maybe,
		control: "cases = [{'n': 1}, {'n': 2}]\nfor c in cases:\n    use(c)\nfor c in cases:\n    return", still: always},

	// A value that says whether it is there comes with the answer.
	{name: "element with its success", surface: "go",
		changed: "m := map[string][]int{\"k\": {1, 2}}\nv, ok := m[\"k\"]\n_ = v\nif ok == 2 { return }", now: maybe,
		control: "v, ok := 1, 2\n_ = v\nif ok == 2 { return }", still: always},

	// What gave no value still has a place.
	{name: "element without a value", surface: "py", rest: "def nothing():\n    assert True",
		changed: "rs = [nothing(), 2]\nif rs[0] == 2:\n    return", now: maybe,
		control: "rs = [1, 2]\nif rs[1] == 2:\n    return", still: always},
	{name: "loop over what has no value", surface: "py", rest: "def nothing():\n    assert True",
		changed: "for r in [nothing()]:\n    return", now: always,
		control: "for r in []:\n    return", still: never},
	{name: "subject without a value", surface: "py", rest: "def nothing():\n    assert True",
		changed: "match nothing():\n    case 1:\n        return", now: maybe,
		control: "match 1:\n    case 1:\n        return", still: always},

	// What a literal says.
	{name: "spread after a key", surface: "py",
		changed: "o = given()\nd = {'a': 1, **o}\nif d['a'] == 1:\n    return", now: maybe,
		control: "o = given()\nd = {**o, 'a': 1}\nif d['a'] == 1:\n    return", still: always},
	{name: "a key twice", surface: "py",
		changed: "d = {'a': 1, 'a': 2}\nif d['a'] == 1:\n    return", now: never,
		control: "d = {'a': 1, 'b': 2}\nif d['a'] == 1:\n    return", still: always},
	{name: "element after one with a place", surface: "go",
		changed: "xs := []int{2: 10, 20}\nif xs[1] == 20 { return }", now: maybe,
		control: "xs := []int{2: 10, 20}\nif xs[3] == 20 { return }", still: always},
	{name: "attribute with the name of a key", surface: "py",
		changed: "d = {'items': 1}\nif d.items == 1:\n    return", now: maybe,
		control: "d = {'items': 1}\nif d['items'] == 1:\n    return", still: always},

	// What one loop variable is.
	{name: "place in a list", surface: "go",
		changed: "for i := range []int{5} { if i == 5 { return } }", now: never,
		control: "for _, x := range []int{5} { if x == 5 { return } }", still: always},
	{name: "key of a map in a loop", surface: "py",
		changed: "for k in {'a': 1}:\n    if k == 1:\n        return", now: maybe,
		control: "for k in [1]:\n    if k == 1:\n        return", still: always},

	// What a failure is.
	{name: "failure that is given", surface: "py", rest: "def fail_with(e):\n    raise e",
		changed: "try:\n    fail_with(make())\nexcept ValueError:\n    return", now: maybe,
		control: "try:\n    raise ValueError('a')\nexcept ValueError:\n    return", still: always},
	{name: "failure that a function makes", surface: "py", rest: "def failure():\n    return ValueError('a')",
		changed: "try:\n    raise failure()\nexcept ValueError:\n    return", now: always,
		control: "try:\n    raise KeyError('a')\nexcept ValueError:\n    return\nexcept KeyError:\n    pass", still: never},
	{name: "types in a variable", surface: "py", rest: "ERRORS = (KeyError, ValueError)",
		changed: "try:\n    raise ValueError('a')\nexcept ERRORS:\n    return\nexcept ValueError:\n    pass", now: maybe,
		control: "try:\n    raise ValueError('a')\nexcept (KeyError, ValueError):\n    return\nexcept ValueError:\n    pass", still: always},

	// An object can say that it is false, and a spread takes places.
	{name: "object that can be false", surface: "py", rest: pyCounter,
		changed: "c = C()\nif c:\n    return", now: maybe,
		control: "c = C()\nc = lambda: 1\nif c:\n    return", still: always},
	{name: "provided value that can be false", surface: "py recwarn",
		changed: "if recwarn:\n    return", now: maybe,
		control: "recwarn = lambda: 1\nif recwarn:\n    return", still: always},
	{name: "place after a spread", surface: "py", rest: "def third(a, b, c):\n    assert True\n    return a",
		changed: "if third(*pair(), 3) == 3:\n    return", now: maybe,
		control: "if third(3, *pair()) == 3:\n    return", still: always},
}

// Where the text keys of a map are its members, both ways to write one lead to
// the same place.
func TestMemberByItsKey(t *testing.T) {
	t.Parallel()
	after := func(surface, key string) string {
		o := st.N(syntax.Collection, st.A(syntax.AttrForm, "map"), st.P(syntax.PartEntries,
			st.N(syntax.Entry, st.P(syntax.PartKey, st.Lit("text", "a")), st.P(syntax.PartValue, st.Lit("number", "1")))))
		write := st.N(syntax.Binding,
			st.P(syntax.PartTargets, st.N(syntax.Index, st.P(syntax.PartObject, st.Name("o")), st.P(syntax.PartKeys, st.Lit("text", key)))),
			st.P(syntax.PartValues, st.Lit("number", "2")))
		is := st.N(syntax.OperatorNode, st.A(syntax.AttrOps, string(syntax.OpEq)), st.P(syntax.PartOperands, st.Dot(st.Name("o"), "a"), st.Lit("number", "1")))
		return returned(lowered(t, surface, st.Func("test", st.Let("o", o), write,
			when(st.N(syntax.Arm, st.P(syntax.PartTest, is), st.P(syntax.PartBody, st.Block(returns())))))).test)
	}
	for _, c := range []struct{ surface, key, want string }{
		{"js", "a", never}, {"js", "b", always}, {"py", "a", maybe}, {"py", "b", maybe},
	} {
		if got := after(c.surface, c.key); got != c.want {
			t.Errorf("%s, after a write of %s: returns %s, not %s", c.surface, c.key, got, c.want)
		}
	}
}

func TestSizeOfALiteral(t *testing.T) {
	t.Parallel()
	entry := func(value draft) draft { return st.N(syntax.Entry, st.P(syntax.PartValue, value)) }
	keyed := func(key, value draft) draft {
		return st.N(syntax.Entry, st.P(syntax.PartKey, key), st.P(syntax.PartValue, value))
	}
	one := func() draft { return st.Lit("number", "1") }
	two := func() draft { return st.Lit("number", "2") }
	for _, c := range []struct {
		name, form  string
		entries     []draft
		least, most int
	}{
		{"names in a list", "list", drafts{entry(st.Name("a")), entry(st.Name("b"))}, 2, 2},
		{"names in a set", "set", drafts{entry(st.Name("a")), entry(st.Name("b"))}, 1, 2},
		{"one name in a set", "set", drafts{entry(st.Name("a"))}, 1, 1},
		{"equal literals in a set", "set", drafts{entry(one()), entry(one())}, 1, 1},
		{"different literals in a set", "set", drafts{entry(one()), entry(two())}, 2, 2},
		{"names as keys", "map", drafts{keyed(st.Name("a"), one()), keyed(st.Name("b"), one())}, 1, 2},
		{"one key twice", "map", drafts{keyed(one(), one()), keyed(one(), two())}, 1, 1},
		{"different keys", "map", drafts{keyed(one(), one()), keyed(two(), one())}, 2, 2},
		{"spread", "list", drafts{entry(st.Name("a")), st.N(syntax.Entry, st.A(syntax.AttrSpread, "list"), st.P(syntax.PartValue, st.Name("b")))}, 1, -1},
		{"nothing", "list", nil, 0, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			options := []st.Option{st.A(syntax.AttrForm, c.form)}
			if len(c.entries) > 0 {
				options = append(options, st.P(syntax.PartEntries, c.entries...))
			}
			w := lowered(t, "py", st.Func("test", st.Let("x", st.N(syntax.Collection, options...))))
			i := slices.IndexFunc(w.test.Values, func(v *graph.Value) bool { return v.Kind == collectionKind })
			if i < 0 {
				t.Fatal("no collection")
			}
			if least, most := w.size(w.test.Values[i]); least != c.least || most != c.most {
				t.Errorf("%d to %d elements, not %d to %d", least, most, c.least, c.most)
			}
		})
	}
}

// A part that decides what runs and that no rule read is not a part that the
// source leaves out.
func TestDecidingPartThatWasNotRead(t *testing.T) {
	t.Parallel()
	unread := func() st.Option { return st.P(syntax.PartUnread, opaque()) }
	for _, c := range []struct {
		name string
		test func(more ...st.Option) draft
	}{
		{"test of an arm", func(more ...st.Option) draft {
			return when(st.N(syntax.Arm, append(more, st.P(syntax.PartBody, st.Block(returns())))...))
		}},
		{"test of a loop", func(more ...st.Option) draft {
			return st.N(syntax.Loop, append(more, st.P(syntax.PartBody, st.Block(returns())))...)
		}},
		{"types of a handler", func(more ...st.Option) draft {
			return try(st.Block(throws("TypeError")), st.P(syntax.PartHandlers, st.N(syntax.Handler, append(more, st.P(syntax.PartBody, st.Block(returns())))...)))
		}},
	} {
		if got := returned(lowered(t, "py", st.Func("test", c.test(unread()))).test); got != maybe {
			t.Errorf("%s: returns %s, not %s", c.name, got, maybe)
		}
		if got := returned(lowered(t, "py", st.Func("test", c.test())).test); got != always {
			t.Errorf("%s: without one, returns %s, not %s", c.name, got, always)
		}
	}
	// A skip whose row asks for a condition that the call does not show.
	expect(t, test(func() drafts { return drafts{on("skipif"), on("check", "b")} }), "skip", "truthy b")
	expect(t, test(func() drafts { return drafts{on("skip"), on("check", "b")} }), "skip")
}
