package lower

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
	return returned(testOf(t, c.surface, body, rest))
}

// testOf reads the one test that has a body.
func testOf(t *testing.T, surface, body, rest string) *graph.Test {
	t.Helper()
	in := surrounding[surface]
	lines := strings.Split(strings.TrimSpace(body), "\n")
	for i := range lines {
		lines[i] = in.indent + lines[i]
	}
	source := strings.NewReplacer("BODY", strings.Join(lines, "\n"), "REST", rest).Replace(in.source)
	lang, ok := language.ForPath(in.path)
	if !ok {
		t.Fatalf("no surface for %s", in.path)
	}
	tree, err := syntax.Parse(in.path, lang, []byte(source))
	if err != nil {
		t.Fatal(err)
	}
	set := frameworks.Builtin()
	l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
	if len(tree.Losses()) > 0 {
		t.Fatalf("the grammar cannot read\n%s", source)
	}
	tests, _, err := l.File(tree, graph.FileLimit)
	if err != nil || len(tests) != 1 {
		t.Fatalf("%d tests and %v from\n%s", len(tests), err, source)
	}
	return tests[0]
}

// returned says whether the paths of a test end in a return.
func returned(t *graph.Test) string {
	if len(t.Paths) == 0 {
		return "empty"
	}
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

// The condition of a loop is one call in the source, however often it is asked.
func TestConditionIsRecordedOnce(t *testing.T) {
	for _, times := range []string{"for next(&n) { n++ }", "if next(&n) { n++ }"} {
		test := testOf(t, "go", "n := 0\n"+times, "func next(n *int) bool { *n++; return *n < 3 }")
		calls := 0
		for _, op := range test.Operations {
			if op.Name == "next" {
				calls++
			}
		}
		if calls != 1 {
			t.Errorf("%d calls of next in %s", calls, times)
		}
	}
}

// A loop that counts up to the size of a list says as much of its first round as
// one that goes through the list.
func TestCountingSaysWhatGoingThroughSays(t *testing.T) {
	const rest = "func made() []int { return given }\nvar given []int"
	for _, list := range []string{"away()", "made()", "given", "[]int{}", "[]int{1, 2}", "append(given, 1)"} {
		says := func(loop string) string {
			test := testOf(t, "go", "xs := "+list+"\n"+loop+" { if len(xs) == 7 { t.Fatal() } }", rest)
			var out []string
			for _, p := range test.Paths {
				for _, v := range p.Visits {
					out = append(out, fmt.Sprint(v.Iterations, p.Unknown))
				}
			}
			slices.Sort(out)
			return strings.Join(slices.Compact(out), ", ")
		}
		through, counted := says("for range xs"), says("for i := 0; i < len(xs); i++")
		if through != counted || through == "" {
			t.Errorf("%s: %q through the list, and %q by counting", list, through, counted)
		}
	}
}

// A null return is empty only when the language rule and resolved result type
// establish empty iteration (Go slice/map), never for channels, array pointers,
// shadowed nil, or languages where null is not an empty iterable.
func TestNullCollectionReturn(t *testing.T) {
	for _, c := range []struct {
		name, surface, body, rest, want string
	}{
		{"go nil slice", "go", "for range fetch() { return }", "func fetch() []error { return nil }", never},
		{"go nil map", "go", "for range fetch() { return }", "func fetch() map[string]int { return nil }", never},
		{"go nil channel", "go", "for range fetch() { return }", "func fetch() chan int { return nil }", maybe},
		{"go nil array pointer", "go", "for range fetch() { return }", "func fetch() *[3]int { return nil }", maybe},
		{"go shadowed nil slice", "go", "for range fetch() { return }", "var given []error\nfunc fetch() []error { nil := given; return nil }", maybe},
		{"py None return", "py", "for _ in fetch():\n    return", "def fetch():\n    return None", maybe},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := returned(testOf(t, c.surface, c.body, c.rest)); got != c.want {
				t.Errorf("returns %s, want %s", got, c.want)
			}
		})
	}
}

