package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// share lets the tests of a family see each other where they use the same
// result. A test that reads the result of a call in its parent has that call
// among its own. What the others check of a result counts for it. A check that
// does not run whenever the parent does is an unknown. perhaps holds the tests
// that do not always start.
func share(family []*graph.Test, perhaps map[*graph.Test]bool, left *fileSpace) bool {
	// Each member still holds only the values and operations it made.
	for _, t := range family {
		if !left.retain(t) {
			return false
		}
	}
	if len(family) < 2 {
		return true
	}
	s := sharing{left: left, madeIn: map[*graph.Value]*graph.Test{}, callIn: map[*graph.Operation]*graph.Test{}, checks: map[*graph.Operation][]*graph.Check{}, open: map[*graph.Operation][]*graph.Unknown{}, checkIn: map[*graph.Check]*graph.Test{}, perhaps: perhaps}
	for _, t := range family {
		for _, v := range t.Values {
			s.madeIn[v] = t
		}
		for _, op := range t.Operations {
			s.callIn[op] = t
		}
	}
	for _, t := range family {
		s.observes(t)
	}
	known := make([][]*graph.Unknown, len(family))
	for i, t := range family {
		known[i] = slices.Clone(t.Unknowns)
	}
	for _, t := range family {
		if !s.borrow(t) {
			return false
		}
	}
	for _, t := range family {
		if !s.elsewhere(t, family, known) {
			return false
		}
	}
	return true
}

type sharing struct {
	left    *fileSpace
	walk    sourceWalk
	madeIn  map[*graph.Value]*graph.Test
	callIn  map[*graph.Operation]*graph.Test
	checkIn map[*graph.Check]*graph.Test
	checks  map[*graph.Operation][]*graph.Check
	open    map[*graph.Operation][]*graph.Unknown
	perhaps map[*graph.Test]bool
}

// runs says whether a check runs whenever its family does. In a skipped test it
// never does.
func (s *sharing) runs(c *graph.Check) verdict {
	t := s.checkIn[c]
	if t.Skipped {
		return no
	}
	misses := func(p *graph.Path) bool { // a path that fails says enough
		return !slices.Contains(p.Checks, c) && (p.Unknown || p.SettlementOpen || p.IsSuccessful() || p.HasExit(bySkip))
	}
	if s.perhaps[t] || len(t.Paths) == 0 || slices.ContainsFunc(t.Paths, misses) {
		return perhaps
	}
	return yes
}

// A family walks many overlapping sets of operands, one at a time. Only
// scratch storage is shared. The next walk overwrites the returned slice.
type sourceWalk struct {
	seen          map[*graph.Value]bool
	stack, values []*graph.Value
}

// Large walks run to completion without making every later reset expensive.
const retainedSources = 4096

func (w *sourceWalk) sources(roots ...[]*graph.Value) []*graph.Value {
	if w.seen == nil {
		w.seen = make(map[*graph.Value]bool)
	} else {
		clear(w.seen)
	}
	todo := w.stack[:0]
	for _, group := range roots {
		todo = append(todo, group...)
	}
	out := w.values[:0]
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if v == nil || w.seen[v] {
			continue
		}
		w.seen[v] = true
		out = append(out, v)
		todo = append(append(append(todo, v.Receiver), v.Deps...), v.Args...)
	}
	if cap(out) > retainedSources || cap(todo) > retainedSources {
		*w = sourceWalk{}
	} else {
		w.stack, w.values = todo, out
	}
	return out
}

// observes notes which calls the checks and the unknowns of a test are about.
func (s *sharing) observes(t *graph.Test) {
	for _, c := range t.Checks {
		s.checkIn[c] = t
		for _, v := range s.walk.sources(c.Operands, c.Controls) {
			if op := v.Origin; op != nil && !slices.Contains(s.checks[op], c) {
				s.checks[op] = append(s.checks[op], c)
			}
		}
	}
	for _, u := range t.Unknowns {
		if !u.MayCheck {
			continue
		}
		for _, v := range s.walk.sources(u.Reach) {
			if op := v.Origin; op != nil && op != u.Call && !slices.Contains(s.open[op], u) {
				s.open[op] = append(s.open[op], u)
			}
		}
	}
}

// borrow adds the calls and values of other tests that this one reads.
func (s *sharing) borrow(t *graph.Test) bool {
	var from []*graph.Value
	for _, v := range t.Values {
		from = append(append(append(from, v.Receiver), v.Deps...), v.Args...)
	}
	for _, c := range t.Checks {
		from = append(append(from, c.Operands...), c.Controls...)
	}
	for _, op := range t.Operations {
		from = append(from, op.Arguments...)
	}
	var values []*graph.Value
	var calls []*graph.Operation
	for _, v := range s.walk.sources(from) {
		if in := s.madeIn[v]; in == nil || in == t {
			continue
		}
		values = append(values, v)
		if op := v.Origin; op != nil && s.callIn[op] != nil && s.callIn[op] != t && !slices.Contains(calls, op) {
			calls = append(calls, op)
		}
	}
	if !s.left.links(len(values)) || !s.left.links(len(calls)) {
		return false
	}
	slices.SortStableFunc(calls, func(a, b *graph.Operation) int { return a.Span.Start - b.Span.Start })
	if len(values) > 0 {
		for _, r := range t.Regions {
			if r.Kind == "helper" {
				r.ValuesFrom += len(values)
				r.ValuesTo += len(values)
			}
		}
	}
	t.Values = slices.Concat(values, t.Values)
	t.Operations = slices.Concat(calls, t.Operations)
	for _, p := range t.Paths {
		if !s.left.links(len(calls)) {
			return false
		}
		p.Operations = slices.Concat(calls, p.Operations)
	}
	return true
}

// elsewhere adds what the other tests check of the results in this one. An
// unknown of another test that is wider than its values leaves all of them open.
func (s *sharing) elsewhere(t *graph.Test, family []*graph.Test, known [][]*graph.Unknown) bool {
	checks, open := map[*graph.Check]bool{}, map[*graph.Unknown]bool{}
	with := map[*graph.Test][]*graph.Value{}
	for _, op := range t.Operations {
		for _, c := range s.checks[op] {
			if s.checkIn[c] == t || checks[c] {
				continue
			}
			checks[c] = true
			switch s.runs(c) {
			case yes:
				if !s.left.links(1) {
					return false
				}
				t.Elsewhere = append(t.Elsewhere, c)
			case perhaps:
				if !s.left.newUnknown(len(op.Results)) {
					return false
				}
				t.Record(&graph.Unknown{Reason: "a check in another test that may not run", Site: c.Span, Extent: graph.VariableExtent, Reach: slices.Clone(op.Results), MayCheck: true})
			}
		}
		for _, o := range family {
			if o != t && slices.Contains(o.Operations, op) {
				with[o] = append(with[o], op.Results...)
			}
		}
		for _, u := range s.open[op] {
			open[u] = true
		}
	}
	for i, o := range family {
		if o == t || len(with[o]) == 0 {
			continue
		}
		// Every unknown from this member uses the same backing slice.
		extra := len(with[o])
		for _, u := range known[i] {
			if u.MayCheck && (open[u] || u.Extent > graph.VariableExtent) {
				if !s.left.newUnknown(extra) {
					return false
				}
				extra = 0
				t.Record(&graph.Unknown{Reason: u.Reason, Site: u.Site, Extent: graph.VariableExtent, Reach: with[o], MayCheck: true})
			}
		}
	}
	return true
}
