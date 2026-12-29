package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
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
				if !share(w.members, w.perhaps, new(fileSpace(graph.FileLimit))) {
					t.Fatal(graph.ErrFileLimit)
				}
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
			familyWalk := fileWalk{Lowerer: with(written{tree.Root()}), started: started}
			see("inside", walkRow(&familyWalk, outer, nil, 0, maxWork, nil), "outer/one")
			alone := *one
			alone.Parent = nil
			isolated := fileWalk{Lowerer: with(written{tree.Root()})}
			see("alone", walkRow(&isolated, &alone, nil, 0, maxWork, nil), "one")
		}
	}
}

type unresolvedRegistration struct{ written }

func (w unresolvedRegistration) Identity(n syntax.Node) resolve.Identity {
	if n.Kind() == syntax.Name && n.Name() == "begin" {
		return resolve.Identity{Binding: resolve.Binding{Module: "?", Name: n.Name()}}
	}
	return w.written.Identity(n)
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
	l := fileWalk{Lowerer: with(written{tree.Root()}), started: started}
	w := walkRow(&l, outer, nil, 0, maxWork, nil)
	if len(w.ran[first]) != 1 || len(w.ran[first][0].Checks) != 1 {
		t.Fatal("a unique registration lost its check")
	}
	unresolved := fileWalk{Lowerer: with(unresolvedRegistration{written{tree.Root()}}), started: started}
	open := walkRow(&unresolved, outer, nil, 0, maxWork, nil)
	if len(open.ran) != 0 || !open.test.Incomplete() {
		t.Fatal("an unresolved call selected the registration")
	}
	second := *first
	second.Name = "second"
	started.add(&second)
	w = walkRow(&l, outer, nil, 0, maxWork, nil)
	if len(w.ran) != 0 || !w.test.Incomplete() {
		t.Fatal("ambiguous owner selected or test marked complete")
	}
}

func TestFamilyObservations(t *testing.T) {
	for _, uncertain := range []bool{false, true} {
		// Distinct results of equally spelled calls. Only the first is shared.
		shared, other := &graph.Value{Name: "result"}, &graph.Value{Name: "result"}
		shared.Origin = &graph.Operation{Results: []*graph.Value{shared}}
		other.Origin = &graph.Operation{Results: []*graph.Value{other}}
		parent := &graph.Test{Values: []*graph.Value{shared, other}, Operations: []*graph.Operation{shared.Origin, other.Origin}}
		alias := &graph.Value{Receiver: shared}
		c := &graph.Check{Operands: []*graph.Value{alias}, Controls: []*graph.Value{shared}}
		child := &graph.Test{Values: []*graph.Value{alias}, Checks: []*graph.Check{c}, Paths: []*graph.Path{{Checks: []*graph.Check{c}}}}
		sibling := &graph.Test{Checks: []*graph.Check{{Operands: []*graph.Value{other}}}, Skipped: true}
		if !share([]*graph.Test{parent, child, sibling}, map[*graph.Test]bool{child: uncertain}, new(fileSpace(graph.FileLimit))) {
			t.Fatal(graph.ErrFileLimit)
		}
		if !slices.Equal(child.Values, []*graph.Value{shared, alias}) || !slices.Equal(child.Operations, []*graph.Operation{shared.Origin}) || !slices.Equal(child.Paths[0].Operations, child.Operations) {
			t.Fatal("child did not borrow only the shared result and its operation")
		}
		if !slices.Equal(sibling.Values, []*graph.Value{other}) || len(sibling.Elsewhere)+len(sibling.Unknowns) != 0 {
			t.Fatal("child observation leaked into its sibling")
		}
		if uncertain {
			if len(parent.Elsewhere) != 0 || len(parent.Unknowns) != 1 || !parent.Unknowns[0].MayCheck || !slices.Equal(parent.Unknowns[0].Reach, []*graph.Value{shared}) {
				t.Fatalf("conditional check should leave only the shared result open: %+v", parent.Unknowns)
			}
		} else if !slices.Equal(parent.Elsewhere, []*graph.Check{c}) || len(parent.Unknowns) != 0 {
			t.Fatal("the parent lost a definite child check")
		}
	}
}

