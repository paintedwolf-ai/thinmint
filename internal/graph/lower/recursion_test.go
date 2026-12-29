package lower

import (
	"fmt"
	"slices"
	"sync"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

type recordedCalls struct {
	written
	calls []syntax.Node
}

func (r *recordedCalls) Functions(n syntax.Node) ([]syntax.Node, bool, []resolve.Assumption) {
	r.calls = append(r.calls, n)
	fns, ok, _ := r.written.Functions(n)
	return fns, ok, []resolve.Assumption{{At: n, Name: n.Name(), Reason: resolve.CodeRan}}
}

// Every caller needs the same conservative answer for a self-call. A cycle
// through another function or a depth cutoff depends on the caller.
func TestRecursiveSummaryReuse(t *testing.T) {
	for _, surface := range language.Surfaces() {
		for _, c := range []struct {
			name  string
			depth int
			body  []draft
			reuse bool
		}{
			{"direct", 0, []draft{on("visit")}, true},
			{"mutual", 0, []draft{on("via")}, false},
			{"both", 0, []draft{on("via"), on("visit")}, false},
			{"depth", maxDepth, []draft{on("visit")}, false},
		} {
			t.Run(surface.Name+"/"+c.name, func(t *testing.T) {
				tree := st.File(t, surface, "example",
					st.Func("first", on("visit")), st.Func("second", on("visit")),
					st.Func("visit", c.body...), st.Func("via", on("visit")))
				items := tree.Root().All(syntax.PartItems)
				r := &recordedCalls{written: written{tree.Root()}}
				l := with(r)
				read := func(fn syntax.Node, depth int) []resolve.Assumption {
					b := &summarizer{Lowerer: l, rules: &surface.Rules, depth: depth, partial: partials{}}
					s := b.summarize(fn)
					if s.acts != perhaps || !s.hides || !s.callsBack || s.total || s.deep != (depth == maxDepth) {
						t.Fatalf("lost uncertainty in %s: %+v", fn.Name(), s)
					}
					return s.relies.Items()
				}
				first := read(items[0], c.depth)
				r.calls = nil
				second := read(items[1], 0)
				if len(r.calls) == 0 || (len(r.calls) == 1) != c.reuse {
					t.Fatalf("second caller resolved %d calls, want reuse=%v", len(r.calls), c.reuse)
				}
				if len(first) == 0 || len(second) < 2 || second[0].At != r.calls[0] || c.depth == 0 && !slices.Equal(first[1:], second[1:]) {
					t.Fatalf("call assumptions changed: %v then %v", first, second)
				}
			})
		}
	}
}

// Each outer question must encounter its own back-edge, in either order.
func TestRecursiveWriteOrder(t *testing.T) {
	for _, surface := range language.Surfaces() {
		t.Run(surface.Name, func(t *testing.T) {
			tree := st.File(t, surface, "example",
				st.Func("first", on("second")), st.Func("second", on("first")))
			fn := tree.Root().All(syntax.PartItems)
			x := resolve.Binding{Module: "m", Name: "x"}
			y := resolve.Binding{Module: "m", Name: "y"}
			source := writingChildren{written{tree.Root()}, map[syntax.Node][]resolve.Binding{fn[0]: {x}, fn[1]: {y}}}
			for _, start := range []int{0, 1} {
				l := with(source)
				for _, i := range []int{start, 1 - start, start} {
					b := summarizer{Lowerer: l, rules: &surface.Rules, partial: partials{}}
					got := b.summarize(fn[i])
					want := [][]resolve.Binding{{y, x}, {x, y}}[i]
					if !got.hides || got.deep || !slices.EqualFunc(got.writes, want, func(p *resolve.Binding, b resolve.Binding) bool { return *p == b }) {
						t.Fatalf("start %d, root %d: lost recursive uncertainty or encounter order: %+v", start, i, got)
					}
				}
			}
		})
	}
}

func TestSummaryAllowance(t *testing.T) {
	surface := st.Surface(t, "go")
	tree := st.File(t, surface, "example",
		st.Func("outer", on("inner")), st.Func("inner", on("leaf")), st.Func("leaf"))
	fn := tree.Root().All(syntax.PartItems)
	x := resolve.Binding{Module: "m", Name: "x"}
	source := writingChildren{written{tree.Root()}, map[syntax.Node][]resolve.Binding{fn[2]: {x}}}
	for _, warm := range []bool{false, true} {
		l := with(source)
		read := func(i, depth int, local partials, want bool) {
			b := summarizer{Lowerer: l, rules: &surface.Rules, depth: depth, partial: local}
			s := b.summarize(fn[i])
			got := len(s.writes) == 1 && *s.writes[0] == x
			if got != want || s.deep == want || s.hides == want {
				t.Errorf("warm=%t %s depth=%d: expected leaf=%t, got %+v", warm, fn[i].Name(), depth, want, s)
			}
		}
		if warm {
			read(0, 0, partials{}, true)
		}
		// Two routes through one question reach inner with different budgets.
		local := partials{}
		read(1, maxDepth, local, false)
		read(0, maxDepth-2, local, true)
		read(0, maxDepth-1, local, false)
		read(2, maxDepth, local, true)
		read(2, maxDepth+1, local, false)
		read(0, 0, partials{}, true)
	}
}

func TestSummaryUsesCallerRules(t *testing.T) {
	surface := st.Surface(t, "go")
	tree := st.File(t, surface, "example", st.Func("read",
		st.N(syntax.Index, st.P(syntax.PartObject, st.Name("o")), st.P(syntax.PartKeys, st.Name("k")))))
	l := with(written{tree.Root()})
	other := surface.Rules
	other.FailureOperations = nil
	for _, r := range []*language.Rules{&surface.Rules, &other, &surface.Rules} {
		b := summarizer{Lowerer: l, rules: r, partial: partials{}}
		s := b.summarize(tree.Root().One(syntax.PartItems))
		if s.total != (r == &other) {
			t.Errorf("index operation with failure modes %v: total=%v", r.FailureOperations, s.total)
		}
	}
}

func TestRecursiveLoopFactsAcrossFiles(t *testing.T) {
	surface := st.Surface(t, "go")
	set := frameworks.Builtin()
	for _, c := range []struct{ name, back, guard, counter string }{
		{"mutual", "first(n-1)", "x<y", "2"},
		{"single read", "first(n-1)", "x<9", "1"},
		{"self", "second(n-1)", "x<y", "2"},
		{"acyclic", "", "x<y", "2"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var trees []*syntax.Tree
			for i, src := range []string{
				"var x int\nvar y int\nfunc first(n int) { if n>0 { second(n-1) }; x=7 }\nfunc second(n int) { if n>0 { " + c.back + " }; y=8 }",
				"import \"testing\"\nfunc TestFirst(t *testing.T) { first(1) }",
				"import \"testing\"\nfunc TestSecond(t *testing.T) { second(1) }",
				"import \"testing\"\nfunc TestProbe(t *testing.T) { x=1; y=2; for " + c.guard + " { first(2); if x==0 { t.Error(x) } } }",
			} {
				path := fmt.Sprintf("p%d_test.go", i)
				if i == 0 {
					path = "p.go"
				}
				tree, err := syntax.Parse(path, surface, []byte("package p\n"+src+"\n"))
				if err != nil || tree.HasLoss() {
					t.Fatalf("parse %s: %v", path, err)
				}
				trees = append(trees, tree)
			}
			var baseline *graph.Test
			for _, order := range [][]int{nil, {1, 2}, {2, 1}, {1, 2, 3}} {
				p := resolve.New(trees, map[string][]byte{"go.mod": []byte("module example.org/p\n")}, set, nil)
				l := New(p, set, nil)
				lower := func(i int) *graph.Test {
					got, open, err := l.File(trees[i], graph.FileLimit)
					if err != nil || len(open) != 0 || len(got) != 1 || got[0].Failed() {
						t.Errorf("file %d: tests=%d open=%d err=%v", i, len(got), len(open), err)
						return nil
					}
					return got[0]
				}
				if len(order) == 3 {
					var group sync.WaitGroup
					for _, i := range order {
						group.Go(func() { lower(i) })
					}
					group.Wait()
				} else {
					for _, i := range order {
						lower(i)
					}
				}
				got := lower(3)
				if got == nil || len(got.Loops) != 1 || len(got.Checks) != 1 {
					t.Fatalf("lost loop or check after %v", order)
				}
				if v := got.Loops[0].Element; v == nil || v.Raw != c.counter {
					t.Fatalf("unexpected counter after %v: %+v", order, v)
				}
				if baseline == nil {
					baseline = got
				} else if !graph.SameFacts(baseline, got) {
					t.Errorf("warmup %v changed facts", order)
				}
			}
		})
	}
}

