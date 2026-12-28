package lower

import (
	"fmt"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// unknown is source or a call that the walk does not understand, with what it
// can do. The two questions are kept apart: which values it reaches, and
// whether it can hold a check or leave.
type unknown struct {
	reason                   string
	at                       syntax.Node
	extent                   graph.Extent
	callback                 graph.CheckCoverage
	call, callbackAt         *graph.Operation
	via                      *graph.Span
	reach                    []*graph.Value
	mayCheck, mayExit, jumps bool
	replaces                 bool // it may put something in the place of a function
	ofPath                   bool // it is only why a path is unknown
}

// unknown records what is not known. Where no path comes, it can do nothing.
func (w *state) unknown(u unknown) {
	if u.mayCheck && u.call != nil && w.frame != nil {
		u.via = w.frame.site
	}
	if !w.tell(u) {
		return
	}
	w.replaced = w.replaced || u.replaces
	if u.replaces && u.call != nil && len(u.call.Results) > 0 {
		for _, s := range slices.Clone(w.byFrame[w.globals]) {
			v := w.now.env.get(s)
			if v == nil {
				continue
			}
			known := w.about[v]
			away := s.name.Scope.Valid() && s.name.Scope.Tree() != u.at.Tree() && known.runs == nil && !known.class().Valid()
			if known.literal != nil || away {
				spread{w}.lose(s, u.call.Results[0])
			}
		}
	}
	if u.mayExit {
		w.reports(u)
		w.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}, call: u.call}, u.at, nil)
	}
	if u.jumps {
		w.now = w.now.uncertainContinuation()
		w.changed(nil)
	}
}

// tell notes what is not known, if a path comes there.
func (w *ways) tell(u unknown) bool {
	if !w.now.live() {
		return false
	}
	if u.reason == "" {
		panic(fmt.Sprintf("an unknown without a reason at %s, a %s", display.Path(u.at.Tree().Path()), u.at.Kind())) // the test is then lost, with this message
	}
	out := &graph.Unknown{Reason: u.reason, Site: spanOf(u.at), Via: u.via, Extent: u.extent, Call: u.call, CallbackAt: u.callbackAt, Callback: u.callback, MayCheck: u.mayCheck, MayExit: u.mayExit, Jumps: u.jumps, OfPath: u.ofPath}
	seen := make(map[*graph.Value]bool, len(u.reach))
	for _, v := range u.reach {
		if v == nil || seen[v] {
			continue
		}
		seen[v] = true
		if a := w.about[v]; a.literal == nil && !a.handed {
			out.Reach = append(out.Reach, v)
		}
	}
	w.test.Record(out)
	return true
}

// reports leaves a path open on which a check failed and was caught, if code
// that may fail the test runs for that reason: no path without a failure comes
// here, or none of those has a value that it gets.
func (w *state) reports(u unknown) {
	if !slices.ContainsFunc(w.now.paths, func(p path) bool { return p.swallowed }) {
		return
	}
	others := slices.DeleteFunc(slices.Clone(w.now.paths), func(p path) bool { return p.handled })
	w.now.paths = slices.Clone(w.now.paths)
	for i := range w.now.paths {
		p := &w.now.paths[i]
		if !p.swallowed {
			continue
		}
		own := func(v *graph.Value) bool {
			return v != nil && !slices.ContainsFunc(others, func(o path) bool { return o.on(v) == p.on(v) })
		}
		p.unknown = p.unknown || len(others) == 0 || len(w.handling) > 0 || slices.ContainsFunc(u.reach, own)
	}
}

// limit reports once that a bound was reached.
func (w *ways) limit(reason string) {
	if !w.reached[reason] {
		w.reached[reason] = true
		w.declarationLimit(reason)
	}
}

// A stopped walk may lose entire branches, including the ones that reach
// checks we already saw. The remaining paths cannot prove reachability.
func (m *maker) declarationLimit(reason string) {
	m.test.Record(&graph.Unknown{
		Reason: m.atLimit(reason), Site: m.test.Span,
		Extent: graph.DeclarationExtent, MayExit: graph.StopsReading(reason),
	})
}

// overBudget reports whether the test has exceeded its work budget and records
// the named work limit once.
func (w *ways) overBudget() bool {
	if w.budget > 0 && w.cost.Work > w.budget {
		w.limit(graph.WorkLimit)
		return true
	}
	return false
}

// exhausted counts the nodes that were read. After a bound nothing is read.
func (w *ways) exhausted() bool {
	w.nodes++
	return w.stoppedReading()
}

func (w *ways) stoppedReading() bool {
	switch {
	case w.overBudget():
	case w.nodes > maxNodes:
		w.limit(graph.SizeLimit)
	default:
		return false
	}
	return true
}

// variables lists the slots of the frames that the current code sees and that
// hold something, in the order of their first use.
func (w *scope) variables() []*slot {
	var out []*slot
	for f := w.frame; f != nil; f = f.up {
		for _, s := range w.byFrame[f] {
			if w.now.env.get(s) != nil {
				out = append(out, s)
			}
		}
	}
	return out
}
