package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// frame is one activation of a function. Its variables are slots of their own.
type frame struct {
	function syntax.Node // not Valid for what lies outside every function
	up       *frame      // the activation in which the function was written
	caller   *frame
	captures *writings // writes that may reach any variable here
	self     *graph.Value
	target   *target
	site     *graph.Span // the call in the test that led here
	depth    int
	inside   *inside // what runs in the middle of it
	shared   bool    // something that can outlive it sees its variables
	over     bool    // it has ended, and nothing sees its variables any more
}

// share notes that code may see the variables of an activation after its end.
func (f *frame) share() {
	for ; f != nil && !f.shared; f = f.up {
		f.shared = true
	}
}

// closure is a function with the activation whose variables it sees.
type closure struct {
	node            syntax.Node
	up              *frame
	self            *graph.Value
	called, escaped bool
	check           *graph.Check                 // seen during a direct call
	read            bool                         // as one that nothing calls
	value           *graph.Value                 // what the source holds of it
	defaults        map[syntax.Node]*graph.Value // of the parameters, where the declaration evaluates them
}

// functionAround returns the function or lambda that a node is in, or is.
func functionAround(n syntax.Node) syntax.Node {
	for ; n.Valid(); n = n.Parent() {
		if k := n.Kind(); k == syntax.Function || k == syntax.Lambda {
			return n
		}
	}
	return n
}

func within(n, outer syntax.Node) bool {
	for ; n.Valid(); n = n.Parent() {
		if n == outer {
			return true
		}
	}
	return false
}

// activate runs the body of a function. Its returns end here, after what it
// deferred.
func (w *walker) activate(f *frame, body func() *graph.Value) *graph.Value {
	return w.activateResult(f, body, nil)
}

// A runner observes each returned value after cleanup has had the chance
// to override it and before the return paths join with normal completion.
func (w *walker) activateResult(f *frame, body func() *graph.Value, observe func(*graph.Value)) *graph.Value {
	base, result := w.fork(), w.temporary()
	outer := w.place
	w.place = place{frame: f}
	if f.target == nil {
		f.target = &target{node: f.function, frame: f}
	}
	run := func() {
		if v := body(); v != nil {
			w.set(result, v)
		}
	}
	defers := w.summary(f.function).defers
	left := w.exits(func() {
		if !defers {
			run()
			return
		}
		out := w.watch(f.function, run)
		w.cleanup(base, out, func() { w.runDeferred(f) })
	})
	if in := f.inside; in != nil && in.end != nil {
		// Only live handoffs return a value. A plain return or fallthrough
		// instead of a yield leaves the activation unsettled.
		reached, missed := false, w.now.live()
		for i := range left {
			switch left[i].to {
			case in.end:
				reached = true
				left[i].to = f.target
			case f.target:
				missed = true
			}
		}
		in.handed = reached && !missed
	} else if in != nil && in.held != nil {
		from := len(w.out)
		var before []leaving
		left, before = w.missed(base, in.held, left, f)
		w.proceed(in.held, left)
		left = append(slices.Clone(w.out[from:]), before...)
		w.out = w.out[:from]
	}
	w.place = outer
	f.over = !f.shared
	if observe != nil {
		observe(w.now.env.get(result))
	}
	normal := w.now
	for i := range left {
		if l := &left[i]; l.to == f.target {
			l.flow.env = l.flow.env.push()
			if observe == nil {
				w.put(l.flow.env, result, l.value)
			} else {
				w.now = l.flow
				observe(l.value)
				l.flow = w.now
			}
		}
	}
	w.now = normal
	w.take(base, left, func(l *leaving) bool { return l.to == f.target })
	return w.now.env.get(result)
}

// missed takes out the paths on which a function ended before it handed over. Who
// waited for that fails, also where the function returned. A return after it is
// the end of the function, and what waits goes on as it would have.
func (w *ways) missed(base *env, c *cleaning, left []leaving, f *frame) (passed, before []leaving) {
	apart := func(of flow) (came, not flow) {
		came.env, not.env = of.env, of.env.push()
		for _, p := range of.paths {
			if p.pending != nil && p.pending.of == c {
				came.paths = append(came.paths, p)
			} else {
				not.paths = append(not.paths, p)
			}
		}
		return came, not
	}
	now, not := apart(w.now)
	over, ended := []flow{now}, []flow{not}
	for _, l := range left {
		came, not := apart(l.flow)
		switch {
		case !came.live():
		case l.to == f.target:
			over = append(over, came)
		default:
			on := l
			on.flow = came
			passed = append(passed, on)
		}
		switch {
		case !not.live():
		case l.to == f.target:
			ended = append(ended, not)
		default:
			l.flow = not
			before = append(before, l)
		}
	}
	before = append(before, w.exits(func() {
		if w.now = w.join(base, ended...); w.now.live() {
			w.leave(leaving{by: byThrow, failure: failure{unknown: true}}, f.function)
		}
	})...)
	w.now = w.join(base, over...)
	return passed, before
}

