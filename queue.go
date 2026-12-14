package main

import (
	"fmt"
	"sort"

	"github.com/paintedwolf-ai/thin/internal/analyze"
)

var levels = map[string]int{"low": 1, "medium": 2, "high": 3}

type testID struct {
	path, name string
	line       int
}

func id(f analyze.Finding) testID { return testID{f.Path, f.Test, f.TestLine} }

type item struct {
	Severity     string
	Path, Test   string
	Line, Checks int
	Incomplete   bool
	Evidence     []analyze.Finding
}

// Keep all evidence for a selected test, including multiple hits on one line.
func queue(findings []analyze.Finding) []item {
	var items []item
	indexes := map[testID]int{}
	for _, f := range findings {
		k := id(f)
		i, ok := indexes[k]
		if !ok {
			i = len(items)
			indexes[k] = i
			items = append(items, item{Path: f.Path, Test: f.Test, Line: f.TestLine, Checks: f.Checks})
		}
		if levels[f.Severity] > levels[items[i].Severity] {
			items[i].Severity = f.Severity
		}
		items[i].Evidence = append(items[i].Evidence, f)
		items[i].Incomplete = items[i].Incomplete || f.Incomplete
	}
	sort.SliceStable(items, func(i, j int) bool { return levels[items[i].Severity] > levels[items[j].Severity] })
	return items
}
func printQueue(items []item, explain bool) {
	for _, t := range items {
		note := ""
		if t.Incomplete {
			note = ", unresolved calls"
		}
		fmt.Printf("[%s] %s:%d  %s  (%d recognized checks%s)\n", t.Severity, t.Path, t.Line, t.Test, t.Checks, note)
		for _, f := range t.Evidence {
			fmt.Printf("  %d  %s  %s [%s]  %s\n    %s\n", f.Line, f.Rule, analyze.Rules[f.Rule].Title, f.Verdict, f.Expression, f.Evidence)
			if len(f.Slice.Predicates) > 0 {
				fmt.Println("    " + f.Slice.String())
			}
			if explain {
				fmt.Printf("    Operands: %s\n    Review: %s\n", f.Observed, f.Recommendation)
			}
			for _, v := range f.Related {
				fmt.Println("    ↳", v)
			}
		}
	}
}
