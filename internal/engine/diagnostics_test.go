package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A reader looks for a syntax error under parse_loss. A test that a defect kept
// from being read has none.
func TestStageOfATestThatWasNotRead(t *testing.T) {
	const why = "reading the test failed: no such scope"
	for name, c := range map[string]struct {
		mark  func(*graph.Test)
		stage string
	}{
		"failed":       {(*graph.Test).Fail, "not_read"},
		"syntax error": {(*graph.Test).Lose, "parse_loss"},
		"read":         {func(*graph.Test) {}, "no_checks"},
	} {
		t.Run(name, func(t *testing.T) {
			test := &graph.Test{Name: "test_total", Lang: "py", Span: graph.Span{Path: "test_a.py", Line: 3}}
			test.Unresolvable(why)
			c.mark(test)
			d := diagnostic(&Group{Test: test.Name, Declaration: test.Span, Reasons: test.Reasons}, test)
			if d.Stage != c.stage || len(d.Causes) == 0 || d.Causes[0].Reason != why {
				t.Errorf("stage %q with causes %+v, want %q and the reason", d.Stage, d.Causes, c.stage)
			}
		})
	}
}

func TestCompileCheckRecognition(t *testing.T) {
	for _, mixed := range []bool{false, true} {
		test := &graph.Test{}
		if mixed {
			test.Checks = []*graph.Check{{Kind: "equal"}}
		}
		site := graph.Span{Path: "unit.test.ts", Line: 3}
		test.CompileCheck(site)
		test.CompileCheck(site)
		var report Report
		report.Run.Languages = make(map[string]int)
		report.count(test)
		d := diagnostic(&Group{}, test)
		want := len(test.Checks) + 1
		if d.Stage != "modeled" || len(d.Causes) > 0 || d.Checks != want || report.Run.Checks != want || report.Run.Unrecognized != 0 {
			t.Fatalf("mixed %v: diagnostic %+v, run %+v", mixed, d, report.Run)
		}
	}
}

func TestCollectAttributesOnlyPerhapsRunsGap(t *testing.T) {
	check := &graph.Check{Kind: "constant", Span: graph.Span{Path: "helper.py", Line: 2, Start: 10, End: 20}}
	region := &graph.Region{Kind: "helper", MayBe: "uninvoked", Checks: []*graph.Check{check}}
	tst := &graph.Test{
		Name:    "test_cb",
		Span:    graph.Span{Path: "test_cb.py", Line: 5, Start: 50, End: 90},
		Checks:  []*graph.Check{check},
		Regions: []*graph.Region{region},
	}
	if !tst.OnlyPerhapsRuns(check) {
		t.Fatal("precondition failed: expected OnlyPerhapsRuns(check) == true")
	}
	a := newArena()
	a.checkOwner[check] = tst
	rep := newReport("d1")
	g := &Group{Test: tst.Name, Declaration: tst.Span}
	rep.collect(g, a, query.Result{
		Matches: []query.Match{{
			Rule:    query.Rule{ID: "R1"},
			Subject: a.wrap(check),
		}},
	})
	if len(g.Findings) != 0 {
		t.Fatalf("expected finding withheld for OnlyPerhapsRuns check, got %+v", g.Findings)
	}
	if rep.Run.Unknown != 1 {
		t.Fatalf("Run.Unknown = %d, want 1", rep.Run.Unknown)
	}
	if got := rep.Run.Unknowns.Open["R1: check may not run"]; got != 1 {
		t.Fatalf("Run.Unknowns.Open = %+v, want R1: check may not run = 1", rep.Run.Unknowns.Open)
	}
}
