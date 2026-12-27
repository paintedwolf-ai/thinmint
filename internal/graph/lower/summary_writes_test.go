package lower

import (
	"fmt"
	"slices"
	"testing"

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
			l := with(nil)
			x := l.summaries.binding(resolve.Binding{Scope: fn[0], Name: "x"})
			y := l.summaries.binding(resolve.Binding{Scope: fn[1], Name: "x"})
			global := l.summaries.binding(resolve.Binding{Module: "m", Name: "x"})
			spare := l.summaries.binding(resolve.Binding{Name: "unchanged"})
			child := []*resolve.Binding{x, y, global, spare}
			var siblings [2]*summary
			for i, extra := range []*resolve.Binding{x, y} {
				b := &summarizer{Lowerer: l, fn: tree.Root(), out: &summary{}}
				b.inheritWrites(child[2:3])
				b.inheritWrites(child[2:3])
				b.addWrite(global)
				b.addWrite(extra)
				siblings[i] = b.out
			}
			if child[3] != spare || !slices.Equal(siblings[0].writes, []*resolve.Binding{global, x}) ||
				!slices.Equal(siblings[1].writes, []*resolve.Binding{global, y}) {
				t.Fatal("extending a summary changed its child or sibling")
			}
			caller := &summarizer{Lowerer: l, fn: fn[0], out: &summary{}}
			caller.inheritWrites(child[:3])
			if !slices.Equal(caller.out.writes, []*resolve.Binding{y, global}) {
				t.Fatal("inherited a write to the caller's own local or lost an external binding")
			}
		})
	}
}

func TestForwardingWriteCost(t *testing.T) {
	l := with(nil)
	child := make([]*resolve.Binding, 1024)
	for i := range child {
		child[i] = l.summaries.binding(resolve.Binding{Module: "m", Name: fmt.Sprint(i)})
	}
	var got []*resolve.Binding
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
	source := writingChildren{written{tree.Root()}, map[syntax.Node][]resolve.Binding{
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
		if c.got == nil || !slices.EqualFunc(c.got.writes, c.want, func(p *resolve.Binding, b resolve.Binding) bool { return *p == b }) {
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
			l := with(written{tree.Root()})
			child := &summarizer{Lowerer: l, rules: &surface.Rules, fn: helper, at: use, out: &summary{}}
			child.follow(use, false)
			global := resolve.Binding{Module: "shared", Name: "payload"}
			child.mark(changing{name: l.summaries.binding(global)})
			child.mark(changing{name: l.summaries.binding(global), inside: true})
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
				if c.of != aVariable || c.name == nil || *c.name != global || c.inside != (i == 1) || c.maybe || c.at != body[2] {
					t.Errorf("wrong target, depth or definite site: %+v", c)
				}
			}
			if c := child.out.changes[0]; c.of != aVariable || c.name == nil || c.name.Scope != outer || c.at != use {
				t.Errorf("caller changed the helper's capture: %+v", c)
			}
		})
	}
}
