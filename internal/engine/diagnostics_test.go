package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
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
