package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func arm(body draft, tests ...string) draft {
	options := []st.Option{st.P(syntax.PartBody, body)}
	for _, x := range tests {
		options = append(options, st.P(syntax.PartTest, st.Name(x)))
	}
	return st.N(syntax.Arm, options...)
}

func when(arms ...draft) draft {
	return st.N(syntax.Branch, st.A(syntax.AttrOrder, "written"), st.A(syntax.AttrDecided, "run"), st.P(syntax.PartArms, arms...))
}

func returns() draft { return st.N(syntax.Exit, st.A(syntax.AttrForm, "return")) }

func throws(name string) draft {
	return st.N(syntax.Exit, st.A(syntax.AttrForm, "throw"), st.P(syntax.PartValue, on(name)))
}

func try(body draft, options ...st.Option) draft {
	return st.N(syntax.Try, append(options, st.P(syntax.PartBody, body))...)
}

func handler(body draft, types ...string) st.Option {
	options := []st.Option{st.P(syntax.PartBody, body)}
	for _, x := range types {
		options = append(options, st.P(syntax.PartTypes, st.Name(x)))
	}
	return st.P(syntax.PartHandlers, st.N(syntax.Handler, options...))
}

// test makes a file with one test from its body, once for each surface.
func test(body func() []draft) func() []draft {
	return func() []draft { return []draft{st.Func("test", body()...)} }
}

type drafts = []draft

func TestChecksInOrder(t *testing.T) {
	expect(t, test(func() drafts { return drafts{on("check", "a"), on("check", "b")} }), "truthy a; truthy b")
}

func TestBranchOnValue(t *testing.T) {
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a")), "x")), on("check", "b")}
	}), "truthy a; truthy b", "truthy b")
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a")), "x"), arm(st.Block(on("check", "c")))), on("check", "b")}
	}), "truthy a; truthy b", "truthy c; truthy b")
}

func TestReturnEndsPath(t *testing.T) {
	expect(t, test(func() drafts { return drafts{when(arm(st.Block(returns()), "x")), on("check", "b")} }), "return", "truthy b")
	expect(t, test(func() drafts { return drafts{returns(), on("check", "b")} }), "return")
}

func TestSkip(t *testing.T) {
	expect(t, test(func() drafts { return drafts{on("skip"), on("check", "b")} }), "skip")
	expect(t, test(func() drafts { return drafts{on("skipif", "x"), on("check", "b")} }), "skip", "truthy b")
}

func TestFailingArmIsCheck(t *testing.T) {
	expect(t, test(func() drafts { return drafts{when(arm(st.Block(on("stop")), "x")), on("check", "b")} }), "falsy x; truthy b")
	expect(t, test(func() drafts {
		return drafts{when(arm(st.Block(on("check", "a"), on("stop")), "x")), on("check", "b")}
	}), "truthy a; fail", "truthy b")
}

// A check stands in the source whether or not the test gets to its failure.
func TestFailingArmThatIsNotReached(t *testing.T) {
	stops := func(value string) func() []draft {
		return test(func() drafts {
			return drafts{given(op(syntax.OpEq, st.Lit("number", "1"), st.Lit("number", value)), on("stop")), on("check", "b")}
		})
	}
	expect(t, stops("2"), "not_equal ,; truthy b")
	expect(t, stops("1"), "fail")
	expect(t, test(func() drafts {
		return drafts{given(op(syntax.OpEq, st.Name("x"), st.Lit("number", "2")), on("stop")), on("check", "b")}
	}), "not_equal x,; truthy b")
	for _, surface := range []string{"py", "js"} {
		for name, want := range map[string]int{"stop": 1, "size": 0} {
			w := lowered(t, surface, test(func() drafts {
				return drafts{st.Let("f", lambda(when(arm(st.Block(on(name)), "x"))))}
			})()...)
			if len(w.test.Checks) != want {
				t.Errorf("%s: %s in a function that does not run gave %d checks", surface, name, len(w.test.Checks))
			}
		}
	}
}

