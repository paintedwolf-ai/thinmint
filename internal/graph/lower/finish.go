package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// finish turns the paths that reached the end and those that left into facts. A
// path states what runs if the calls and checks before it complete, so the ways
// out that only cleanup saw are not paths of the test.
func (w *state) finish() {
	paths, incomplete := slices.Clone(w.now.paths), []path(nil)
	for _, l := range w.out {
		if l.exit.Implicit || l.exit.Check != nil && !l.exit.Certain {
			incomplete = append(incomplete, l.flow.paths...)
		} else {
			paths = append(paths, l.flow.paths...)
		}
	}
	if len(paths) == 0 {
		paths = incomplete
	}
	// No code runs after finish, so path-local value choices are no longer read.
	// Clearing them keeps final merge linear while preserving histories, exits,
	// skip verdicts, assumptions, and unresolved branches via likeness.
	for i := range paths {
		paths[i].known = nil
	}
	h := &histories{}
	for _, p := range (&merging{ways: &w.ways}).merge(flow{paths, nil}).paths {
		w.test.Paths = append(w.test.Paths, h.facts(p))
	}
	for _, u := range w.rejections {
		if h.missed[rejection{u}] {
			w.test.Record(u)
		}
	}
	if h.full {
		w.limit("path size limit")
	}
	// An interrupted walk can leave a path without its failure exit.
	if w.overBudget() || h.full {
		for _, p := range w.test.Paths {
			p.Unknown, p.Merged = true, p.Merged || h.full
		}
	}
	is := w.skipped()
	w.test.Skipped = w.test.Skipped || is == yes
	w.test.MaySkip = !w.test.Skipped && is == perhaps
}

// facts lists the events of a path in order.
func (h *histories) facts(p path) *graph.Path {
	history := h.of(p.last, nil)
	events := history.events
	out := &graph.Path{Unknown: p.unknown, Merged: history.open, MayCatch: p.mayCatch}
	stopped := map[*graph.Exit]*caught{}
	seen := map[rejection]bool{}
	threw := map[*graph.Operation]bool{}
	for _, what := range events {
		switch e := what.(type) {
		case unsettled:
			out.SettlementOpen = true
		case observed:
			seen[rejection(e)] = true
		case caught:
			stopped[e.exit] = &e
		case threwCall:
			threw[e.op] = true
		}
	}
	for _, what := range events {
		switch e := what.(type) {
		case rejection:
			if !seen[e] {
				if h.missed == nil {
					h.missed = make(map[rejection]bool)
				}
				h.missed[e] = true
			}
		case *graph.Check:
			out.Checks = append(out.Checks, e)
		case doubted:
			out.Doubted = append(out.Doubted, e.check)
		case *graph.Operation:
			out.Operations = append(out.Operations, e)
			if e.Unknown && (out.Merged || !threw[e]) {
				out.Assumptions = append(out.Assumptions, e)
			}
		case *graph.Region:
			out.Regions = append(out.Regions, e)
		case *graph.Visit:
			out.Visits = append(out.Visits, e)
		case graph.Span:
			out.Steps = append(out.Steps, e)
		case *graph.Exit:
			if by := stopped[e]; by != nil && by.contained {
				continue
			} else if by != nil || e.MayBeCaught {
				copied := *e
				copied.MayBeCaught = false
				if by != nil {
					copied.Caught, copied.GoesOn, copied.Handler = true, by.goesOn, by.handler
					copied.ExpectedBy = by.expectedBy
				}
				e = &copied
			}
			out.Exits = append(out.Exits, e)
		}
	}
	guard(p, out)
	return out
}

// guard names the condition a path depends on, if there is just one.
func guard(p path, out *graph.Path) {
	if t := p.turned; t != nil && t.of != nil && t.before == nil && !p.visited && len(out.Visits) == 0 && !out.HasCaughtFailure() {
		out.Guard, out.TookThen = t.of, t.truth
	} else if t != nil {
		out.GuardIncomplete = true
	}
}