// bodyOf runs the code of a function and returns the value it ends with, if
// the language makes that the result.
func (w *walker) bodyOf(fn syntax.Node) *graph.Value {
	body := fn.One(syntax.PartBody)
	if !body.Valid() {
		return nil
	}
	return w.ending(fn, w.eval(body))
}

// ending is the value of a function whose body ended with v.
func (w *knowledge) ending(fn syntax.Node, v *graph.Value) *graph.Value {
	if !fn.Valid() || !returnsTail(fn) {
		return nil
	}
	return v
}

func returnsTail(fn syntax.Node) bool {
	body := fn.One(syntax.PartBody)
	if !body.Valid() || body.Has(syntax.DiscardsTail) {
		return false
	}
	return fn.Tree().Surface().Rules.ReturnLast == language.Body || fn.Attr(syntax.AttrValue) == "last"
}

// enter runs a function at a call. Its checks and exits belong to the test.
func (c call) enter(fn *closure) *graph.Value {
	f := c.frameOf(fn)
	if reason, limited := c.refuses(f); reason != "" {
		if limited && c.now.live() {
			c.atLimit(reason)
		}
		return c.unresolved(reason)
	}
	fn.called = true
	start := len(c.test.Checks)
	c.frames++
	var v *graph.Value
	run := func() {
		v = c.activate(f, func() *graph.Value {
			if !c.pass(fn) {
				u := c.unresolved("call arguments do not match parameters")
				u.Unknown = true
				return u
			}
			// Unbound spread arguments have no parameter slot linking writes
			// to their owners. Project possible changes before paths can leave.
			if fn.node != c.at && slices.ContainsFunc(c.arguments, func(a argument) bool { return a.spread }) {
				if s := c.summary(fn.node); len(s.changes) > 0 {
					by := c.made(c.at, "call")
					given := passedArgs(c.arguments)
					boundMethod := fn.self != nil && c.takesSelf(c.rules, fn.node)
					for _, of := range s.changes {
						if of.of != anArgument {
							continue
						}
						indices, sure := argumentCandidates(fn.node, of.param, given, boundMethod)
						if sure {
							continue
						}
						for _, ai := range indices {
							a := c.arguments[ai]
							if a.value == nil {
								continue
							}
							if a.spread || of.inside {
								spread{&c.state}.mutation().loseInside(a.value, by)
							} else {
								spread{&c.state}.mutation().given(a.value, by)
							}
						}
					}
				}
			}
			return c.bodyOf(fn.node)
		})
	}
	if fn.node == c.at {
		run() // it is written where it runs, so nothing is called
	} else {
		values, loops := len(c.test.Values), len(c.test.Loops)
		r := c.in("helper", c.at, false, func() { c.entered(run) })
		r.ValuesFrom, r.ValuesTo = values, len(c.test.Values)
		r.LoopsFrom, r.LoopsTo = loops, len(c.test.Loops)
	}
	if !c.speculative && len(c.test.Checks) == start+1 {
		fn.check = c.test.Checks[start]
	}
	return v
}

func (c call) frameOf(fn *closure) *frame {
	f := &frame{function: fn.node, up: fn.up, caller: c.frame, self: fn.self, site: c.frame.site, depth: c.frame.depth + 1}
	if f.site == nil {
		at := spanOf(c.at)
		f.site = &at
	}
	return f
}

// through enters a function and keeps the call as a fact of the test. Its results
// stand for what the function gave.
func (c call) through(fn *closure, s *summary, op *graph.Operation) *graph.Value {
	c.start(op)
	c.describe(op, fn.node, s)
	gave := c.enter(fn)
	if gave == nil {
		return op.Results[0]
	}
	all := []*graph.Value{gave}
	if gave.Kind == collectionKind && gave.Name == "tuple" && len(op.ResultTypes) > 1 && len(gave.Args) == len(op.ResultTypes) {
		all = gave.Args
	}
	c.recordReturn(op, all[0])
	for i, v := range (binder{c.walker}).results(c.at, op, len(all)) {
		known := c.about[all[i]]
		known.stands, known.written = all[i], false
		c.about[v] = known
		c.addDeps(v, all[i])
		v.Unknown, v.Truth = all[i].Unknown, all[i].Truth
		if v.AlwaysTruthy() && (op.Production || op.MayBeProduction) {
			v.Truth = graph.CurrentTruth
		}
		inheritResultType(v, all[i])
	}
	return op.Results[0]
}