// Loop uncertainty marks checks whose execution depends on an unproved loop
// outcome (including a body or continuation after an unknown iterable or a nil
// channel, which blocks) as unknown under OnModeledPath, without invalidating
// checks before the loop or checks after a finite iterable.
func TestLoopUncertaintyPathOrder(t *testing.T) {
	for _, c := range []struct {
		name     string
		surface  string
		body     string
		rest     string
		checkIdx int
		wantOn   bool
		wantKnow bool
	}{
		{"check before uncertain loop", "py", "assert first()\nfor x in unknown():\n    return", "", 0, true, true},
		{"check in uncertain loop body", "py", "for x in unknown():\n    assert x", "", 0, false, false},
		{"check in unproved slice var loop body", "go", "for _, x := range rows {\n    if x != 1 {\n        t.Fatal(x)\n    }\n}", "var rows []int", 0, false, false},
		{"check after finite literal slice loop", "go", "for range []int{1, 2} {\n}\nif got() != 1 {\n    t.Fatal()\n}", "", 0, true, true},
		{"check after finite comprehension loop", "py", "import sys\nfor x in [a for a in sys.argv[1:]]:\n    pass\nassert after()", "", 0, true, true},
		{"check after finite argv loop that exits", "py", "import sys\nfor x in sys.argv[1:]:\n    return\nassert after()", "", 0, true, true},
		{"check in nil channel loop body", "go", "for x := range nilChan() {\n    if x != 1 {\n        t.Fatal(x)\n    }\n}", "func nilChan() chan int { return nil }", 0, false, false},
		{"check after nil channel empty loop", "go", "for range nilChan() {\n}\nif got() != 1 {\n    t.Fatal()\n}", "func nilChan() chan int { return nil }", 0, false, false},
		{"check after inferred channel helper loop", "go", "ch := makeChan()\nfor range ch {\n}\nif got() != 1 {\n    t.Fatal()\n}", "func makeChan() chan int { return make(chan int) }", 0, false, false},
		{"check after named channel type loop", "go", "for range namedChan() {\n}\nif got() != 1 {\n    t.Fatal()\n}", "type Ch chan int\nfunc namedChan() Ch { return nil }", 0, false, false},
		{"check after unresolved iterable loop", "py", "for x in unknown():\n    pass\nassert after()", "", 0, false, false},
		{"check after unproved slice var loop with unresolved call", "go", "for range rows {\n    work()\n}\nif got() != 1 {\n    t.Fatal()\n}", "var rows []int", 0, false, false},
		{"check after body that exits", "py", "for x in unknown():\n    return\nassert after()", "", 0, false, false},
		{"check after finite argv loop", "py", "import sys\nfor x in sys.argv[1:]:\n    pass\nassert after()", "", 0, true, true},
		{"nested body doubt preserved when loop must run", "py", "for x in [1]:\n    try:\n        other()\n        return\n    except Exception:\n        pass\nassert after()", "", 0, false, false},
		{"nested body doubt preserved inside unproved slice var loop", "go", "for range rows {\n    if cond() {\n        return\n    }\n}\nif got() != 1 {\n    t.Fatal()\n}", "var rows []int", 0, false, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			x := testOf(t, c.surface, c.body, c.rest)
			if len(x.Checks) <= c.checkIdx {
				t.Fatalf("got %d checks", len(x.Checks))
			}
			on, known := x.OnModeledPath(x.Checks[c.checkIdx])
			if on != c.wantOn || known != c.wantKnow {
				t.Errorf("OnModeledPath = (%v, %v), want (%v, %v)", on, known, c.wantOn, c.wantKnow)
			}
		})
	}
}

// Independent check-free setup loops and repeated diamonds before a loop
// reconverge without hitting the path limit, preserving post-loop check
// reachability and zero/nonzero visit evidence.
func TestLoopVisitScalingAndReconvergence(t *testing.T) {
	t.Run("sequence of independent setup loops before unconditional check", func(t *testing.T) {
		var body strings.Builder
		body.WriteString("import sys\n")
		for i := range 12 {
			fmt.Fprintf(&body, "for x%d in sys.argv[1:]:\n    setup(x%d)\n", i, i)
		}
		body.WriteString("assert after()\n")
		x := testOf(t, "py", body.String(), "")
		if slices.Contains(x.Reasons, "path limit") {
			t.Fatalf("setup loops hit path limit: reasons=%v paths=%d", x.Reasons, len(x.Paths))
		}
		if len(x.Checks) != 1 {
			t.Fatalf("got %d checks, want 1", len(x.Checks))
		}
		if on, known := x.OnModeledPath(x.Checks[0]); !on || !known {
			t.Errorf("OnModeledPath = (%v, %v), want (true, true)", on, known)
		}
	})

	t.Run("repeated diamonds before a loop reconverge with shared zero visit", func(t *testing.T) {
		var body strings.Builder
		body.WriteString("import sys\n")
		for i := range 10 {
			fmt.Fprintf(&body, "if cond%d():\n    step%d()\n", i, i)
		}
		body.WriteString("for row in sys.argv[1:]:\n    assert row\n")
		x := testOf(t, "py", body.String(), "")
		if slices.Contains(x.Reasons, "path limit") {
			t.Fatalf("diamonds before loop hit path limit: reasons=%v paths=%d", x.Reasons, len(x.Paths))
		}
		var sawZero, sawOne bool
		for _, p := range x.Paths {
			for _, v := range p.Visits {
				if v.Iterations == 0 && !p.Unknown && len(p.Checks) == 0 {
					sawZero = true
				}
				if v.Iterations == 1 && len(p.Checks) == 1 {
					sawOne = true
				}
			}
		}
		if !sawZero || !sawOne {
			t.Errorf("sawZero=%v sawOne=%v, want both true (paths=%d)", sawZero, sawOne, len(x.Paths))
		}
	})
}