func TestUnresolvedCallThatIsNotReached(t *testing.T) {
	for _, surface := range []string{"py", "js"} {
		for value, want := range map[string]int{"2": 0, "1": 1} {
			w := lowered(t, surface, test(func() drafts {
				return drafts{given(op(syntax.OpEq, st.Lit("number", "1"), st.Lit("number", value)), on("other")), on("check", "b")}
			})()...)
			if len(w.test.Unknowns) != want {
				t.Errorf("%s: 1 == %s gave %d unknowns, want %d", surface, value, len(w.test.Unknowns), want)
			}
		}
	}
}

func TestFailingArmAfterFailure(t *testing.T) {
	expect(t, test(func() drafts {
		return drafts{on("mark"), when(arm(st.Block(on("mark")), "x")), on("check", "b")}
	}), "fail; falsy x; truthy b")
	expect(t, test(func() drafts {
		return drafts{on("mark"), when(arm(st.Block(on("size", "a")), "x")), on("check", "b")}
	}), "fail; truthy b")
	expect(t, test(func() drafts {
		return drafts{on("mark"), when(arm(st.Block(on("other", "a")), "x")), on("check", "b")}
	}), "fail; truthy b")
}

// A handler for one type may take what a call throws. The path is possible, and
// everything on it is known.
func TestHandlerOfOneTypeAroundCall(t *testing.T) {
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("other")), handler(st.Block(on("check", "a")), "TypeError")), on("check", "b")}
	}), "truthy b", "caught throw; truthy a; truthy b")
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("size", "x")), handler(st.Block(on("check", "a")), "TypeError")), on("check", "b")}
	}), "truthy b")
	expect(t, test(func() drafts {
		return drafts{try(st.Block(on("check", "a")), handler(st.Block(), "Mystery")), on("check", "b")}
	}), "truthy a; truthy b", "truthy a; caught throw; truthy b; unknown")
}

func TestHandlers(t *testing.T) {
	caught := func(kind string) func() []draft {
		return test(func() drafts {
			return drafts{try(st.Block(throws("TypeError")), handler(st.Block(on("check", "a")), kind)), on("check", "b")}
		})
	}
	expect(t, caught("TypeError"), "caught throw; truthy a; truthy b")
	expect(t, caught("SyntaxError"), "throw")
}

func TestCleanup(t *testing.T) {
	cleaned := func(body func() draft) func() []draft {
		return test(func() drafts {
			return drafts{try(st.Block(body()), st.P(syntax.PartFinally, st.Block(on("check", "a")))), on("check", "b")}
		})
	}
	expect(t, cleaned(returns), "return; truthy a")
	expect(t, cleaned(func() draft { return on("size", "x") }), "truthy a; truthy b")
}

func TestHelper(t *testing.T) {
	helped := func(body func() drafts) func() []draft {
		return func() []draft {
			return drafts{st.Func("test", on("help"), on("check", "b")), st.Func("help", body()...)}
		}
	}
	expect(t, helped(func() drafts { return drafts{on("check", "a")} }), "truthy a; truthy b")
	expect(t, helped(func() drafts { return drafts{on("skip")} }), "skip")
	expect(t, helped(func() drafts { return drafts{returns(), on("check", "a")} }), "truthy b")
	expect(t, helped(func() drafts { return drafts{on("help")} }), "truthy b")
}

func TestSharedChoices(t *testing.T) {
	m := newMemory()
	x, y, z := &graph.Value{}, &graph.Value{}, &graph.Value{}
	tail := m.more(nil, x, nil, true)
	left := m.more(tail, y, nil, false)
	right := m.more(tail, z, nil, false)
	for _, pair := range []struct{ a, b, want *choice }{
		{nil, nil, nil}, {nil, left, nil}, {left, nil, nil},
		{left, left, left}, {left, right, tail}, {right, left, tail},
		{tail, right, tail}, {right, tail, tail},
		{m.more(left, x, nil, false), right, tail},
		{m.more(left, x, y, false), m.more(right, x, z, false), tail},
	} {
		if got := m.shared(pair.a, pair.b); got != pair.want {
			t.Errorf("shared(%p, %p) = %p, want %p", pair.a, pair.b, got, pair.want)
		}
	}
	// Preserve the left path's order and repetitions above the common tail.
	a := m.more(m.more(left, x, nil, true), z, nil, false)
	got := m.shared(a, right)
	if got == nil || got.of != z || got.truth || got.before == nil || got.before.of != x || !got.before.truth || got.before.before != tail {
		t.Fatalf("lost a repeated choice or changed its position: %+v", got)
	}
}