// A partial reached through first may stop before seeing the assignment in
// first. Its use with a different argument cannot prove that argument unchanged.
func TestPartialArgumentChanges(t *testing.T) {
	for _, back := range []bool{false, true} {
		call := ""
		if back {
			call = "first(y, 0)"
		}
		src := `package p
func first(x []int, n int) { if n > 0 { second(x) }; x[0] = 1 }
func second(y []int) { ` + call + ` }
func use(a []int, b []int, untouched []int) { first(a, 1); second(b) }
`
		surface := st.Surface(t, "go")
		tree, err := syntax.Parse("p.go", surface, []byte(src))
		if err != nil || tree.HasLoss() {
			t.Fatalf("parse: %v", err)
		}
		set := frameworks.Builtin()
		p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
		fn := tree.Root().All(syntax.PartItems)
		for _, warm := range []bool{false, true} {
			l := New(p, set, nil)
			read := func(name string) *summary {
				b := summarizer{Lowerer: l, rules: &surface.Rules, partial: partials{}}
				i := slices.IndexFunc(fn, func(n syntax.Node) bool { return n.Name() == name })
				return b.summarize(fn[i])
			}
			if warm {
				read("second")
			}
			s := read("use")
			var first, second bool
			for _, c := range s.changes {
				switch {
				case c.of == anArgument && c.param == 1:
					first = true
				case c.of == anArgument && c.param == 2 && c.maybe:
					second = true
				default:
					t.Errorf("back=%t warm=%t: unexpected or definite mutation %+v", back, warm, c)
				}
			}
			if !first || second != back || s.hides != back || s.deep {
				t.Errorf("back=%t warm=%t: changes=%+v hides=%t deep=%t", back, warm, s.changes, s.hides, s.deep)
			}
		}
	}
}

