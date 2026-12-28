package engine

import (
	"maps"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestWorkStopsCoverOnlyAffectedRows(t *testing.T) {
	at := graph.Span{Path: "test_cases.py", Line: 4}
	complete := &graph.Test{Name: "test_cases[0]", Span: at, RowKind: graph.IndexedRow}
	partial := &graph.Test{Name: "test_cases[1]", Span: at, RowKind: graph.IndexedRow}
	unread := &graph.Test{Name: "test_cases[2]", Span: at, RowKind: graph.IndexedRow}
	for _, row := range []*graph.Test{partial, unread} {
		row.Cost.Limits = []string{graph.WorkLimit}
		row.Unresolvable(graph.WorkLimit)
	}
	unread.Cost.Unread = true
	literal := &graph.Test{Name: unread.Name, Span: at}
	if pairKey(unread).id == pairKey(literal).id || len(pairTests([]*graph.Test{unread}, []*graph.Test{literal}, registrationSites{}, nil)) != 0 {
		t.Fatal("a skipped row and a plain test with the same display name shared identity")
	}
	rows := []*graph.Test{complete, partial, unread}
	selection := &snapshot{selected: map[string]bool{at.Path: true}}
	r := newReport("")
	_, groups := r.selectTests(Options{}, selection, nil, rows, priorEvidence{}, identify(rows, at.Path))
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

func TestLiteralRowRequiresUniqueAnchor(t *testing.T) {
	row := func(path string, representative bool) *graph.Test {
		return &graph.Test{Name: "cases[0]", RowKind: graph.IndexedRow, LiteralRowHash: &[32]byte{1}, Span: graph.Span{Path: "cases.go", Start: 100, End: 140},
			Parameters: []graph.Parameter{{Value: &graph.Value{Kind: "collection", Span: graph.Span{Path: path, Start: 20, End: 40}, ValueSemantics: graph.ValueSemantics{Representative: representative}}}}}
	}
	old := row("cases.go", false)
	current := row("cases.go", false)
	current.Name = "cases[1]"
	current.Parameters[0].Value.Start = 24
	if pairTests([]*graph.Test{old}, []*graph.Test{current}, registrationSites{}, nil)[current] != old {
		t.Fatal("display position displaced the same literal")
	}
	edited := row("cases.go", false)
	edited.DeclarationHash[0] = 1
	if pairKey(old) != pairKey(edited) {
		t.Error("editing the registration changed a unique literal identity")
	}
	lost, failed, killed := row("cases.go", false), row("cases.go", false), row("cases.go", false)
	lost.Lose()
	failed.Fail()
	killed.Parameters[0].Value.Killed = true
	for _, unsafe := range []*graph.Test{lost, failed, killed, row("other.go", false), row("cases.go", true)} {
		if pairKey(old).id == pairKey(unsafe).id || !pairKey(unsafe).open {
			t.Error("an unsupported input inherited a literal identity")
		}
	}
	unchanged := &snapshot{files: map[string]string{"cases.go": "same"}}
	fixed := fileMoves{}.sitesBetween(unchanged, unchanged, "cases.go", "cases.go")
	for _, rows := range [][]*graph.Test{
		{edited},
		{row("other.go", false)},
		{row("cases.go", true)},
		{current, row("cases.go", false)},
	} {
		if len(pairTests([]*graph.Test{old}, rows, fixed, nil)) != 0 {
			t.Error("paired without a unique local literal")
		}
	}
}