func TestSettlingPreservesJoinedValues(t *testing.T) {
	w := &merging{ways: &ways{maker: &maker{}, memory: newMemory()}}
	guard, value := &graph.Value{}, &graph.Value{}
	joined, unset := &graph.Value{Kind: graph.JoinKind}, &graph.Value{Kind: graph.JoinKind}
	branch := func(truth bool, v *graph.Value) path {
		c := w.more(nil, guard, nil, truth)
		c = w.more(c, joined, v, false)
		return path{known: w.more(c, unset, nil, false)}
	}
	keeps := func(p path, v *graph.Value) bool {
		a, b := p.choiceOf(joined), p.choiceOf(unset)
		return a != nil && a.is == v && b != nil && b.is == nil
	}
	for _, other := range []*graph.Value{nil, {}} {
		got := w.settle([]path{branch(true, value), branch(false, other)})
		if len(got) != 2 || !keeps(got[0], value) || !keeps(got[1], other) {
			t.Errorf("distinct choices merged or reordered for %p", other)
		}
	}
	got := w.settle([]path{branch(true, value), branch(false, value)})
	if len(got) != 1 || got[0].choiceOf(guard) != nil || !keeps(got[0], value) {
		t.Error("opposite guards with equal choices should lose only the guard")
	}
}

func TestMutationThroughGuardAlias(t *testing.T) {
	for _, target := range []string{"alias", "other"} {
		g := branchTest(t, "py", "test_item.py", `class Box:
    def __bool__(self):
        return self.ready

def test_item(item):
    other = Box()
    alias = item
    if item:
        `+target+`.ready = False
        if item:
            assert item.ready
        else:
            assert not item.ready
`)
		seen := map[int]bool{}
		for _, p := range g.Paths {
			for _, c := range p.Checks {
				seen[c.Line] = true
			}
		}
		if !seen[11] || seen[13] != (target == "alias") {
			t.Errorf("write to %s: reachable checks %v", target, seen)
		}
	}
}

func TestForgetOnSharedChildPath(t *testing.T) {
	w, slot := newWalk()
	py := st.Surface(t, "py")
	w.rules = &py.Rules
	current := &graph.Value{}
	w.set(slot, current)
	saved := w.joined([]*graph.Value{nil, current})
	guard := &graph.Value{}
	left := w.more(w.more(nil, saved, nil, false), guard, nil, true)
	right := w.more(nil, saved, current, false)
	parents := []path{{known: left}, {known: right}}
	// A subtest inherits the common choice even if one path also has a guard.
	child := w.sharedBy([]path{parents[0], {known: w.more(nil, saved, nil, false)}})
	w.now.paths = []path{child}
	spread{w}.forget(saved)
	if child.choiceOf(saved) == nil || w.now.paths[0].choiceOf(saved) != nil {
		t.Fatal("child must forget the missing alternative on its own path")
	}

	w.now.paths = parents
	stage := stage{w}
	if stage.restored(saved, slot) != current {
		t.Fatal("missing alternative should retain the current binding")
	}
	spread{w}.forget(saved)
	if restored := stage.restored(saved, slot); restored.Kind != graph.JoinKind || len(restored.Deps) != 2 || restored.Deps[0] != saved || restored.Deps[1] != current {
		t.Fatal("lost choice should leave restoration uncertain")
	}
	if parents[1].on(saved) != current || !parents[0].choiceOf(guard).truth {
		t.Fatal("lost a concrete alternative or an unrelated guard")
	}
}