func TestFamilySourceWork(t *testing.T) {
	op := &graph.Operation{}
	root := &graph.Value{Origin: op}
	for range 128 {
		root = &graph.Value{Deps: []*graph.Value{root}}
	}
	allocations := func(n int) float64 {
		test := &graph.Test{}
		for range n {
			test.Unknowns = append(test.Unknowns, &graph.Unknown{MayCheck: true, Reach: []*graph.Value{root}})
		}
		return testing.AllocsPerRun(5, func() {
			s := sharing{open: map[*graph.Operation][]*graph.Unknown{}}
			s.observes(test)
			if !slices.Equal(s.open[op], test.Unknowns) {
				t.Fatal("each unknown must reach the origin in order")
			}
		})
	}
	small, large := allocations(8), allocations(128)
	t.Logf("8 and 128 overlapping walks: %.0f and %.0f allocations", small, large)
	if large > 3*small {
		t.Fatalf("family traversal allocations grew from %.0f to %.0f", small, large)
	}
}

func TestFamilySourceOrder(t *testing.T) {
	var w sourceWalk
	wide := make([]*graph.Value, retainedSources+1)
	for i := range wide {
		wide[i] = &graph.Value{}
	}
	if got := w.sources(wide); len(got) != len(wide) || got[0] != wide[len(wide)-1] || got[len(got)-1] != wide[0] {
		t.Fatal("wide walk lost or reordered sources")
	}
	if cap(w.stack) > retainedSources || cap(w.values) > retainedSources || len(w.seen) > retainedSources {
		t.Fatal("oversized scratch retained")
	}

	a, b := &graph.Value{Name: "x"}, &graph.Value{Name: "x"}
	arg, extra := &graph.Value{}, &graph.Value{}
	root := &graph.Value{Receiver: a, Deps: []*graph.Value{b}, Args: []*graph.Value{nil, arg}}
	arg.Args = []*graph.Value{root}
	if got := w.sources([]*graph.Value{extra, a}, []*graph.Value{root}); !slices.Equal(got, []*graph.Value{root, arg, b, a, extra}) {
		t.Fatalf("shared dependency, cycle or argument order lost: %v", got)
	}
	root.Receiver = b
	if got := w.sources([]*graph.Value{arg}); !slices.Equal(got, []*graph.Value{arg, root, b}) {
		t.Fatalf("repeated walk used stale state: %v", got)
	}
}

