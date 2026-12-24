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
	_, groups, _ := r.selectTests(&query.Plan{}, Options{}, selection, nil, rows, nil, nil, nil, false, identify(rows, at.Path))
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
			r.cut(&Group{ID: "t"}, query.Cut{Rule: rule, Limit: tc.limit})
			if r.Run.GateCut != (gate && tc.lost) || (r.Run.NotInFull() != "") != tc.lost {
				t.Errorf("%s gate=%t: gate cut %t, incomplete %q", tc.limit, gate, r.Run.GateCut, r.Run.NotInFull())
			}
		}
	}
}
