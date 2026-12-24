package lower

import (
	"math/bits"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// share lets the tests of a family see each other where they use the same
// result. A test that reads the result of a call in its parent has that call
// among its own. What the others check of a result counts for it. A check that
// does not run whenever the parent does is an unknown. perhaps holds the tests
// that do not always start.
func share(family []*graph.Test, perhaps map[*graph.Test]bool) {
	if len(family) < 2 {
		return
	}
	s := sharing{
		madeIn:     map[*graph.Value]*graph.Test{},
		callIn:     map[*graph.Operation]*graph.Test{},
		checkIn:    map[*graph.Check]*graph.Test{},
		checks:     map[*graph.Operation][]*graph.Check{},
		open:       map[*graph.Operation][]*graph.Unknown{},
		opUsers:    map[*graph.Operation][]*graph.Test{},
		runVerdict: map[*graph.Check]verdict{},
		perhaps:    perhaps,
	}
	for _, t := range family {
		for _, v := range t.Values {
			s.madeIn[v] = t
		}
		for _, op := range t.Operations {
			s.callIn[op] = t
		}
	}
	s.observeFamily(family)
	known := make([][]*graph.Unknown, len(family))
	for i, t := range family {
		known[i] = slices.Clone(t.Unknowns)
	}
	for _, t := range family {
		s.borrow(t)
	}
	for _, t := range family {
		seen := make(map[*graph.Operation]bool, len(t.Operations))
		for _, op := range t.Operations {
			if !seen[op] {
				seen[op] = true
				s.opUsers[op] = append(s.opUsers[op], t)
			}
		}
	}
	for _, t := range family {
		s.elsewhere(t, family, known)
	}
}

type sharing struct {
	madeIn     map[*graph.Value]*graph.Test
	callIn     map[*graph.Operation]*graph.Test
	checkIn    map[*graph.Check]*graph.Test
	checks     map[*graph.Operation][]*graph.Check
	open       map[*graph.Operation][]*graph.Unknown
	opUsers    map[*graph.Operation][]*graph.Test
	runVerdict map[*graph.Check]verdict
	perhaps    map[*graph.Test]bool
}

// runs says whether a check runs whenever its family does. In a skipped test it
// never does.
func (s *sharing) runs(c *graph.Check) verdict {
	if v, ok := s.runVerdict[c]; ok {
		return v
	}
	t := s.checkIn[c]
	var v verdict
	switch {
	case t.Skipped:
		v = no
	case s.perhaps[t] || len(t.Paths) == 0 || slices.ContainsFunc(t.Paths, func(p *graph.Path) bool {
		return !slices.Contains(p.Checks, c) && (p.Unknown || p.IsSuccessful() || p.HasExit(bySkip))
	}):
		v = perhaps
	default:
		v = yes
	}
	s.runVerdict[c] = v
	return v
}

// sources lists the values that some values come from, themselves included.
func sources(from ...*graph.Value) []*graph.Value {
	seen := map[*graph.Value]bool{nil: true}
	var out []*graph.Value
	for todo := slices.Clone(from); len(todo) > 0; {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
		todo = append(append(append(todo, v.Receiver), v.Deps...), v.Args...)
	}
	return out
}

// valueSCCs partitions every value reachable from roots into strongly connected
// components in reverse topological order (dependencies before dependents).
func valueSCCs(roots []*graph.Value) (map[*graph.Value]int, [][]*graph.Value) {
	type frame struct {
		v     *graph.Value
		phase int
		idx   int
	}
	index := map[*graph.Value]int{}
	low := map[*graph.Value]int{}
	onStack := map[*graph.Value]bool{}
	comp := map[*graph.Value]int{}
	var tarjan []*graph.Value
	var sccs [][]*graph.Value
	nextIndex := 0

	for _, root := range roots {
		if root == nil || index[root] != 0 {
			continue
		}
		nextIndex++
		index[root], low[root], onStack[root] = nextIndex, nextIndex, true
		tarjan = append(tarjan, root)
		call := []frame{{v: root}}
		for len(call) > 0 {
			top := &call[len(call)-1]
			var child *graph.Value
			for child == nil && top.phase < 3 {
				switch top.phase {
				case 0:
					top.phase = 1
					child = top.v.Receiver
				case 1:
					if top.idx < len(top.v.Deps) {
						child = top.v.Deps[top.idx]
						top.idx++
					} else {
						top.phase, top.idx = 2, 0
					}
				case 2:
					if top.idx < len(top.v.Args) {
						child = top.v.Args[top.idx]
						top.idx++
					} else {
						top.phase = 3
					}
				}
			}
			if child != nil {
				if index[child] == 0 {
					nextIndex++
					index[child], low[child], onStack[child] = nextIndex, nextIndex, true
					tarjan = append(tarjan, child)
					call = append(call, frame{v: child})
				} else if onStack[child] && index[child] < low[top.v] {
					low[top.v] = index[child]
				}
				continue
			}
			v := top.v
			call = call[:len(call)-1]
			if len(call) > 0 {
				parent := call[len(call)-1].v
				if low[v] < low[parent] {
					low[parent] = low[v]
				}
			}
			if low[v] == index[v] {
				cid := len(sccs)
				var scc []*graph.Value
				for {
					w := tarjan[len(tarjan)-1]
					tarjan = tarjan[:len(tarjan)-1]
					onStack[w] = false
					comp[w] = cid
					scc = append(scc, w)
					if w == v {
						break
					}
				}
				sccs = append(sccs, scc)
			}
		}
	}
	return comp, sccs
}

// observeFamily computes which family operations each check and may-check
// unknown depends on, traversing the shared value graph once via SCCs and
// bitset propagation so repeated checks and unknowns do not rewalk the DAG.
func (s *sharing) observeFamily(family []*graph.Test) {
	var roots []*graph.Value
	for _, t := range family {
		for _, c := range t.Checks {
			s.checkIn[c] = t
			roots = append(append(roots, c.Operands...), c.Controls...)
		}
		for _, u := range t.Unknowns {
			if u.MayCheck {
				roots = append(roots, u.Reach...)
			}
		}
	}
	comp, sccs := valueSCCs(roots)
	opID := map[*graph.Operation]int{}
	var ops []*graph.Operation
	for _, scc := range sccs {
		for _, v := range scc {
			if op := v.Origin; op != nil && s.callIn[op] != nil {
				if _, ok := opID[op]; !ok {
					opID[op] = len(ops)
					ops = append(ops, op)
				}
			}
		}
	}
	if len(ops) == 0 {
		return
	}
	words := (len(ops) + 63) / 64
	reach := make([]uint64, len(sccs)*words)
	orDep := func(dst []uint64, cid int, d *graph.Value) {
		if d == nil {
			return
		}
		if dcid := comp[d]; dcid != cid {
			src := reach[dcid*words : (dcid+1)*words]
			for k := range words {
				dst[k] |= src[k]
			}
		}
	}
	for cid, scc := range sccs {
		dst := reach[cid*words : (cid+1)*words]
		for _, v := range scc {
			if op := v.Origin; op != nil {
				if id, ok := opID[op]; ok {
					dst[id/64] |= 1 << (uint(id) % 64)
				}
			}
			orDep(dst, cid, v.Receiver)
			for _, d := range v.Deps {
				orDep(dst, cid, d)
			}
			for _, d := range v.Args {
				orDep(dst, cid, d)
			}
		}
	}

	tmp := make([]uint64, words)
	orValues := func(vs []*graph.Value) {
		for _, v := range vs {
			if v == nil {
				continue
			}
			src := reach[comp[v]*words : (comp[v]+1)*words]
			for k := range words {
				tmp[k] |= src[k]
			}
		}
	}
	for _, t := range family {
		for _, c := range t.Checks {
			clear(tmp)
			orValues(c.Operands)
			orValues(c.Controls)
			for w, word := range tmp {
				for word != 0 {
					b := bits.TrailingZeros64(word)
					word &= word - 1
					op := ops[w*64+b]
					s.checks[op] = append(s.checks[op], c)
				}
			}
		}
		for _, u := range t.Unknowns {
			if !u.MayCheck {
				continue
			}
			clear(tmp)
			orValues(u.Reach)
			for w, word := range tmp {
				for word != 0 {
					b := bits.TrailingZeros64(word)
					word &= word - 1
					op := ops[w*64+b]
					if op != u.Call {
						s.open[op] = append(s.open[op], u)
					}
				}
			}
		}
	}
}

// borrow adds the calls and values of other tests that this one reads.
func (s *sharing) borrow(t *graph.Test) {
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
	seenCalls := map[*graph.Operation]bool{}
	for _, v := range sources(from...) {
		if in := s.madeIn[v]; in == nil || in == t {
			continue
		}
		values = append(values, v)
		if op := v.Origin; op != nil && s.callIn[op] != nil && s.callIn[op] != t && !seenCalls[op] {
			seenCalls[op] = true
			calls = append(calls, op)
		}
	}
	slices.SortStableFunc(calls, func(a, b *graph.Operation) int { return a.Span.Start - b.Span.Start })
	t.Values = slices.Concat(values, t.Values)
	t.Operations = slices.Concat(calls, t.Operations)
	for _, p := range t.Paths {
		p.Operations = slices.Concat(calls, p.Operations)
	}
}

// elsewhere adds what the other tests check of the results in this one. An
// unknown of another test that is wider than its values leaves all of them open.
func (s *sharing) elsewhere(t *graph.Test, family []*graph.Test, known [][]*graph.Unknown) {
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
				t.Elsewhere = append(t.Elsewhere, c)
			case perhaps:
				t.Record(&graph.Unknown{Reason: "a check in another test that may not run", Site: c.Span, Extent: graph.VariableExtent, Reach: slices.Clone(op.Results), MayCheck: true})
			}
		}
		for _, o := range s.opUsers[op] {
			if o != t {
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
		for _, u := range known[i] {
			if u.MayCheck && (open[u] || u.Extent > graph.VariableExtent) {
				t.Record(&graph.Unknown{Reason: u.Reason, Site: u.Site, Extent: graph.VariableExtent, Reach: with[o], MayCheck: true})
			}
		}
	}
}
