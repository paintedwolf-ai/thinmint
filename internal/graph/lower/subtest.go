package lower

import (
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// family is a test with the tests that it starts. One walk reads them all, since
// they share variables and run in order, and each has facts of its own.
type family struct {
	current *lifecycle.Test
	callers []registrationCaller
	inChild bool // even when a helper starts a child without a separate registration
	started registrations
	ran     map[*lifecycle.Test][]*graph.Test
	members []*graph.Test        // in the order in which they ended
	perhaps map[*graph.Test]bool // it does not start on every path of its parent
}

// A child owns its regions. Only registration matching crosses into
// the active caller's regions.
type registrationCaller struct {
	owner  *lifecycle.Test
	region *graph.Region
}

// Each helper call can register the same body for a different test.
type registrations map[*lifecycle.Test]map[syntax.Node][]*lifecycle.Test

func (r registrations) add(t *lifecycle.Test) {
	if r[t.Parent] == nil {
		r[t.Parent] = map[syntax.Node][]*lifecycle.Test{}
	}
	byCall := r[t.Parent]
	byCall[t.Declaration] = append(byCall[t.Declaration], t)
}

// Calls of the same helper within a parent differ by the sites that led
// to the registration. Discovery records them from the outside in.
func (c call) child(body syntax.Node) (found *lifecycle.Test, excluded bool) {
	// A local function declared by an outer test can run in a child.
	// An unrelated call of the same helper does not settle ownership.
	owner := c.current
	for depth := len(c.callers); owner != nil; depth-- {
		for _, path := range owner.Excluded[c.at] {
			if c.via(depth, path) {
				return nil, true
			}
		}
		for _, t := range c.family.started[owner][c.at] {
			if t.Body != body || !c.via(depth, t.Via) {
				continue
			}
			if found != nil {
				c.test.Unresolvable("the subtest registration is ambiguous")
				return nil, false
			}
			found = t
		}
		if found != nil || depth == 0 {
			break
		}
		owner = c.callers[depth-1].owner
	}
	return found, false
}

// Match back to the owning activation. Lowering also enters literals
// on that path, so only the sites recorded by discovery must match.
func (c call) via(depth int, calls []syntax.Node) bool {
	region := c.region
	for i := len(c.callers); len(calls) > 0; i-- {
		for r := region; r != nil && len(calls) > 0; r = r.Parent {
			if r.Kind == "helper" && r.Span == spanOf(calls[len(calls)-1]) {
				calls = calls[:len(calls)-1]
			}
		}
		if i == depth {
			break
		}
		region = c.callers[i-1].region
	}
	return len(calls) == 0
}

// A child can fail locally. Process termination or an escaping panic can
// also prevent the caller from resuming. Implicit throws are speculative.
func interruptsParent(l leaving) bool {
	return l.by == byEnd || l.by != bySkip && l.thrown() && l.exit.Certain
}

// subtest runs a test that this one starts and waits for.
func (c call) subtest() bool {
	// An uninvoked function has no supplied arguments. Discovery still
	// owns the child's checks, but this read starts no registration.
	if !c.live() {
		for _, a := range c.arguments {
			fn := c.about[a.value].runs
			if fn == nil {
				continue
			}
			if child, _ := c.child(fn.node.One(syntax.PartBody)); child != nil && child.Provisional {
				if within(fn.node, c.at) {
					fn.read = true
				}
				return true
			}
		}
	}
	row, body, ok := c.registration()
	if !ok || row.Registers != "test" {
		return false
	}
	fn := c.about[body].runs
	if fn == nil {
		return false
	}
	fn.called = true
	op := c.operation().Origin
	op.Total = true
	outer := c.inChild
	c.inChild = true
	defer func() {
		c.inChild = outer
		if !op.Total {
			c.unknown(unknown{reason: "a subtest may stop its caller", at: c.at, call: op, extent: graph.CallExtent, jumps: true})
		}
	}()
	t, excluded := c.child(fn.node.One(syntax.PartBody))
	if excluded {
		return true // no helper checks belong to the caller either
	}
	if t == nil {
		op.Total = c.part(row, fn)
		return true
	}
	rows := []*lifecycle.Row{nil}
	if len(t.Rows) > 0 && len(c.family.started[t]) == 0 {
		rows = rows[:0]
		for i := range t.Rows {
			rows = append(rows, &t.Rows[i])
		}
	}
	paths, base := c.now.paths, c.fork()
	start, ended := c.now, []flow(nil)
	for i, r := range rows {
		one := subtest{call: c, Test: t, row: r, index: i, fn: fn}
		env, returns := one.run(row, start)
		op.Total = op.Total && returns
		ended = append(ended, flow{[]path{{}}, env})
	}
	c.now = flow{paths, c.join(base, ended...).env}
	return true
}

// part runs a subtest that a helper starts. It has no name of its own, and its
// checks are those of the test that calls the helper.
func (c call) part(row *frameworks.LifecycleRow, fn *closure) bool {
	base := c.fork()
	out := c.exits(func() { call{walker: c.walker, at: c.at, arguments: []argument{{value: c.handle(row)}}}.enter(fn) })
	ended := []flow{c.now}
	for _, l := range out {
		if l.by == bySkip {
			ended = append(ended, c.catch(l, yes))
		}
	}
	c.now = c.join(base, ended...)
	for _, l := range out {
		switch {
		case l.by == bySkip:
		case c.now.live():
			c.out = append(c.out, l) // the test has failed, whatever comes next
		default:
			ended = append(ended, flow{l.flow.paths, l.flow.env.push()})
		}
	}
	if !c.now.live() {
		c.now = c.join(base, ended...)
	}
	return !slices.ContainsFunc(out, interruptsParent)
}

func (c call) handle(row *frameworks.LifecycleRow) *graph.Value {
	v := c.made(c.at, "id")
	v.Truth = truthWhen(c.objectAlwaysTruthy(), graph.ConstructedTruth)
	v.TestingHandle = c.Handle(c.test.Lang, row.Provides)
	c.about[v] = about{instance: resolve.Provided(row.Provides)}
	return v
}

// subtest is one run of a test inside the walk of its parent.
type subtest struct {
	call
	*lifecycle.Test
	row   *lifecycle.Row
	index int
	fn    *closure
}

// run returns the variables and whether the caller can rely on resumption.
func (s subtest) run(row *frameworks.LifecycleRow, start flow) (*env, bool) {
	w := s.walker
	outer, test, hooked := w.state, w.test, w.hooked
	block := s.fn.node.One(syntax.PartBody)
	w.callers = append(w.callers, registrationCaller{w.current, outer.region})
	w.current = s.Test
	w.test = &graph.Test{Name: test.Name + "/" + s.Name, Framework: s.Framework, Lang: test.Lang, Skipped: s.Runs.Never}
	w.describes(s.Test, s.row, s.index)
	w.perhaps[w.test] = !start.live() || outer.conditional && !(s.row != nil && outer.region.Kind == "loop" && outer.region.Parent.Kind == "body")
	w.region, w.controls = w.newRegion("body", s.Declaration, nil), nil
	w.conditional, w.level, w.handling, w.hooked, w.out, w.callGaps = false, 0, nil, false, nil, nil
	w.handed = nil
	w.seenDamage = nil
	w.bounds = bounds{reached: map[string]bool{}, statement: outer.statement}
	for _, reason := range slices.Sorted(maps.Keys(outer.reached)) {
		w.limit(reason)
	}
	before := w.relies.Len()
	w.now = flow{env: start.env.push()}
	if start.live() {
		w.now.paths = []path{w.sharedBy(start.paths)}
	}
	w.leftOpen(s.Test)
	if s.row != nil {
		recordGaps(w, s.row.Gaps)
	}
	specs := bindRow(w, s.row, nil)
	base := w.now.env
	depth := 1
	if outer.frame != nil {
		depth = outer.frame.depth + 1
	}
	if depth > maxDepth {
		w.limit("subtest depth limit")
	} else {
		w.afterwards(func() {
			f := &frame{function: s.fn.node, up: s.fn.up, self: s.fn.self, depth: depth}
			f.target = &target{node: f.function, frame: f}
			w.ends = f.target
			w.activate(f, func() *graph.Value {
				call{walker: w, at: s.at, arguments: []argument{{value: s.handle(row)}}}.pass(s.fn)
				return w.bodyOf(s.fn.node)
			})
		})
	}
	finishCallGaps(w, s.Test)
	closing{w}.closes(block)
	// A returning child path may contradict the parent path, since the
	// child started with only the facts common to all parent paths.
	returns := !slices.ContainsFunc(w.out, interruptsParent) && !slices.ContainsFunc(w.test.Unknowns, func(u *graph.Unknown) bool {
		return u.Call != nil && u.Jumps
	})
	after := w.now
	if !after.live() {
		after = w.stopped(base)
	}
	w.ran[s.Test] = append(w.ran[s.Test], w.test)
	w.current = w.callers[len(w.callers)-1].owner
	w.callers = w.callers[:len(w.callers)-1]
	reached, relied := w.reached, w.relies.Truncate(before)
	w.test, w.region, w.controls, w.ends, w.bounds = test, outer.region, outer.controls, outer.ends, outer.bounds
	w.conditional, w.level, w.handling, w.hooked, w.out, w.callGaps = outer.conditional, outer.level, outer.handling, hooked, outer.out, outer.callGaps
	w.handed = outer.handed
	w.seenDamage = outer.seenDamage
	if len(w.Touches(s.fn.node).Writes) > 0 {
		w.relies.Add(relied...) // the parent reads what was written
	}
	for _, reason := range slices.Sorted(maps.Keys(reached)) {
		w.limit(reason)
	}
	// Do not leak child-only row specialization back into the parent loop
	// environment unless the child body itself overwrote the loop variable.
	for _, sp := range specs {
		if sp.slot != nil && after.env.kept(sp.slot) == sp.bound {
			after.env.set(sp.slot, sp.prior, sp.at)
		}
	}
	return after.env, returns
}

// stopped is what holds after a test that never reaches its end: what a skip
// leaves, or a failure if there is no skip.
func (w *ways) stopped(base *env) flow {
	var skipped, failed []flow
	for _, l := range w.out {
		if l.by == bySkip {
			skipped = append(skipped, l.flow)
		} else {
			failed = append(failed, l.flow)
		}
	}
	if len(skipped) == 0 {
		skipped = failed
	}
	return w.join(base, skipped...)
}

// sharedBy is one path that knows what all of them know. Its history is empty.
func (m *memory) sharedBy(paths []path) path {
	out := path{known: paths[0].known, unknown: paths[0].unknown}
	for _, p := range paths[1:] {
		out.known, out.unknown = m.shared(out.known, p.known), out.unknown && p.unknown
	}
	return out
}
