package lower

import (
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
	st "github.com/paintedwolf-ai/thinmint/internal/syntax/syntaxtest"
)

func TestUnknownReachKeepsDistinctValuesInEncounterOrder(t *testing.T) {
	w, _ := newWalk()
	at := st.File(t, st.Surface(t, "go"), "test", st.Call(st.Name("f"))).Root()
	lit := w.keep(&graph.Value{})
	w.about[lit] = about{literal: &syntax.LiteralValue{Form: "number", Value: "3", Complete: true}}
	handed := w.keep(&graph.Value{})
	w.about[handed] = about{handed: true}
	a := w.keep(&graph.Value{Raw: "x"})
	b := w.keep(&graph.Value{Raw: "x"})
	c := w.keep(&graph.Value{Raw: "y"})

	// Equal spellings can denote distinct values. Repeated references to one
	// value must not change its position or affect the next call.
	for _, tc := range []struct {
		reach, want []*graph.Value
	}{
		{[]*graph.Value{nil, lit, b, a, b, handed, c, a}, []*graph.Value{b, a, c}},
		{[]*graph.Value{a, c, a}, []*graph.Value{a, c}},
		{[]*graph.Value{lit, handed, nil}, nil},
	} {
		before := len(w.test.Unknowns)
		if !w.tell(unknown{at: at, reason: "unresolved call", extent: graph.CallExtent, reach: tc.reach}) || len(w.test.Unknowns) != before+1 {
			t.Fatal("missing unknown on a live path")
		}
		if got := w.test.Unknowns[before].Reach; !slices.Equal(got, tc.want) {
			t.Fatalf("reach = %v, want %v", got, tc.want)
		}
	}
}

func TestSiblingRegistrationEffectsRespectReducedWorkBudget(t *testing.T) {
	t.Parallel()
	surf := st.Surface(t, "py")
	set := frameworks.Builtin()
	for _, mutateFirst := range []bool{true, false} {
		var rows []string
		if mutateFirst {
			rows = append(rows, "(other, mutate(box))")
		}
		rows = append(rows, "(box, 1)")
		for range 65 {
			rows = append(rows, "(other, noop())")
		}
		if !mutateFirst {
			rows = append(rows, "(other, mutate(box))")
		}
		src := "import pytest\nbox=[3]\nother=[3]\ndef mutate(b): b[0]=5; return 1\ndef noop(): return 1\n" +
			"@pytest.mark.parametrize('box,value',[" + strings.Join(rows, ", ") + "])\n" +
			"def test_limit(box,value):\n    assert box[0] > 0\n    assert value is not None\n"
		boxIdx := 0
		if mutateFirst {
			boxIdx = 1
		}
		lowerAt := func(budget int) *graph.Test {
			t.Helper()
			tree, err := syntax.Parse("test_budget.py", surf, []byte(src))
			if err != nil {
				t.Fatal(err)
			}
			p := resolve.New([]*syntax.Tree{tree}, nil, set, nil)
			l := New(p, set, nil)
			l.budget = budget
			got, _, err := l.File(tree, graph.FileLimit)
			if err != nil {
				t.Fatal(err)
			}
			return got[boxIdx]
		}

		full := lowerAt(maxWork)
		if slices.Contains(full.Cost.Limits, graph.WorkLimit) {
			t.Fatalf("mutateFirst=%t: full run unexpectedly hit WorkLimit: %+v", mutateFirst, full.Cost)
		}
		if full.Cost.Work < 65*valueCost {
			t.Fatalf("mutateFirst=%t: expected sibling sites to charge work, got %d", mutateFirst, full.Cost.Work)
		}
		exposed := false
		for _, u := range full.Unknowns {
			if slices.Contains(u.Reach, full.Parameters[0].Value) {
				exposed = true
			}
		}
		if !exposed {
			t.Fatalf("mutateFirst=%t: full run missed box exposure across 66 distinct sites", mutateFirst)
		}

		reduced := max(1, full.Cost.Work/4)
		limited := lowerAt(reduced)
		if !slices.Contains(limited.Cost.Limits, graph.WorkLimit) || !limited.Incomplete() {
			t.Fatalf("mutateFirst=%t: expected explicit WorkLimit and Incomplete at budget %d, got cost=%+v incomplete=%v",
				mutateFirst, reduced, limited.Cost, limited.Incomplete())
		}
	}
}