func (w *ways) refuses(f *frame) (reason string, limited bool) {
	for up := f.caller; up != nil; up = up.caller {
		if up.function == f.function {
			return "recursion", false
		}
	}
	switch {
	case f.depth > maxDepth:
		return "helper depth limit", true
	case w.frames >= maxFrames:
		return "helper call limit", true
	case !f.function.One(syntax.PartBody).Valid():
		return "a function without a body", false
	}
	return "", false
}

// handOver runs what is further in, in the middle of a function. The rest of the
// function runs however that ends, and none of its handlers sees a failure.
func (w *walker) handOver(in *inside, v *graph.Value) *graph.Value {
	if in.end != nil {
		// Transfer the branch without publishing a return at the yield site.
		w.depart(leaving{by: byReturn, to: in.end, value: v, exit: &graph.Exit{Kind: byReturn}})
		return nil
	}
	in.handed = true
	if in.several {
		w.unknown(unknown{reason: "which of several places hands over", at: w.frame.function, extent: graph.DeclarationExtent, mayCheck: true, mayExit: true})
	}
	base := w.fork()
	var sent *graph.Value
	out := w.watch(w.frame.function, func() { sent = in.run(v) })
	in.held = w.wait(base, out)
	return sent
}

// aside reads a function whose checks are on no path of the test.
func (w *walker) aside(c *closure, end flow, mayBe string) {
	kind := "uninvoked"
	if mayBe != "" {
		kind = "helper"
	}
	w.now = flow{env: end.env.push()}
	w.exits(func() {
		w.in(kind, c.node, true, func() {
			w.region.MayBe = mayBe
			f := &frame{function: c.node, up: c.up, caller: w.globals, self: c.self}
			w.activate(f, func() *graph.Value {
				call{walker: w, at: c.node}.pass(c)
				return w.bodyOf(c.node)
			})
		})
	})
}

// mayRun says that other code has a function and may call it.
func (w *walker) mayRun(c *closure, op *graph.Operation) {
	s := w.summary(c.node)
	if s.acts == no {
		return
	}
	u := unknown{reason: "a function that other code may run", at: c.node, extent: graph.CallExtent, mayCheck: true}
	u.reach = w.seenBy(c)
	u.callbackAt = op
	// A reference held only inside another local value is not an escape.
	if op != nil || c.escaped {
		u.callback = graph.OpenChecks
	}
	if s.sole >= graph.KnownSites && !s.hides && !s.open && c.check != nil && w.test.CheckOrder(c.check) >= 0 &&
		c.check.Span == spanOf(c.node.One(syntax.PartBody)) {
		u.callback = s.sole
	}
	w.unknown(u)
	if !slices.ContainsFunc(w.handed, func(h *closure) bool { return h.node == c.node }) {
		w.handed = append(w.handed, c)
	}
}

// postponed is a call whose body runs when its value is used.
type postponed struct {
	fn   *closure
	op   *graph.Operation
	at   syntax.Node
	test *graph.Test
	ran  bool
}

// seenBy lists what the variables hold that a function uses from around it.
func (w *scope) seenBy(c *closure) []*graph.Value {
	outer := w.frame
	w.frame = c.up
	var out []*graph.Value
	touch := w.names.Touches(c.node)
	for _, b := range slices.Concat(touch.Reads, touch.Captures) {
		out = append(out, w.now.env.get(w.slotOf(b)))
	}
	w.frame = outer
	return out
}

// A summary carries the nonlocal roots exposed to a call, including those
// passed on by nested callees. A member exposure covers its whole holder.
func (w *scope) exposedBindings(up *frame, changes []changing, visit func(*graph.Value)) {
	w.cost.Work += len(changes)
	if w.overBudget() {
		return
	}
	for _, c := range changes {
		if c.of != aVariable {
			continue
		}
		// Look only in existing live storage before the call can change it.
		b := *c.name
		if s := w.slots[slot{frame: w.ownerFrom(up, b), name: b}]; s != nil {
			visit(w.now.env.kept(s))
		}
	}
}