// A failing parent discards earlier child runs. Only non-provisional
// children then get a separate reading, after the next top-level test.
func TestDeclarationBlocks(t *testing.T) {
	for _, name := range []string{"good", "bad"} {
		t.Run(name, func(t *testing.T) {
			begin := func(item string) draft { return st.Call(st.Name("begin"), lambda(on("check", item))) }
			tree := st.File(t, st.Surface(t, "py"), "suite", st.Func("parent", begin("one"), begin("two"), on("check", name)), st.Func("next", on("check", "other")))
			root := func(n syntax.Node) *lifecycle.Test {
				return &lifecycle.Test{Name: n.Name(), Declaration: n, Body: n.One(syntax.PartBody), Runs: lifecycle.Verdict{Runs: true}}
			}
			fns := tree.Root().All(syntax.PartItems)
			parent, next := root(fns[0]), root(fns[1])
			parent.Rows = []lifecycle.Row{{At: fns[0]}, {At: fns[0]}}
			child := func(i int, label string) *lifecycle.Test {
				at := parent.Body.All(syntax.PartItems)[i]
				body := at.All(syntax.PartArguments)[0].One(syntax.PartValue).One(syntax.PartBody)
				return &lifecycle.Test{Name: label, Declaration: at, Body: body, Parent: parent, Runs: lifecycle.Verdict{Runs: true}}
			}
			one, two := child(0, "one"), child(1, "two")
			two.Provisional = true
			found := []*lifecycle.Test{parent, one, two, next}
			l := with(broken{written{tree.Root()}})
			var blocks [][]int
			_, err := l.blocks(found, tree.Path(), graph.FileLimit, func(block []DeclarationRows, _ *Retention) error {
				var slots []int
				for _, rows := range block {
					slots = append(slots, rows.Index)
				}
				blocks = append(blocks, slots)
				return nil
			})
			failed := name == "bad"
			want := [][]int{{0, 1, 2}, {3}}
			names := []string{"parent[0]", "parent[1]", "parent[0]/one", "parent[1]/one", "parent[0]/two", "parent[1]/two", "next"}
			if failed {
				want = [][]int{{0}, {3}, {1}}
				names = []string{"parent", "parent/one", "next"}
			}
			if (err != nil) != failed || !slices.EqualFunc(blocks, want, slices.Equal[[]int]) {
				t.Fatalf("blocks %v want %v, error %v", blocks, want, err)
			}
			tests, err := l.blocks(found, tree.Path(), graph.FileLimit, nil)
			if (err != nil) != failed || len(tests) != len(names) {
				t.Fatalf("%d tests and %v", len(tests), err)
			}
			if failed {
				if tests[1].Widest() != graph.DeclarationExtent || slices.ContainsFunc(tests[1].Paths, (*graph.Path).IsSuccessful) || tests[2].Incomplete() {
					t.Fatalf("child %v, independent %v", tests[1].Reasons, tests[2].Reasons)
				}
			} else {
				// The first row started its children before the declaration ran out of work.
				l.declBudget = tests[0].Cost.Work
				mixed, err := l.blocks(found, tree.Path(), graph.FileLimit, nil)
				if err != nil || len(mixed) != 5 || !mixed[1].Cost.Unread {
					t.Fatalf("mixed parent rows lost their completed children: %d tests, %v", len(mixed), err)
				}
				for _, pair := range [][2]*graph.Test{{mixed[2], tests[2]}, {mixed[3], tests[4]}} {
					got, want := pair[0], pair[1]
					if got.Name != want.Name || got.Incomplete() || len(got.Paths) == 0 || !sameTestPaths(got.Paths, want.Paths) {
						t.Fatalf("mixed child %q (want %q): incomplete %t, got %d paths vs unrestricted %d", got.Name, want.Name, got.Incomplete(), len(got.Paths), len(want.Paths))
					}
				}
			}
			for i, test := range tests {
				if test.Name != names[i] || test.Failed() != (i == 0 && failed) || (!test.Failed() && len(test.Checks) != 1) {
					t.Errorf("slot %d: %q (want %q), failed %t, checks %d", i, test.Name, names[i], test.Failed(), len(test.Checks))
				}
			}
		})
	}
}

func sameTestPaths(a, b []*graph.Path) bool {
	return slices.EqualFunc(a, b, func(p, q *graph.Path) bool {
		if p.IsSuccessful() != q.IsSuccessful() ||
			p.Unknown != q.Unknown ||
			p.Merged != q.Merged ||
			p.MayCatch != q.MayCatch ||
			p.SettlementOpen != q.SettlementOpen ||
			p.GuardIncomplete != q.GuardIncomplete ||
			p.TookThen != q.TookThen ||
			!slices.Equal(p.Steps, q.Steps) ||
			len(p.Visits) != len(q.Visits) ||
			len(p.Regions) != len(q.Regions) ||
			len(p.Assumptions) != len(q.Assumptions) ||
			len(p.Doubted) != len(q.Doubted) {
			return false
		}
		if !slices.EqualFunc(p.Checks, q.Checks, func(c1, c2 *graph.Check) bool {
			return c1.Span == c2.Span && c1.Kind == c2.Kind && c1.Expr == c2.Expr
		}) {
			return false
		}
		if !slices.EqualFunc(p.Operations, q.Operations, func(o1, o2 *graph.Operation) bool {
			return o1.Span == o2.Span && o1.Name == o2.Name && o1.Target == o2.Target
		}) {
			return false
		}
		return slices.EqualFunc(p.Exits, q.Exits, func(e1, e2 *graph.Exit) bool {
			return e1.Span == e2.Span && e1.Kind == e2.Kind && e1.Caught == e2.Caught
		})
	})
}

