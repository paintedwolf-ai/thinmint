package lower

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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
