package lower

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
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

func TestSettlingPreservesExactGuardAssignmentsAndJoinedCorrelation(t *testing.T) {
	t.Parallel()
	// Bit layout for (a, b): 0=(F,F), 1=(F,T), 2=(T,F), 3=(T,T).
	evalMask := func(paths []path, a, b *graph.Value) uint8 {
		var mask uint8
		for _, p := range paths {
			ca, cb := p.choiceOf(a), p.choiceOf(b)
			for av := 0; av <= 1; av++ {
				if ca != nil && ca.truth != (av == 1) {
					continue
				}
				for bv := 0; bv <= 1; bv++ {
					if cb != nil && cb.truth != (bv == 1) {
						continue
					}
					mask |= 1 << (av*2 + bv)
				}
			}
		}
		return mask
	}
	evalJoined := func(paths []path, a, b, j *graph.Value) map[*graph.Value]uint8 {
		byVal := map[*graph.Value]uint8{}
		for _, p := range paths {
			cj := p.choiceOf(j)
			var jv *graph.Value
			if cj != nil {
				jv = cj.is
			}
			byVal[jv] |= evalMask([]path{p}, a, b)
		}
		return byVal
	}
	var permute func([]int) [][]int
	permute = func(xs []int) [][]int {
		if len(xs) <= 1 {
			return [][]int{append([]int(nil), xs...)}
		}
		var res [][]int
		for i, x := range xs {
			rest := append(append([]int(nil), xs[:i]...), xs[i+1:]...)
			for _, sub := range permute(rest) {
				res = append(res, append([]int{x}, sub...))
			}
		}
		return res
	}

	// Exhaustive 64 subset x permutation check across both guard orders.
	for _, swapOrder := range []bool{false, true} {
		for subset := uint8(1); subset < 16; subset++ {
			var elems []int
			for bit := 0; bit < 4; bit++ {
				if subset&(1<<bit) != 0 {
					elems = append(elems, bit)
				}
			}
			for _, perm := range permute(elems) {
				w := &merging{ways: &ways{maker: &maker{}, memory: newMemory()}}
				a, b := &graph.Value{}, &graph.Value{}
				sA, sB := &slot{name: "a"}, &slot{name: "b"}
				e := &env{}
				w.put(e, sA, a)
				w.put(e, sB, b)
				var paths []path
				for _, bit := range perm {
					av, bv := bit/2 == 1, bit%2 == 1
					var c *choice
					if swapOrder {
						c = w.more(w.more(nil, b, nil, bv), a, nil, av)
					} else {
						c = w.more(w.more(nil, a, nil, av), b, nil, bv)
					}
					paths = append(paths, path{known: c})
				}
				before := evalMask(paths, a, b)
				out := w.merge(flow{env: e, paths: paths}).paths
				after := evalMask(out, a, b)
				if after != before {
					t.Fatalf("swap=%v perm=%v: represented assignments drifted before=0b%04b after=0b%04b (outLen=%d)",
						swapOrder, perm, before, after, len(out))
				}
				if subset == 0b1111 && len(out) != 1 {
					t.Errorf("swap=%v perm=%v: full 4-corner set did not converge to 1 path (got %d)", swapOrder, perm, len(out))
				}
			}
		}
	}

	// Joined-slot controls: {++, -+, +-} with shared vs distinct joined values
	// must preserve exact assignment-to-value correlation without fabricating --.
	for _, sameJoin := range []bool{true, false} {
		w := &merging{ways: &ways{maker: &maker{}, memory: newMemory()}}
		a, b := &graph.Value{}, &graph.Value{}
		j := &graph.Value{Kind: graph.JoinKind}
		v1, v2 := &graph.Value{}, &graph.Value{}
		e := &env{}
		w.put(e, &slot{name: "a"}, a)
		w.put(e, &slot{name: "b"}, b)
		w.put(e, &slot{name: "j"}, j)
		mk := func(av, bv bool, jv *graph.Value) path {
			c := w.more(nil, a, nil, av)
			c = w.more(c, b, nil, bv)
			c = w.more(c, j, jv, false)
			return path{known: c}
		}
		thirdVal := v2
		if sameJoin {
			thirdVal = v1
		}
		paths := []path{mk(true, true, v1), mk(false, true, v1), mk(true, false, thirdVal)}
		before := evalJoined(paths, a, b, j)
		out := w.merge(flow{env: e, paths: paths}).paths
		after := evalJoined(out, a, b, j)
		if len(before) != len(after) {
			t.Fatalf("sameJoin=%v: joined value count drifted before=%v after=%v", sameJoin, before, after)
		}
		for k, wantMask := range before {
			if after[k] != wantMask {
				t.Errorf("sameJoin=%v value=%p: mask=0b%04b, want 0b%04b", sameJoin, k, after[k], wantMask)
			}
		}
	}
}