// A non-fatal conjunctive check short-circuits when an earlier operand is false,
// runs both operands when the earlier operand is true, splits paths when the
// earlier operand is unknown, and preserves post-check reachability in all cases.
func TestNonFatalConjunctShortCircuit(t *testing.T) {
	const rest = "import \"github.com/stretchr/testify/assert\""
	hasOpOnPath := func(x *graph.Test, name string) bool {
		return slices.ContainsFunc(x.Paths, func(p *graph.Path) bool {
			return slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == name })
		})
	}
	// 1. Short-circuit control: false && right() bypasses right(), post-check still reached.
	short := testOf(t, "go", "assert.True(t, false && right())\nassert.True(t, after())", rest)
	if len(short.Checks) != 2 {
		t.Fatalf("short-circuit: got %d checks, want 2 (false and after)", len(short.Checks))
	}
	if hasOpOnPath(short, "right") {
		t.Error("short-circuit: right() should not run on any path")
	}
	if on, known := short.OnModeledPath(short.Checks[1]); !on || !known {
		t.Errorf("short-circuit: post-check OnModeledPath = (%v, %v), want (true, true)", on, known)
	}

	// 2. Continuing control: true && right() evaluates and checks right(), post-check reached.
	cont := testOf(t, "go", "assert.True(t, true && right())\nassert.True(t, after())", rest)
	if len(cont.Checks) != 3 {
		t.Fatalf("continuing: got %d checks, want 3 (true, right(), after)", len(cont.Checks))
	}
	if !hasOpOnPath(cont, "right") {
		t.Error("continuing: right() should run on a modeled path")
	}
	if on, known := cont.OnModeledPath(cont.Checks[2]); !on || !known {
		t.Errorf("continuing: post-check OnModeledPath = (%v, %v), want (true, true)", on, known)
	}

	// 3. Unknown guard: left() && right() splits into a bypass path (no right() op or check)
	// and a continuing path (both right() op and right() check coincide).
	unk := testOf(t, "go", "assert.True(t, left() && right())\nassert.True(t, after())", rest)
	if len(unk.Checks) != 3 {
		t.Fatalf("unknown guard: got %d checks, want 3 (left(), right(), after)", len(unk.Checks))
	}
	leftChk, rightChk, afterChk := unk.Checks[0], unk.Checks[1], unk.Checks[2]
	sawBypass, sawBoth := false, false
	for _, p := range unk.Paths {
		hasL, hasR, hasA := slices.Contains(p.Checks, leftChk), slices.Contains(p.Checks, rightChk), slices.Contains(p.Checks, afterChk)
		hasROp := slices.ContainsFunc(p.Operations, func(op *graph.Operation) bool { return op.Name == "right" })
		if hasR != hasROp {
			t.Errorf("unknown guard: path has right check=%v but right op=%v (must coincide)", hasR, hasROp)
		}
		if hasL && !hasR && !hasROp && hasA {
			sawBypass = true
		}
		if hasL && hasR && hasROp && hasA {
			sawBoth = true
		}
	}
	if !sawBypass || !sawBoth {
		t.Errorf("unknown guard: sawBypass=%v, sawBoth=%v, want both true", sawBypass, sawBoth)
	}
}

