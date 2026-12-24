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
func share(family []*graph.Test, perhaps map[*graph.Test]bool) {
	shareWithBudget(family, perhaps, maxWork)
}

func shareWithBudget(family []*graph.Test, perhaps map[*graph.Test]bool, budget int) {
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
		budget:     budget,
	}
	for _, t := range family {
		for _, v := range t.Values {
			s.madeIn[v] = t
		}
		for _, op := range t.Operations {
			s.callIn[op] = t
		}
	}
	known := make([][]*graph.Unknown, len(family))
	for i, t := range family {
		known[i] = slices.Clone(t.Unknowns)
	}
	for _, t := range family {
		s.borrow(t)
	}
	sharedTest := map[*graph.Test]bool{}
	for _, t := range family {
		seen := make(map[*graph.Operation]bool, len(t.Operations))
		for _, op := range t.Operations {
			if !seen[op] {
				seen[op] = true
				s.opUsers[op] = append(s.opUsers[op], t)
			}
		}
	}
	for _, users := range s.opUsers {
		if len(users) > 1 {
			for _, t := range users {
				sharedTest[t] = true
			}
		}
	}
	if len(sharedTest) == 0 {
		return
	}
	s.observeShared(family, sharedTest)
	if s.work > 0 {
		family[0].Cost.Work += s.work
	}
	for _, t := range family {
		if sharedTest[t] {
			s.elsewhere(t, family, known)
		}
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
	budget     int
	work       int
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

// observeShared computes which shared-test operations each check and may-check
// unknown depends on using a sparse flat value index and reusable stamps.
// Only operations used by shared tests are walked, and only from values that
// actually reach a check or may-check unknown.
func (s *sharing) observeShared(family []*graph.Test, sharedTest map[*graph.Test]bool) {
	valID := map[*graph.Value]int{}
	var vals []*graph.Value
	var todo []int
	intern := func(v *graph.Value) int {
		if v == nil {
			return -1
		}
		if id, ok := valID[v]; ok {
			return id
		}
		id := len(vals)
		valID[v] = id
		vals = append(vals, v)
		todo = append(todo, id)
		return id
	}

	var allChecks []*graph.Check
	var allUnks []*graph.Unknown
	var checksAt [][]int
	var unksAt [][]int
	var unkOwner []int // 0=none, tIdx+1=single test, -1=multiple tests
	var unkTodo []int
	markUnkOwner := func(id, owner int) {
		if len(unkOwner) <= id {
			unkOwner = append(unkOwner, make([]int, id+1-len(unkOwner))...)
		}
		cur := unkOwner[id]
		if cur == -1 || cur == owner {
			return
		}
		if cur == 0 {
			unkOwner[id] = owner
		} else {
			unkOwner[id] = -1
		}
		unkTodo = append(unkTodo, id)
	}
	attachCheck := func(v *graph.Value, cid int) {
		id := intern(v)
		if id < 0 {
			return
		}
		if len(checksAt) <= id {
			checksAt = append(checksAt, make([][]int, id+1-len(checksAt))...)
		}
		checksAt[id] = append(checksAt[id], cid)
	}
	attachUnk := func(v *graph.Value, uid, owner int) {
		id := intern(v)
		if id < 0 {
			return
		}
		if len(unksAt) <= id {
			unksAt = append(unksAt, make([][]int, id+1-len(unksAt))...)
		}
		unksAt[id] = append(unksAt[id], uid)
		markUnkOwner(id, owner)
	}

	testIdx := make(map[*graph.Test]int, len(family))
	for i, t := range family {
		testIdx[t] = i
		if !sharedTest[t] {
			continue
		}
		for _, c := range t.Checks {
			s.checkIn[c] = t
			cid := len(allChecks)
			allChecks = append(allChecks, c)
			for _, v := range c.Operands {
				attachCheck(v, cid)
			}
			for _, v := range c.Controls {
				attachCheck(v, cid)
			}
		}
		for _, u := range t.Unknowns {
			if !u.MayCheck {
				continue
			}
			uid := len(allUnks)
			allUnks = append(allUnks, u)
			for _, v := range u.Reach {
				attachUnk(v, uid, i+1)
			}
		}
	}
	if len(vals) == 0 {
		return
	}

	// Build reverse edges (dependency -> dependent) over reachable values only.
	var rev [][]int
	addRev := func(dep *graph.Value, parent int) {
		did := intern(dep)
		if did < 0 {
			return
		}
		if len(rev) <= did {
			rev = append(rev, make([][]int, did+1-len(rev))...)
		}
		rev[did] = append(rev[did], parent)
	}
	for i := 0; i < len(todo); i++ {
		id := todo[i]
		v := vals[id]
		addRev(v.Receiver, id)
		for _, d := range v.Deps {
			addRev(d, id)
		}
		for _, d := range v.Args {
			addRev(d, id)
		}
	}

	// Propagate which test(s)' MayCheck unknowns reach each value so local-only
	// operations never reached by a foreign test's unknown are skipped.
	propDep := func(dep *graph.Value, owner int) {
		if dep == nil {
			return
		}
		if did, ok := valID[dep]; ok {
			markUnkOwner(did, owner)
		}
	}
	for i := 0; i < len(unkTodo); i++ {
		id := unkTodo[i]
		owner := unkOwner[id]
		v := vals[id]
		propDep(v.Receiver, owner)
		for _, d := range v.Deps {
			propDep(d, owner)
		}
		for _, d := range v.Args {
			propDep(d, owner)
		}
	}

	// Group reachable value origins by operation, keeping shared operations and
	// local-only operations that a foreign test's MayCheck unknown actually reaches.
	opRoots := map[*graph.Operation][]int{}
	var ops []*graph.Operation
	for id, v := range vals {
		op := v.Origin
		if op == nil {
			continue
		}
		users := s.opUsers[op]
		if len(users) == 0 {
			continue
		}
		if len(users) == 1 {
			owner := testIdx[users[0]] + 1
			if id >= len(unkOwner) || unkOwner[id] == 0 || unkOwner[id] == owner {
				continue
			}
		}
		if _, ok := opRoots[op]; !ok {
			ops = append(ops, op)
		}
		opRoots[op] = append(opRoots[op], id)
	}

	valStamp := make([]int, len(vals))
	checkStamp := make([]int, len(allChecks))
	unkStamp := make([]int, len(allUnks))
	var stack []int
	var hitChecks []int
	gen := 0

	step := func() bool {
		s.work++
		return s.budget > 0 && s.work > s.budget
	}

	for idx, op := range ops {
		if s.budget > 0 && s.work >= s.budget {
			s.recordWorkLimit(ops[idx:])
			return
		}
		gen++
		wantChecks := len(s.opUsers[op]) > 1
		stack = stack[:0]
		hitChecks = hitChecks[:0]
		for _, id := range opRoots[op] {
			if valStamp[id] != gen {
				valStamp[id] = gen
				stack = append(stack, id)
			}
		}
		for len(stack) > 0 {
			if step() {
				s.recordWorkLimit(ops[idx:])
				return
			}
			id := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			if wantChecks && id < len(checksAt) {
				for _, cid := range checksAt[id] {
					if step() {
						s.recordWorkLimit(ops[idx:])
						return
					}
					if checkStamp[cid] != gen {
						checkStamp[cid] = gen
						hitChecks = append(hitChecks, cid)
					}
				}
			}
			if id < len(unksAt) {
				for _, uid := range unksAt[id] {
					if step() {
						s.recordWorkLimit(ops[idx:])
						return
					}
					if unkStamp[uid] != gen {
						unkStamp[uid] = gen
						if u := allUnks[uid]; u.Call != op {
							s.open[op] = append(s.open[op], u)
						}
					}
				}
			}
			if id < len(rev) {
				for _, parent := range rev[id] {
					if step() {
						s.recordWorkLimit(ops[idx:])
						return
					}
					if valStamp[parent] != gen {
						valStamp[parent] = gen
						stack = append(stack, parent)
					}
				}
			}
		}
		if len(hitChecks) > 0 {
			slices.Sort(hitChecks)
			out := make([]*graph.Check, len(hitChecks))
			for i, cid := range hitChecks {
				out[i] = allChecks[cid]
			}
			s.checks[op] = out
		}
	}
}

// recordWorkLimit preserves uncertainty for operations whose shared-observation
// walk did not finish within the work budget, recording at most one unknown per
// affected test so limit reporting stays bounded under high fan-out.
func (s *sharing) recordWorkLimit(remaining []*graph.Operation) {
	type pending struct {
		site  graph.Span
		reach []*graph.Value
	}
	byTest := map[*graph.Test]*pending{}
	var order []*graph.Test
	for _, op := range remaining {
		for _, t := range s.opUsers[op] {
			p := byTest[t]
			if p == nil {
				p = &pending{site: op.Span}
				byTest[t] = p
				order = append(order, t)
			}
			p.reach = append(p.reach, op.Results...)
		}
	}
	for _, t := range order {
		p := byTest[t]
		if !slices.Contains(t.Cost.Limits, workLimit) {
			t.Cost.Limits = append(t.Cost.Limits, workLimit)
		}
		t.Record(&graph.Unknown{
			Reason:   workLimit,
			Site:     p.site,
			Extent:   graph.VariableExtent,
			Reach:    p.reach,
			MayCheck: true,
		})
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
