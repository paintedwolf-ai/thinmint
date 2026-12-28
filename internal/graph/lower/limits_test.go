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
