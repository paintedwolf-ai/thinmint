package lower

import (
	"fmt"
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestInheritedWriteIsolation(t *testing.T) {
	for _, surface := range language.Surfaces() {
		t.Run(surface.Name, func(t *testing.T) {
			tree := st.File(t, surface, "example", st.Func("first"), st.Func("second"))
			fn := tree.Root().All(syntax.PartItems)
			l := with(newWritten(syntax.Node{}))
			x := l.WriteBinding(resolve.Binding{Scope: fn[0], Name: "x"})
			y := l.WriteBinding(resolve.Binding{Scope: fn[1], Name: "x"})
			global := l.WriteBinding(resolve.Binding{Module: "m", Name: "x"})
			spare := l.WriteBinding(resolve.Binding{Name: "unchanged"})
			child := []resolve.Write{x, y, global, spare}
			var siblings [2]*summary
			for i, extra := range []resolve.Write{x, y} {
				b := &summarizer{Lowerer: l, fn: tree.Root(), out: &summary{}}
				b.inheritWrites(child[2:3])
				b.inheritWrites(child[2:3])
				b.addWrite(global)
				b.addWrite(extra)
				siblings[i] = b.out
			}
			if child[3] != spare || !slices.Equal(siblings[0].writes, []resolve.Write{global, x}) ||
				!slices.Equal(siblings[1].writes, []resolve.Write{global, y}) {
				t.Fatal("extending a summary changed its child or sibling")
			}
			caller := &summarizer{Lowerer: l, fn: fn[0], out: &summary{}}
			caller.inheritWrites(child[:3])
			if !slices.Equal(caller.out.writes, []resolve.Write{y, global}) {
				t.Fatal("inherited a write to the caller's own local or lost an external binding")
			}
		})
	}
}

func TestForwardingWriteCost(t *testing.T) {
	l := with(newWritten(syntax.Node{}))
	child := make([]resolve.Write, 1024)
	for i := range child {
		child[i] = l.WriteBinding(resolve.Binding{Module: "m", Name: fmt.Sprint(i)})
	}
	var got []resolve.Write
	allocs := testing.AllocsPerRun(10, func() {
		b := &summarizer{Lowerer: l, out: &summary{}}
		b.inheritWrites(child)
		b.inheritWrites(child)
		got = b.out.writes
	})
	if !slices.Equal(got, child) || allocs > 1 {
		t.Fatalf("forwarding %d writes returned %d with %.0f allocations", len(child), len(got), allocs)
	}
}

func TestRepeatedPartialWrites(t *testing.T) {
	surface := st.Surface(t, "go")
	tree := st.File(t, surface, "example",
		st.Func("outer", on("left"), on("right")),
		st.Func("left", on("common")), st.Func("right", on("common")),
		st.Func("common", on("outer")), st.Func("first"), st.Func("second"))
	fn := tree.Root().All(syntax.PartItems)
	x := resolve.Binding{Scope: fn[4], Name: "n"}
	y := resolve.Binding{Scope: fn[5], Name: "n"}
	a, b := resolve.Binding{Module: "alpha", Name: "n"}, resolve.Binding{Module: "beta", Name: "n"}
	source := writingChildren{newWritten(tree.Root()), map[syntax.Node][]resolve.Binding{
		fn[1]: {a}, fn[2]: {b}, fn[3]: {x, y},
	}}
	s := &summarizer{Lowerer: with(source), rules: &surface.Rules, partial: map[syntax.Node]*summary{}}
	outer := s.summarize(fn[0])
	for _, c := range []struct {
		got  *summary
		want []resolve.Binding
	}{
		{outer, []resolve.Binding{x, y, a, b}},
		{s.partial[fn[1]], []resolve.Binding{x, y, a}},
		{s.partial[fn[2]], []resolve.Binding{x, y, b}},
		{s.partial[fn[3]], []resolve.Binding{x, y}},
	} {
		if c.got == nil || !slices.EqualFunc(c.got.writes, c.want, func(w resolve.Write, b resolve.Binding) bool { return w.Binding() == b }) {
			t.Fatalf("lost writes in cycle, want %v", c.want)
		}
	}
	checkActiveWriter(t, s.partial[fn[3]], x, y)
}

// The same change names a captured variable in the helper and an argument
// in its enclosing function. A same-spelled global stays external to both.
func TestInheritedChangeOrigins(t *testing.T) {
	for _, surface := range language.Surfaces() {
		t.Run(surface.Name, func(t *testing.T) {
			tree := st.File(t, surface, "example",
				st.N(syntax.Function, st.A(syntax.AttrName, "outer"), st.P(syntax.PartParameters, parameter("payload")),
					st.P(syntax.PartBody, st.Block(st.Func("helper", st.Name("payload")), on("helper"), on("helper")))))
			outer := tree.Root().One(syntax.PartItems)
			body := outer.One(syntax.PartBody).All(syntax.PartItems)
			helper := body[0]
			use := helper.One(syntax.PartBody).One(syntax.PartItems)
			l := with(newWritten(tree.Root()))
			child := &summarizer{Lowerer: l, rules: &surface.Rules, fn: helper, at: use, out: &summary{}}
			child.follow(use, false)
			global := resolve.Binding{Module: "shared", Name: "payload"}
			child.mark(changing{name: l.WriteBinding(global)})
			child.mark(changing{name: l.WriteBinding(global), inside: true})
			parent := &summarizer{Lowerer: l, rules: &surface.Rules, fn: outer, at: body[1], out: &summary{}}
			forward := func() { parent.handed(child.out, helper, syntax.Node{}, nil) }
			parent.possibly(forward)
			parent.at = body[2]
			forward()
			got := parent.out.changes
			if len(got) != 3 || got[0].of != anArgument || got[0].param != 1 {
				t.Fatalf("capture did not reach the caller's argument: %+v", got)
			}
			for i, c := range got[1:] {
				if c.of != aVariable || c.name == (resolve.Write{}) || c.name.Binding() != global || c.inside != (i == 1) || c.maybe || c.at != body[2] {
					t.Errorf("wrong target, depth or definite site: %+v", c)
				}
			}
			if c := child.out.changes[0]; c.of != aVariable || c.name == (resolve.Write{}) || c.name.Binding().Scope != outer || c.at != use {
				t.Errorf("caller changed the helper's capture: %+v", c)
			}
		})
	}
}

// Valid Python mutation calls project effects onto the bound target argument
// while preserving independent sibling storage across positional-only,
// keyword-only after varargs, reversed labels, and omitted defaults.
func TestPythonMutationProjectionWithSiblingControls(t *testing.T) {
	t.Parallel()
	const prodSrc = `def mutate(target):
    target.append(1)

def wrap_posonly(x, /, **kw):
    mutate(x)

def wrap_kwonly(*args, target=None):
    mutate(target)

def wrap_pair(x, y):
    mutate(x)
`
	for _, tc := range []struct {
		name     string
		call     string
		wantALos bool // a loses pre-call constant knowledge (Unknown or non-empty)
		wantBLos bool // sibling b loses pre-call knowledge
	}{
		{"posonly_same_name_kwarg", "wrap_posonly(a, x=b)", true, false},
		{"kwonly_after_varargs", "wrap_kwonly(b, target=a)", true, false},
		{"reversed_labels", "wrap_pair(y=b, x=a)", true, false},
		{"omitted_default_preserves_sibling", "wrap_kwonly(b)", false, false},
		{"spread_conservative_both", "wrap_pair(*xs)", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			surface, _ := language.ForPath("prod.py")
			prodTree, err := syntax.Parse("prod.py", surface, []byte(prodSrc))
			if err != nil {
				t.Fatal(err)
			}
			testSrc := "from prod import wrap_posonly, wrap_kwonly, wrap_pair\ndef test_c(xs):\n    a = []\n    b = []\n    " + tc.call + "\n    assert a == []\n    assert b == []\n"
			testTree, err := syntax.Parse("test_mut.py", surface, []byte(testSrc))
			if err != nil {
				t.Fatal(err)
			}
			set := frameworks.Builtin()
			p := resolve.New([]*syntax.Tree{prodTree, testTree}, nil, set, nil)
			tests, open, err := New(p, set, nil).File(testTree, graph.FileLimit)
			if err != nil || len(open) != 0 || len(tests) != 1 || len(tests[0].Checks) != 2 {
				t.Fatalf("lower %s: tests=%d open=%d err=%v", tc.name, len(tests), len(open), err)
			}
			aLost := tests[0].Checks[0].Operands[0].Unknown
			bLost := tests[0].Checks[1].Operands[0].Unknown
			if aLost != tc.wantALos || bLost != tc.wantBLos {
				t.Errorf("%s: lost=(a:%v, b:%v), want (a:%v, b:%v)", tc.name, aLost, bLost, tc.wantALos, tc.wantBLos)
			}
		})
	}
}