func TestEventMembershipWork(t *testing.T) {
	target := &graph.Check{}
	other := &graph.Check{}
	start := (*event)(nil).then(target)
	arm := start.then(other)
	for range 32 {
		arm = arm.then(other)
	}
	for _, last := range []*event{start.or(arm), arm.or(start)} {
		// Both sides have the check. Only one has the other check.
		for _, tc := range []struct {
			check *graph.Check
			want  verdict
		}{{target, yes}, {other, perhaps}, {&graph.Check{}, no}} {
			w, _ := newWalk()
			w.reached = map[string]bool{}
			w.now.paths[0].last = last
			if got := w.everywhere(tc.check); got != tc.want {
				t.Fatalf("complete history gave %v, want %v", got, tc.want)
			}
			w.maker.budget = w.cost.Work + 1
			seen := map[*event]verdict{}
			if got := w.has(last, tc.check, seen); got != perhaps || len(seen) != 0 || w.cost.Work != w.maker.budget+1 {
				t.Fatalf("stopped history gave %v, stored %d joins, work %d at limit %d", got, len(seen), w.cost.Work, w.maker.budget)
			}
			if w.everywhere(tc.check) != perhaps || !w.test.Incomplete() || !slices.Contains(w.test.Cost.Limits, graph.WorkLimit) {
				t.Fatal("stopped walk certified membership or lost its boundary")
			}
		}
	}
}

func TestEventFailureOnInterruptedHistory(t *testing.T) {
	for _, fallback := range []bool{false, true} {
		w, _ := newWalk()
		w.reached = map[string]bool{}
		c := &graph.Check{}
		of := &verdictOf{checks: []verdictCheck{{check: c}}}
		if fallback {
			of.checks = append(of.checks, verdictCheck{check: &graph.Check{}})
		}
		w.failedOn(&w.now, of)
		w.now.paths[0].last = w.now.paths[0].last.then(c).then(c)
		w.maker.budget = w.cost.Work + 1
		w.failedOn(&w.now, of)
		w.finish()
		p := w.test.Paths[0]
		if !p.Unknown || p.IsSuccessful() || len(p.Exits) != 1 || p.Exits[0].Kind != byFailure || (p.Exits[0].Check == nil) != fallback || !slices.Contains(w.test.Cost.Limits, graph.WorkLimit) {
			t.Fatalf("fallback=%t, interrupted failure attribution: %+v limits %v", fallback, p, w.test.Cost.Limits)
		}
	}
}