func TestSubtestDeclarationLoss(t *testing.T) {
	const library = `package shop
func Price(n int) int {return n+1}
func Fee(n int) int {return Price(n+)}
func Tax(n int) int {return Price(n+)}
`
	const suite = `package shop
import "testing"
func TestShop(t *testing.T) {
 saved := Fee
 t.Run("Saved",func(t *testing.T){if saved(1)!=2 {t.Fatal()}})
 t.Run("Tax",func(t *testing.T){if Tax(1)!=2 {t.Fatal()}})
 t.Run("Clean",func(t *testing.T){if Price(1)!=2 {t.Fatal()}})
 t.Run("Both",func(t *testing.T){
   if Fee(1)!=2 {t.Fatal()}
   if Tax(1)!=2 {t.Fatal()}
 })
 ops := map[string]func(int)int{"fee":Fee, "base":Price}
 bag := struct{tip func(int)int}{tip: Tax}
 f := Fee
 if t.Failed() {f=Tax}
 t.Run("Map",func(t *testing.T){if ops["fee"](1)!=2 {t.Fatal()}})
 t.Run("OtherKey",func(t *testing.T){if ops["base"](1)!=2 {t.Fatal()}})
 t.Run("Field",func(t *testing.T){if bag.tip(1)!=2 {t.Fatal()}})
 t.Run("Join",func(t *testing.T){if f(1)!=2 {t.Fatal()}})
 t.Run("DeadFirst",func(t *testing.T){if false {_=Fee}; if Fee(1)!=2 {t.Fatal()}})
 t.Run("DeadLast",func(t *testing.T){if Fee(1)!=2 {t.Fatal()}; if false {_=Fee}})
 t.Run("DeadOnly",func(t *testing.T){if false {_=Fee}; if Price(1)!=2 {t.Fatal()}})
 if Tax(1)!=2 {t.Fatal()}
 if Fee(1)!=2 {t.Fatal()}
}
`
	parse := func(path, source string) *syntax.Tree {
		tree, err := syntax.Parse(path, st.Surface(t, "go"), []byte(source))
		if err != nil {
			t.Fatal(err)
		}
		return tree
	}
	file := parse("shop_test.go", suite)
	for _, source := range []string{library, strings.ReplaceAll(library, "n+)", "n)")} {
		defs := parse("shop.go", source)
		set := frameworks.Builtin()
		l := New(resolve.New([]*syntax.Tree{defs, file}, nil, set, nil), set, nil)
		tests, _, err := l.File(file, graph.FileLimit)
		if err != nil {
			t.Fatal(err)
		}
		want := map[string][]int{
			"TestShop": {3, 4}, "TestShop/Saved": {3}, "TestShop/Tax": {4},
			"TestShop/Clean": nil, "TestShop/Both": {3, 4},
			"TestShop/Map": {3}, "TestShop/OtherKey": nil, "TestShop/Field": {4},
			"TestShop/Join": {3, 4}, "TestShop/DeadFirst": {3}, "TestShop/DeadLast": {3}, "TestShop/DeadOnly": nil,
		}
		for _, test := range tests {
			lines, ok := want[test.Name]
			if !ok || test.CheckCount() == 0 {
				t.Fatalf("unexpected test or missing check: %s", test.Name)
			}
			delete(want, test.Name)
			if source != library {
				lines = nil
			}
			var got []int
			for _, u := range test.Unknowns {
				if u.Extent == graph.DeclarationExtent && u.Site.Path == defs.Path() {
					got = append(got, u.Site.Line)
				}
			}
			slices.Sort(got)
			if !slices.Equal(got, lines) || test.ParseLoss() != (len(lines) > 0) {
				t.Errorf("%s declaration losses %v (unread=%t), want %v", test.Name, got, test.ParseLoss(), lines)
			}
		}
		if len(want) != 0 {
			t.Errorf("missing tests: %v", want)
		}
	}
}

func TestJoinLossWork(t *testing.T) {
	damaged := &graph.Value{}
	at := st.File(t, st.Surface(t, "go"), "shop.go", st.Name("broken")).Root()
	join := &graph.Value{Kind: graph.JoinKind, Deps: make([]*graph.Value, 32)}
	join.Deps[0] = damaged
	for _, fits := range []bool{true, false} {
		w, _ := newWalk()
		w.reached = map[string]bool{}
		w.damaged = map[*graph.Value]syntax.Node{damaged: at}
		w.maker.budget = w.cost.Work + len(join.Deps)
		if !fits {
			w.maker.budget--
		}
		consumeDamage(w, join)
		if fits {
			consumeDamage(w, join)
		}
		if w.test.ParseLoss() != fits || w.reached[graph.WorkLimit] == fits {
			t.Errorf("fits=%t: loss=%t, limits=%v", fits, w.test.ParseLoss(), w.reached)
		}
	}
}