func TestSettlingDoesNotFabricateUnreachableGuardPath(t *testing.T) {
	t.Parallel()
	lowerOne := func(t *testing.T, src string) *graph.Test {
		t.Helper()
		surf, ok := language.ForPath("test_guards.py")
		if !ok {
			t.Fatal("python surface not found")
		}
		tree, err := syntax.Parse("test_guards.py", surf, []byte(src))
		if err != nil {
			t.Fatalf("parse: %v", err)
		}
		fw := frameworks.Builtin()
		prog := resolve.New([]*syntax.Tree{tree}, nil, fw, nil)
		tests, _, err := New(prog, fw, nil).File(tree, 1<<20)
		if err != nil || len(tests) != 1 {
			t.Fatalf("lower file: tests=%d err=%v", len(tests), err)
		}
		return tests[0]
	}

	// Indeterminate fixture parameters x, y produce two input Unknowns;
	// OnModeledPath verifies modeled reachability of the final check only
	// (not group completeness or a downstream finding).
	unreachable := lowerOne(t, `import pytest

@pytest.fixture
def x():
    return object()

@pytest.fixture
def y():
    return object()

def test_unreachable(x, y):
    if x:
        1 if y else 2
        x
    else:
        if y:
            x
        else:
            return
        x
    if x:
        return
    if y:
        return
    assert False
`)
	if len(unreachable.Checks) != 1 {
		t.Fatalf("unreachable checks=%d, want 1", len(unreachable.Checks))
	}
	if onPath, known := unreachable.OnModeledPath(unreachable.Checks[0]); onPath || !known {
		t.Errorf("unreachable final check OnModeledPath=(%v, %v), want (false, true)", onPath, known)
	}

	// Positive control: removing the early return on (not x and not y) makes
	// the final check genuinely reachable.
	reachable := lowerOne(t, `import pytest

@pytest.fixture
def x():
    return object()

@pytest.fixture
def y():
    return object()

def test_reachable(x, y):
    if x:
        1 if y else 2
        x
    else:
        if y:
            x
        else:
            pass
        x
    if x:
        return
    if y:
        return
    assert False
`)
	if len(reachable.Checks) != 1 {
		t.Fatalf("reachable checks=%d, want 1", len(reachable.Checks))
	}
	if onPath, known := reachable.OnModeledPath(reachable.Checks[0]); !onPath || !known {
		t.Errorf("reachable control OnModeledPath=(%v, %v), want (true, true)", onPath, known)
	}

	// Early-convergence control: removing the inner conditional keeps the
	// final check unreachable.
	early := lowerOne(t, `import pytest

@pytest.fixture
def x():
    return object()

@pytest.fixture
def y():
    return object()

def test_early_converge(x, y):
    if x:
        x
    else:
        if y:
            x
        else:
            return
        x
    if x:
        return
    if y:
        return
    assert False
`)
	if len(early.Checks) != 1 {
		t.Fatalf("early convergence checks=%d, want 1", len(early.Checks))
	}
	if onPath, known := early.OnModeledPath(early.Checks[0]); onPath || !known {
		t.Errorf("early convergence control OnModeledPath=(%v, %v), want (false, true)", onPath, known)
	}
}
