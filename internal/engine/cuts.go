package engine

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Bounds of what the engine reads for the facts, beside those of one rule.
const (
	observationLimit    query.Limit = "observation limit"
	assertionSliceLimit query.Limit = "assertion slice limit"
	revisionSliceLimit  query.Limit = "revision slice limit"
	checkPairLimit      query.Limit = "check pair limit"
	tablePairLimit      query.Limit = "table exceeds pair limit"
	tableSliceLimit     query.Limit = "table slice limit"
	familyPairLimit     query.Limit = "family exceeds pair limit"
	familySliceLimit    query.Limit = "family slice limit"
)

// cut names the tests that one limit was reached on, and the first of them.
type cut struct {
	first graph.Span
	tests map[string]bool
}

func (r *Run) addCut(limit query.Limit, at graph.Span, tests ...string) {
	c := r.cuts[limit]
	if c == nil {
		c = &cut{first: at, tests: map[string]bool{}}
		if r.cuts == nil {
			r.cuts = map[query.Limit]*cut{}
		}
		r.cuts[limit] = c
	}
	if cmp.Or(strings.Compare(at.Path, c.first.Path), at.Line-c.first.Line) < 0 {
		c.first = at
	}
	for _, t := range tests {
		c.tests[t] = true
	}
}

// Cuts says for each limit how many tests reached it, and where the first is.
func (r *Run) Cuts() []string {
	var out []string
	for _, limit := range slices.Sorted(maps.Keys(r.cuts)) {
		c, what := r.cuts[limit], "Not evaluated in full"
		if limit == query.ProofDisplay {
			what = "Evidence shown in part"
		}
		out = append(out, fmt.Sprintf("%s: %s (%s), first at %s:%d", what, countTests(len(c.tests)), limit, c.first.Path, c.first.Line))
	}
	return out
}

// NotInFull says how many tests were not evaluated in full, or nothing. A
// shortened display of the evidence leaves out no answer.
func (r *Run) NotInFull() string {
	tests := map[string]bool{}
	for limit, c := range r.cuts {
		if limit != query.ProofDisplay {
			maps.Copy(tests, c.tests)
		}
	}
	switch len(tests) {
	case 0:
		return ""
	case 1:
		return "1 test was not evaluated in full"
	}
	return countTests(len(tests)) + " were not evaluated in full"
}

func countTests(n int) string {
	if n == 1 {
		return "1 test"
	}
	return fmt.Sprintf("%d tests", n)
}
