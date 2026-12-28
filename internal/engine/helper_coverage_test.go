package engine

import (
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// Test-scope witnesses can select a check, value, loop, operation, effect,
// path or constraint observation. Regions and exits are traversal edges.
// Case pairs, losses and changes are rooted only in revision comparisons.
func TestPriorHelperSubjects(t *testing.T) {
	site := graph.Span{Path: "test_shop.py", Start: 30, End: 38}
	base := &graph.Test{Span: site, Unknowns: []*graph.Unknown{{MayCheck: true, Call: &graph.Operation{Span: site}}}}
	test := &graph.Test{Span: site}
	file := &revisionFile{snapshot: &snapshot{files: map[string]string{site.Path: "same"}}}
	c := comparison{now: file, was: file}
	var findings []Finding
	for i := range 2 {
		v := &graph.Value{}
		loop := &graph.Loop{}
		check := &graph.Check{Operands: []*graph.Value{v}}
		op := &graph.Operation{Effects: []*graph.Effect{{Subject: v}}}
		r := &graph.Region{Kind: "body"}
		if i == 1 {
			r = &graph.Region{Parent: test.Regions[0], Kind: "helper", Span: site, ValuesFrom: i, ValuesTo: i + 1, LoopsFrom: i, LoopsTo: i + 1}
			test.Regions = append(test.Regions, r)
			r = &graph.Region{Parent: r, Kind: "branch"}
		}
		r.Checks, r.Operations = []*graph.Check{check}, []*graph.Operation{op}
		path := &graph.Path{Regions: []*graph.Region{r}}
		test.Regions = append(test.Regions, r)
		test.Paths = append(test.Paths, path)
		test.Values = append(test.Values, v)
		test.Loops = append(test.Loops, loop)
		for _, root := range []any{check, v, loop, op, op.Effects[0], path, &constraintObservation{operation: op}, &constraintObservation{check: check}} {
			findings = append(findings, Finding{subject: root})
		}
	}
	hidden := c.hiddenSubjects(base, test, findings)
	for i, f := range findings {
		if got := hidden[f.subject]; got != (i >= len(findings)/2) {
			t.Errorf("%T hidden=%t", f.subject, got)
		}
	}

	// Merged paths drop per-branch helper region pointers; they remain hidden
	// when a hidden helper call existed in base, and stay visible when none did.
	merged := &graph.Path{Merged: true, Regions: []*graph.Region{test.Regions[0]}}
	test.Paths = append(test.Paths, merged)
	mergedFindings := []Finding{{subject: merged}}
	if !c.hiddenSubjects(base, test, mergedFindings)[merged] {
		t.Error("merged path without retained helper region should be hidden when base had hidden call")
	}
	noHiddenBase := &graph.Test{Span: site}
	if c.hiddenSubjects(noHiddenBase, test, mergedFindings)[merged] {
		t.Error("merged path should not be hidden when base had no hidden call")
	}
}