// The same private answer fits the first route but not the second. Its
// farther writes remain possible, without proving the new argument changed.
func TestTighterPartialRoute(t *testing.T) {
	const source = `package p
var outside int
func use(a []int, b []int, c []int) { first(a); via(b) }
func via(v []int) { first(v) }
func first(x []int) { second(x) }
func second(x []int) { outside = 9; x[0] = 1; if len(x) > 1 { first(x[:1]) } }
`
	surface := st.Surface(t, "go")
	tree, err := syntax.Parse("p.go", surface, []byte(source))
	if err != nil || tree.HasLoss() {
		t.Fatalf("parse: %v", err)
	}
	set := frameworks.Builtin()
	p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
	fn := tree.Root().All(syntax.PartItems)
	l := New(p, set, nil)
	for _, depth := range []int{maxDepth - 3, maxDepth - 2} {
		b := summarizer{Lowerer: l, rules: &surface.Rules, depth: depth, partial: partials{}}
		s := b.summarize(fn[slices.IndexFunc(fn, func(n syntax.Node) bool { return n.Name() == "use" })])
		tight := depth == maxDepth-2
		if s.deep != tight || !s.hides || s.total || !slices.ContainsFunc(s.writes, func(p *resolve.Binding) bool { return p.Name == "outside" }) {
			t.Errorf("depth %d: lost depth or external write: %+v", depth, s)
		}
		second := false
		for _, change := range s.changes {
			if change.of == anArgument && change.param == 2 {
				second = true
				if tight && !change.maybe {
					t.Errorf("promoted a possible mutation: %+v", change)
				}
			}
			if change.of == anArgument && change.param == 3 {
				t.Error("included unrelated argument")
			}
		}
		if !second {
			t.Error("lost second argument")
		}
	}
}
