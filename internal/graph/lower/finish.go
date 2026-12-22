package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// finish turns the paths that reached the end and those that left into facts.
func (w *walker) finish() {
	paths := slices.Clone(w.now.paths)
	for _, l := range w.out {
		paths = append(paths, l.flow.paths...)
	}
	for _, p := range w.merge(flow{paths, w.now.env}).paths {
		w.test.Paths = append(w.test.Paths, facts(p))
	}
}

// facts lists the events of a path in order.
func facts(p path) *graph.Path {
	out := &graph.Path{Unknown: p.unknown}
	var events []any
	stopped := map[*graph.Exit]bool{}
	for e := p.last; e != nil; e = e.before {
		if c, ok := e.what.(caught); ok {
			stopped[c.exit] = true
		}
		events = append(events, e.what)
	}
	for _, what := range slices.Backward(events) {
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
