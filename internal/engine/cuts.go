package engine

import (
	"cmp"
	"fmt"
	"iter"
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// Each projection hit its limit once, even when several rules needed
// missing answers. Preserve anonymous warnings for unused projections.
func (r *Report) collectCuts(g *Group, a *arena, cuts []query.Cut) {
	var slice, observation bool
	sliceName := query.SliceLimit
	if a.comparison != nil {
		sliceName = "revision slice limit"
	}
	for _, c := range cuts {
		var counted bool
		switch c.Limit {
		case query.SliceLimit:
			counted, slice = slice, true
			c.Limit = sliceName
		case query.ObservationLimit:
			counted, observation = observation, true
		}
		if counted {
			r.explainCut(g, c)
		} else {
			r.cut(g, c)
		}
	}
	if a.observationLimit && !observation {
		r.cut(g, query.Cut{Limit: query.ObservationLimit})
	}
	if a.sliceLimit && !slice {
		r.cut(g, query.Cut{Limit: sliceName})
	}
}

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

const checkRemaining = "Review the remaining checks and subtests manually"

// recordStops counts each selected row, but warns once at a shared source line.
func (r *Run) recordStops(t graph.Span, limits []string, id string, warned map[string]bool) {
	for _, limit := range limits {
		if !graph.StopsReading(limit) {
			continue
		}
		r.Truncated++
		r.addCut(query.Limit(limit), t, id)
		message := fmt.Sprintf("%s:%d: %s reached. %s", display.Path(t.Path), t.Line, limit, checkRemaining)
		r.warnOnce(warned, message)
	}
}

func (r *Run) warnOnce(warned map[string]bool, message string) {
	if !warned[message] {
		warned[message] = true
		r.Warnings = append(r.Warnings, message)
	}
}

// Cuts says for each limit how many tests reached it, and where the first is.
func (r *Run) Cuts() []string {
	var out []string
	for _, limit := range slices.Sorted(maps.Keys(r.cuts)) {
		c, what := r.cuts[limit], "Not evaluated in full"
		if !limit.OmitsAnswers() {
			what = "Evidence shown in part"
		}
		line := fmt.Sprintf("%s: %s (%s), first at %s:%d", what, countTests(len(c.tests)), limit, display.Path(c.first.Path), c.first.Line)
		if graph.StopsReading(string(limit)) {
			line += ". " + checkRemaining
		}
		out = append(out, line)
	}
	return out
}

// NotInFull says how many tests were not evaluated in full, or nothing. A
// shortened display of the evidence leaves out no answer.
func (r *Run) NotInFull() string {
	tests := map[string]bool{}
	for limit, c := range r.cuts {
		if limit.OmitsAnswers() {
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

// Notice identifies one gap in the requested analysis, independently
// of presentation filters or the number of affected findings.
type Notice struct {
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Rule   string `json:"rule"`
	Reason string `json:"reason"`
}

func (n Notice) Location() string {
	path := display.Path(n.Path)
	if n.Line > 0 {
		return fmt.Sprintf("%s:%d", path, n.Line)
	}
	return path
}

func (n Notice) Detail() string {
	if n.Rule != "" {
		return n.Rule + ": " + n.Reason
	}
	return n.Reason
}

func (n Notice) String() string { return n.Location() + ": " + n.Detail() }

func (r *Run) finishCuts() {
	slices.SortFunc(r.GateCuts, func(a, b Notice) int {
		return cmp.Or(strings.Compare(a.Path, b.Path), cmp.Compare(a.Line, b.Line),
			strings.Compare(a.Rule, b.Rule), strings.Compare(a.Reason, b.Reason))
	})
	r.GateCuts = slices.Compact(r.GateCuts)
}

// Coverage yields every gap and whether it makes this invocation incomplete.
// A proven blocker still takes precedence when choosing the exit code.
func (r *Run) Coverage(gate bool) iter.Seq2[Notice, bool] {
	return func(yield func(Notice, bool) bool) {
		for _, e := range r.Errors {
			if !yield(Notice{Path: e.Path, Reason: "scanner error: " + e.Reason}, true) {
				return
			}
		}
		for _, u := range r.UnanalyzedPaths {
			if !yield(Notice{Path: u.Path, Reason: "not analyzed: " + u.Reason}, gate) {
				return
			}
		}
		for _, cut := range r.GateCuts {
			if !yield(cut, gate) {
				return
			}
		}
	}
}

func (r *Run) Incomplete(gate bool) bool {
	for _, failed := range r.Coverage(gate) {
		if failed {
			return true
		}
	}
	return false
}
