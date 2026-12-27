package engine

import (
	"maps"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestWorkStopsCoverOnlyAffectedRows(t *testing.T) {
	at := graph.Span{Path: "test_cases.py", Line: 4}
	complete := &graph.Test{Name: "test_cases[0]", Span: at}
	partial := &graph.Test{Name: "test_cases[1]", Span: at}
	unread := &graph.Test{Name: "test_cases[2]", Span: at}
	for _, row := range []*graph.Test{partial, unread} {
		row.Cost.Limits = []string{graph.WorkLimit}
		row.Unresolvable(graph.WorkLimit)
	}
	unread.Cost.Unread = true
	rows := []*graph.Test{complete, partial, unread}
	selection := &snapshot{selected: map[string]bool{at.Path: true}}
	r := newReport("")
	_, groups := r.selectTests(Options{}, selection, nil, rows, nil, nil, nil, false, identify(rows, at.Path))
	want := map[string]bool{groups[partial].ID: true, groups[unread].ID: true}
	cut := r.Run.cuts[graph.WorkLimit]
	if cut == nil || len(want) != 2 || !maps.Equal(cut.tests, want) || cut.tests[groups[complete].ID] {
		t.Fatalf("work limit covered %+v, expected only %v", cut, want)
	}
	if r.Run.Truncated != 2 || len(r.Run.Warnings) != 1 {
		t.Fatalf("expected two stops at one location, got %d cuts and warnings %v", r.Run.Truncated, r.Run.Warnings)
	}
}

func TestGateCutRequiresLostAnswers(t *testing.T) {
	for _, tc := range []struct {
		limit query.Limit
		lost  bool
	}{
		{query.ProofDisplay, false},
		{query.ProofReplay, true},
		{query.ProofBudget, true},
		{query.TupleBudget, true},
		{query.WitnessLimit, true},
	} {
		for _, gate := range []bool{false, true} {
			r := newReport("")
			rule := &query.Rule{ID: "CONST", Gate: gate, Claim: "cannot_fail"}
			g := &Group{ID: "t", Declaration: graph.Span{Path: "test_x.py", Line: 3}}
			r.cut(g, query.Cut{Rule: rule, Limit: tc.limit})
			r.cut(g, query.Cut{Rule: rule, Limit: tc.limit})
			r.Run.finishCuts()
			if gate && tc.lost {
				cuts := r.Run.GateCuts
				if len(cuts) != 1 || cuts[0].Path != g.Declaration.Path || cuts[0].Line != 3 || cuts[0].Rule != rule.ID || cuts[0].Reason == "" || len(r.Run.Warnings) > 0 {
					t.Fatalf("unexpected cuts %v, warnings %v", cuts, r.Run.Warnings)
				}
			}
			if r.Run.Incomplete(false) || r.Run.Incomplete(true) != (gate && tc.lost) || (r.Run.NotInFull() != "") != tc.lost {
				t.Errorf("%s gate=%t: gate cut %t, incomplete %q", tc.limit, gate, r.Run.Incomplete(true), r.Run.NotInFull())
			}
		}
	}
}