const (
	goCounter = "type C struct{ n int }\nfunc (c *C) Inc() { c.n++ }\nfunc (c *C) Get() int { return c.n }"
	pyCounter = "class C:\n    def __init__(self):\n        self.n = 0\n    def inc(self):\n        self.n += 1\n    def get(self):\n        return self.n"
)

var changes = []change{
	{name: "instance assignment shadows a class attribute", surface: "py",
		rest:    "class Counter:\n    n = 0\ndef update():\n    Counter.n = 1",
		changed: "Counter.n = 0\nupdate()\nif Counter.n == 0:\n    return", now: maybe,
		control: "Counter.n = 0\nc = Counter()\nc.n = 1\nif Counter.n == 0:\n    return", still: always},
	{name: "assignment after receiver mutation", surface: "go", rest: goCounter,
		changed: "c := C{}\nc.n = 3\nc.Inc()\nif c.n == 3 { return }", now: maybe,
		control: "c := C{}\nc.Inc()\nc.n = 3\nif c.n == 3 { return }", still: always},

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
	{name: "member lost on one path and written again, lost on the other", surface: "py", rest: "class Box:\n    pass",
		changed: "a = Box()\na.n = 1\nif flag():\n    touch(a)\n    a.n = 1\nelse:\n    send(a)\nif a.n == 1:\n    return", now: maybe,
		control: "a = Box()\na.n = 1\nif flag():\n    touch(a)\n    a.n = 1\nelse:\n    send(a)\n    a.n = 1\nif a.n == 1:\n    return", still: always},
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
	{name: "loop up to nothing", surface: "go",
		changed: "for i := 0; i < 0; i++ { return }", now: never,
		control: "for i := 0; i < 8192; i++ { return }", still: always},
	{name: "loop up to a bound that is not known", surface: "go",
		changed: "for i := 0; i < bound(); i++ { return }", now: maybe,
		control: "for i := 0; i < 8192; i++ { return }", still: always},
	{name: "loop up to the size of a list", surface: "go",
		changed: "xs := []int{}\nfor i := 0; i < len(xs); i++ { return }", now: never,
		control: "xs := []int{7}\nfor i := 0; i < len(xs); i++ { return }", still: always},
	{name: "while up to nothing", surface: "py",
		changed: "i = 0\nwhile i < 0:\n    return", now: never,
		control: "i = 0\nwhile i < 3:\n    return", still: always},
	{name: "condition that writes", surface: "go", rest: "func next(n *int) bool { *n++; return *n < 3 }",
		changed: "n := 0\nfor next(&n) { return }", now: maybe,
		control: "n := 0\nfor n < 3 { return }", still: always},
	{name: "a later round", surface: "go",
		changed: "for i := 0; i < 3; i++ { if i == 2 { return } }", now: maybe,
		control: "for i := 0; i < 3; i++ { return }", still: always},
	{name: "call in a loop that writes", surface: "py",
		changed: "n = 0\ndef inc():\n    nonlocal n\n    n = 1\nfor x in things():\n    if n == 1:\n        return\n    inc()", now: maybe,
		control: "n = 0\ndef inc():\n    n = 1\nfor x in things():\n    if n == 1:\n        return\n    inc()", still: never},
	{name: "indirect write through a loop callback", surface: "go",
		changed: "n := 0\nset := func() { n = 1 }\napply := func() { set() }\nfor range []int{1, 2} { if n == 1 { return }; apply() }", now: maybe,
		control: "n := 0\nset := func() { n := 1; _ = n }\napply := func() { set() }\nfor range []int{1, 2} { if n == 1 { return }; apply() }", still: never},
	{name: "indirect write through a loop callback", surface: "py",
		changed: "n = 0\ndef assign():\n    nonlocal n\n    n = 1\ndef apply():\n    assign()\nfor _ in [1, 2]:\n    if n == 1:\n        return\n    apply()", now: maybe,
		control: "n = 0\ndef assign():\n    n = 1\ndef apply():\n    assign()\nfor _ in [1, 2]:\n    if n == 1:\n        return\n    apply()", still: never},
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

	// Division by zero is certain only for whole-number literals.
	{name: "format with percent zero", surface: "py",
		changed: "try:\n    \"%d\" % 0\nexcept:\n    return", now: maybe,
		control: "try:\n    7 % 0\nexcept ZeroDivisionError:\n    return", still: always},
	{name: "float remainder by zero stays uncertain", surface: "py",
		changed: "try:\n    1.0 % 0\nexcept:\n    return", now: maybe,
		control: "try:\n    7 % 0\nexcept ZeroDivisionError:\n    return", still: always},
	{name: "unknown operand remainder by zero stays uncertain", surface: "py",
		changed: "try:\n    given() % 0\nexcept:\n    return", now: maybe,
		control: "try:\n    7 % 0\nexcept ZeroDivisionError:\n    return", still: always},

	// An array is as long as its type says.
	{name: "elements that an array does not write", surface: "go",
		changed: "for range [3]int{} { return }", now: always,
		control: "for range []int{} { return }", still: never},
	{name: "length by the last place", surface: "go",
		changed: "for i := range [3]int{7} { if i == 0 { continue }; return }", now: maybe,
		control: "for i := range []int{7} { if i == 0 { continue }; return }", still: never},

	// Known single-pass iterators (zip, enumerate) are exhausted after a full pass,
	// while early break, reusable containers, and unresolved iterators stay open.
	{name: "used enumerate iterator", surface: "py",
		changed: "rows = enumerate(['a'])\nfor _ in rows:\n    pass\nfor _ in rows:\n    return", now: never,
		control: "rows = enumerate(['a'])\nfor _ in rows:\n    return", still: always},
	{name: "early break leaves iterator uncertain", surface: "py",
		changed: "rows = enumerate(['a', 'b'])\nfor _ in rows:\n    break\nfor _ in rows:\n    return", now: maybe,
		control: "rows = enumerate(['a', 'b'])\nfor _ in rows:\n    pass\nfor _ in rows:\n    return", still: never},
	{name: "reusable list is not exhausted", surface: "py",
		changed: "rows = ['a']\nfor _ in rows:\n    pass\nfor _ in rows:\n    return", now: always,
		control: "rows = enumerate(['a'])\nfor _ in rows:\n    pass\nfor _ in rows:\n    return", still: never},
	{name: "unresolved iterator is not exhausted", surface: "py",
		changed: "rows = given()\nfor _ in rows:\n    pass\nfor _ in rows:\n    return", now: maybe,
		control: "rows = enumerate(['a'])\nfor _ in rows:\n    pass\nfor _ in rows:\n    return", still: never},
	{name: "iterator passed to unknown call", surface: "py",
		changed: "rows = zip(['a'], ['b'])\nuse(rows)\nfor _ in rows:\n    return", now: maybe,
		control: "rows = zip(['a'], ['b'])\nfor _ in rows:\n    return", still: always},

	// Writing a member of a value-copied object held in multiple slots preserves uncertainty.
	{name: "copied struct write stays uncertain", surface: "go", rest: goCounter,
		changed: "a := C{n: 1}\nb := a\nb.n = 2\nif a.n == 1 { return }", now: maybe,
		control: "a := C{n: 1}\na.n = 2\nif a.n == 1 { return }", still: never},
	{name: "pointer write stays certain", surface: "go", rest: goCounter,
		changed: "a := &C{n: 1}\nb := a\nb.n = 2\nif a.n == 1 { return }", now: never,
		control: "a := C{n: 1}\nb := a\nb.n = 2\nif a.n == 1 { return }", still: maybe},
	{name: "slice write stays certain", surface: "go",
		changed: "a := []int{1}\nb := a\nb[0] = 2\nif a[0] == 1 { return }", now: never,
		control: "a := [2]int{1, 2}\nb := a\nb[0] = 2\nif a[0] == 1 { return }", still: maybe},
	{name: "unknown type multi-slot write stays uncertain", surface: "go",
		changed: "a := given()\nb := a\nb.n = 2\nif a.n == 1 { return }", now: maybe,
		control: "a := &C{n: 1}\nb := a\nb.n = 2\nif a.n == 1 { return }", still: never, controlRest: goCounter},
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

// TestUsedIteratorDAGBounded verifies that exhausting a diamond-shaped iterator
// DAG (p = zip(p, p) repeated) stays bounded rather than traversing paths exponentially.
func TestUsedIteratorDAGBounded(t *testing.T) {
	t.Parallel()
	var b strings.Builder
	b.WriteString("p = zip([1], [2])\n")
	for range 20 {
		b.WriteString("p = zip(p, p)\n")
	}
	b.WriteString("for _ in p:\n    pass\nfor _ in p:\n    return\n")
	if got := returned(testOf(t, "py", b.String(), "")); got != never {
		t.Errorf("exhausted diamond zip DAG: returned %s, want %s", got, never)
	}
}