func TestEventWorkInSubtest(t *testing.T) {
	set := frameworks.Builtin()
	surf := st.Surface(t, "go")
	read := func(old bool, budget int) []*graph.Test {
		t.Helper()
		verdict := "ok:=assert.Equal(t, \"a\", os.Getenv(\"A\"))\nif !ok {}\n"
		gap := strings.Repeat("if b {}\n", 32)
		body := gap + verdict
		if old {
			body = verdict + gap
		}
		src := `package demo
import ("testing";"os";"github.com/stretchr/testify/assert")
func TestFlow(t *testing.T){
	t.Run("closed",func(t *testing.T){t.Error("bad")})
	t.Run("compare",func(t *testing.T){
		b:=os.Getenv("B")!=""
` + body + strings.Repeat("if ok {}\n", 16) + `
	})
}`
		tree, err := syntax.Parse("demo_test.go", surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		l.budget = budget
		got, _, err := l.File(tree, graph.FileLimit)
		if err != nil || len(got) != 3 {
			t.Fatalf("tests=%d err=%v", len(got), err)
		}
		for _, g := range got {
			if g.Failed() {
				t.Fatalf("failed %s: %v", g.Name, g.Reasons)
			}
		}
		if closed := got[1]; len(closed.Cost.Limits) != 0 || len(closed.Paths) != 1 || !closed.Paths[0].HasExit(byFailure) || closed.Paths[0].Unknown {
			t.Fatalf("lost earlier failure in %s: %+v", closed.Name, closed.Cost)
		}
		return got
	}
	recent := read(false, maxWork)
	old := read(true, maxWork)
	budget := recent[0].Cost.Work
	if old[0].Cost.Work <= budget {
		t.Fatalf("old work %d, recent %d", old[0].Cost.Work, budget)
	}
	for _, all := range [][]*graph.Test{recent, old, read(false, budget)} {
		child := all[2]
		if len(all[0].Cost.Limits) != 0 || len(child.Cost.Limits) != 0 || len(child.Checks) != 1 || !slices.ContainsFunc(child.Paths, (*graph.Path).IsSuccessful) || !slices.ContainsFunc(child.Paths, func(p *graph.Path) bool { return p.HasExit(byFailure) }) {
			t.Fatalf("completed comparison: parent %+v child %+v checks %d paths %d", all[0].Cost, child.Cost, len(child.Checks), len(child.Paths))
		}
	}
	cut := read(true, budget)
	for _, g := range []*graph.Test{cut[0], cut[2]} {
		if !g.Incomplete() || !slices.Contains(g.Cost.Limits, graph.WorkLimit) || slices.ContainsFunc(g.Paths, (*graph.Path).IsSuccessful) || !slices.ContainsFunc(g.Unknowns, func(u *graph.Unknown) bool {
			return u.Reason == graph.WorkLimit && u.Extent == graph.DeclarationExtent && u.MayExit
		}) {
			t.Fatalf("unreported stop in %s: %+v reasons %v", g.Name, g.Cost, g.Reasons)
		}
	}
	if len(cut[2].Checks) != 1 {
		t.Fatal("lost the original check")
	}
	if _, known := cut[2].OnModeledPath(cut[2].Checks[0]); known {
		t.Fatal("incomplete walk decided reachability")
	}
}

func TestInterruptedChildStarts(t *testing.T) {
	set := frameworks.Builtin()
	surf := st.Surface(t, "go")
	run := func(name, body string) string {
		return "t.Run(\"" + name + "\",func(t *testing.T){\n" + body + "})\n"
	}
	const check = "assert.True(t,true)\n"
	work := "helper:=func(n int){\n" + strings.Repeat("_ = n\n", 30) + "}\n" + strings.Repeat("helper(2)\n", 25)
	for _, inner := range []bool{false, true} {
		leaf := run("leaf", check)
		tail := work + run("parent", leaf)
		if inner {
			tail = run("parent", work+leaf)
		}
		src := `package demo
import ("testing";"github.com/stretchr/testify/assert")
func TestStart(t *testing.T){
` + run("first", check) + tail + "}"
		tree, err := syntax.Parse("start_test.go", surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		for _, budget := range []int{maxWork, 150} {
			l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
			l.budget = budget
			all, _, err := l.File(tree, graph.FileLimit)
			if err != nil || len(all) != 4 {
				t.Fatalf("inner %t, budget %d: %d tests, %v", inner, budget, len(all), err)
			}
			cut := budget != maxWork
			if slices.Contains(all[0].Cost.Limits, graph.WorkLimit) != cut || slices.Contains(all[2].Cost.Limits, graph.WorkLimit) != (cut && inner) {
				t.Fatalf("wrong stop: root %+v, parent %+v", all[0].Cost, all[2].Cost)
			}
			for _, child := range []*graph.Test{all[1], all[3]} {
				want := !cut || child == all[1]
				if len(child.Checks) != 1 || child.Failed() || len(child.Cost.Limits) != 0 {
					t.Fatalf("%s: checks %d, limits %v", child.Name, len(child.Checks), child.Cost.Limits)
				}
				on, known := child.OnModeledPath(child.Checks[0])
				if known != want || on != want || slices.ContainsFunc(child.Paths, (*graph.Path).IsSuccessful) != want || child.Incomplete() == want {
					t.Errorf("%s: want proved start %t, on/known %t/%t, reasons %v", child.Name, want, on, known, child.Reasons)
				}
			}
		}
	}
}

// Refusing a helper leaves its registrations unconfirmed, even if the
// parent resumes and starts another test.
func TestChildInRefusedHelper(t *testing.T) {
	set := frameworks.Builtin()
	surf := st.Surface(t, "go")
	for _, tc := range []struct {
		ticks, depth int
		bound        string
	}{
		{1, 0, ""},
		{maxFrames, 0, "helper call limit"},
		{1, maxDepth, "helper depth limit"},
	} {
		call := "register(t)\n"
		for range tc.depth {
			call = "t.Run(\"level\",func(t *testing.T){\n" + call + "})\n"
		}
		src := `package demo
import ("testing";"github.com/stretchr/testify/assert")
func tick(n int) int { return n+1 }
func register(t *testing.T) { t.Run("inside",func(t *testing.T){ assert.True(t,true) }) }
func TestSites(t *testing.T) {
` + strings.Repeat("tick(3)\n", tc.ticks) + call + `
 t.Run("after",func(t *testing.T){ assert.True(t,true) })
}
`
		tree, err := syntax.Parse("sites_test.go", surf, []byte(src))
		if err != nil {
			t.Fatal(err)
		}
		l := New(resolve.New([]*syntax.Tree{tree}, nil, set, nil), set, nil)
		got, _, err := l.File(tree, graph.FileLimit)
		if err != nil || len(got) != tc.depth+3 {
			t.Fatalf("%+v: %d tests, %v", tc, len(got), err)
		}
		owner := got[tc.depth]
		if tc.bound != "" && !slices.Contains(owner.Cost.Limits, tc.bound) {
			t.Fatalf("%+v: no refusal in %+v", tc, owner.Cost)
		}
		for _, g := range got[tc.depth+1:] {
			if len(g.Checks) != 1 || len(g.Cost.Limits) != 0 {
				t.Fatalf("%s: %d checks, %+v", g.Name, len(g.Checks), g.Cost)
			}
			want := tc.bound == "" || g.Name == "TestSites/after"
			if on, known := g.OnModeledPath(g.Checks[0]); on != want || known != want || g.Incomplete() == want {
				t.Errorf("%+v: %s on=%t known=%t reasons=%v", tc, g.Name, on, known, g.Reasons)
			}
		}
	}
}
