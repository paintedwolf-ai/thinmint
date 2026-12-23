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
	for _, p := range (merging{w}).merge(flow{paths, w.now.env}).paths {
		w.test.Paths = append(w.test.Paths, facts(p))
	}
	is := w.skipped()
	w.test.Skipped = w.test.Skipped || is == yes
	w.test.MaySkip = !w.test.Skipped && is == perhaps
}

// events lists what is certain on a history after an earlier point, in order.
// open says that more may have happened.
func (e *event) events(after *event) (out []any, open bool) {
	for ; e != after; e = e.before {
		both, ok := e.what.(either)
		if !ok {
			out = append(out, e.what)
			continue
		}
		a, openA := both[0].events(e.before)
		b, openB := both[1].events(e.before)
		on := map[any]bool{}
		for _, x := range b {
			on[x] = true
		}
		n := len(out)
		for _, x := range slices.Backward(a) {
			if on[x] {
				out = append(out, x)
			}
		}
		common := len(out) - n
		open = open || openA || openB || common < len(a) || common < len(b)
	}
	slices.Reverse(out)
	return out, open
}

// facts lists the events of a path in order.
func facts(p path) *graph.Path {
	events, open := p.last.events(nil)
	out := &graph.Path{Unknown: p.unknown, Merged: open}
	stopped := map[*graph.Exit]bool{}
	for _, what := range events {
		if c, ok := what.(caught); ok {
			stopped[c.exit] = true
		}
	}
	for _, what := range events {
		switch e := what.(type) {
		case *graph.Check:
			out.Checks = append(out.Checks, e)
		case *graph.Operation:
			out.Operations = append(out.Operations, e)
			if e.Unknown {
				out.Assumptions = append(out.Assumptions, e)
			}
		case *graph.Region:
			out.Regions = append(out.Regions, e)
		case *graph.Visit:
			out.Visits = append(out.Visits, e)
		case graph.Span:
			out.Steps = append(out.Steps, e)
		case *graph.Exit:
			if stopped[e] {
				copied := *e
				copied.Caught = true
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
	var only *choice
	for c := p.known; c != nil; c = c.before {
		if c.is != nil {
			continue
		}
		if only != nil {
			return
		}
		only = c
	}
	if only != nil && len(out.Visits) == 0 && !out.HasCaughtFailure() {
		out.Guard, out.TookThen = only.of, only.truth
	}
}
