package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

// What finding a test left open is in the facts of that test, whether it is read
// by itself or inside the one that starts it. The tests around it do not get it.
func TestWhatFindingATestLeftOpen(t *testing.T) {
	everything := graph.Unknown{Extent: graph.DeclarationExtent, MayCheck: true, MayExit: true}
	for name, c := range map[string]struct {
		leaves func(*lifecycle.Test)
		reason string // "" if all is known
		what   graph.Unknown
		relies int
	}{
		"nothing":                 {func(*lifecycle.Test) {}, "", graph.Unknown{}, 0},
		"something":               {func(x *lifecycle.Test) { x.Gaps = []lifecycle.Gap{{At: x.Body, Reason: "a hook"}} }, "a hook", everything, 0},
		"something without words": {func(x *lifecycle.Test) { x.Gaps = []lifecycle.Gap{{At: x.Body}} }, "something around the test is outside the tree", everything, 0},
		"values alone":            {func(x *lifecycle.Test) { x.Gaps = []lifecycle.Gap{{At: x.Body, Reason: "rows", Values: true}} }, "rows", graph.Unknown{Extent: graph.VariableExtent}, 0},
		"a call that is followed": {func(x *lifecycle.Test) {
			x.Gaps = []lifecycle.Gap{{At: x.Body.All(syntax.PartItems)[0], Reason: "the handle", Call: true}}
		}, "the handle", graph.Unknown{Extent: graph.VariableExtent}, 0},
		"a call never followed":   {func(x *lifecycle.Test) { x.Gaps = []lifecycle.Gap{{At: x.Body, Reason: "the handle", Call: true}} }, "the handle", everything, 0},
		"a failure may not count": {func(x *lifecycle.Test) { x.Lenient = &lifecycle.Verdict{Runs: true} }, "a failure may be tolerated", graph.Unknown{Extent: graph.DeclarationExtent}, 0},
		"every failure counts":    {func(x *lifecycle.Test) { x.Lenient = &lifecycle.Verdict{Never: true} }, "", graph.Unknown{}, 0},
		"an assumption":           {func(x *lifecycle.Test) { x.Assumed = []resolve.Assumption{{Reason: "a plugin", At: x.Body}} }, "", graph.Unknown{}, 1},
	} {
		for _, surface := range []string{"py", "js"} {
			tree := st.File(t, st.Surface(t, surface), "test", st.Func("test", st.Call(st.Name("begin"), lambda(on("check", "a"))), st.Call(st.Name("begin"), lambda(on("check", "b"))), on("check", "c")))
			fn := tree.Root().All(syntax.PartItems)[0]
			outer := &lifecycle.Test{Name: "outer", Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}}
			started := registrations{}
			inner := func(name string, call syntax.Node) *lifecycle.Test {
				body := call.All(syntax.PartArguments)[0].One(syntax.PartValue).One(syntax.PartBody)
				x := &lifecycle.Test{Name: name, Parent: outer, Declaration: call, Body: body, Runs: lifecycle.Verdict{Runs: true}}
				started.add(x)
				return x
			}
			var calls []syntax.Node
			var visit func(syntax.Node)
			visit = func(n syntax.Node) {
				if n.Kind() == syntax.Call && n.One(syntax.PartCallee).Name() == "begin" {
					calls = append(calls, n)
				}
				for _, x := range n.Children() {
					visit(x)
				}
			}
			visit(outer.Body)
			one := inner("one", calls[0])
			inner("two", calls[1])
			c.leaves(one)
			see := func(way string, w *walker, open string) {
				t.Helper()
				seen := false
				for _, x := range append([]*graph.Test{w.test}, w.members...) {
					want, relies := "", 0
					if x.Name == open {
						want, relies, seen = c.reason, c.relies, true
					}
					got, what := "", graph.Unknown{}
					for _, u := range x.Unknowns {
						got, what = got+u.Reason, graph.Unknown{Extent: u.Extent, MayCheck: u.MayCheck, MayExit: u.MayExit}
					}
					if got != want || want != "" && (what.Extent != c.what.Extent || what.MayCheck != c.what.MayCheck || what.MayExit != c.what.MayExit) || len(x.Assumed) != relies {
						t.Errorf("%s, %s, %s: %s leaves %q open, %+v, and assumes %d", name, surface, way, x.Name, got, what, len(x.Assumed))
					}
				}
				if !seen {
					t.Errorf("%s, %s, %s: %s has no facts", name, surface, way, open)
				}
			}
			see("inside", with(written{tree.Root()}).walk(outer, nil, 0, started, maxWork), "outer/one")
			alone := *one
			alone.Parent = nil
			see("alone", with(written{tree.Root()}).walk(&alone, nil, 0, nil, maxWork), "one")
		}
	}
}

// Multiple indistinguishable registrations leave the parent open.
func TestSubtestRegistrationAmbiguity(t *testing.T) {
	tree := st.File(t, st.Surface(t, "py"), "test", st.Func("test", st.Call(st.Name("begin"), lambda(on("check", "item")))))
	fn := tree.Root().All(syntax.PartItems)[0]
	outer := &lifecycle.Test{Name: "test", Declaration: fn, Body: fn.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}}
	at := outer.Body.All(syntax.PartItems)[0]
	body := at.All(syntax.PartArguments)[0].One(syntax.PartValue).One(syntax.PartBody)
	started := registrations{}
	first := &lifecycle.Test{Name: "first", Declaration: at, Body: body, Parent: outer, Runs: lifecycle.Verdict{Runs: true}}
	started.add(first)
	l := with(written{tree.Root()})
	w := l.walk(outer, nil, 0, started, maxWork)
	if len(w.ran[first]) != 1 || len(w.ran[first][0].Checks) != 1 {
		t.Fatal("a unique registration lost its check")
	}
	second := *first
	second.Name = "second"
	started.add(&second)
	w = l.walk(outer, nil, 0, started, maxWork)
	if len(w.ran) != 0 || !w.test.Incomplete() {
		t.Fatal("ambiguous owner selected or test marked complete")
	}
}
