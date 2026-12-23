package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// frame is one activation of a function. Its variables are slots of their own.
type frame struct {
	function syntax.Node // not Valid for what lies outside every function
	up       *frame      // the activation in which the function was written
	caller   *frame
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
	if in := f.inside; in != nil && in.held != nil {
		from := len(w.out)
		var before []leaving
		left, before = w.missed(base, in.held, left, f)
		w.proceed(in.held, left)
		left = append(slices.Clone(w.out[from:]), before...)
		w.out = w.out[:from]
	}
	w.place = outer
	f.over = !f.shared
	for i := range left {
		if l := &left[i]; l.to == f.target {
			l.flow.env = l.flow.env.push()
			w.put(l.flow.env, result, l.value)
		}
	}
	w.take(base, left, func(l *leaving) bool { return l.to == f.target })
	return w.now.env.get(result)
}

// missed takes out the paths on which a function ended before it handed over. Who
// waited for that fails, also where the function returned.
func (w *walker) missed(base *env, c *cleaning, left []leaving, f *frame) (passed, before []leaving) {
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
	ended := []flow{not}
	for _, l := range left {
		came, not := apart(l.flow)
		if came.live() {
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
	w.now = now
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
func (w *walker) ending(fn syntax.Node, v *graph.Value) *graph.Value {
	if !fn.Valid() {
		return nil
	}
	body := fn.One(syntax.PartBody)
	last := fn.Attr(syntax.AttrValue) == "last"
	switch w.rules.ReturnLast {
	case language.Body:
		last = true
	case language.Lambda:
		last = last || fn.Kind() == syntax.Lambda
	case language.Single:
		last = last || body.Kind() != syntax.Block || len(body.All(syntax.PartItems)) == 1
	}
	if !last {
		return nil
	}
	return v
}

// enter runs a function at a call. Its checks and exits belong to the test.
func (c call) enter(fn *closure) *graph.Value {
	f := c.frameOf(fn)
	if reason := c.refuses(f); reason != "" {
		return c.unresolved(reason)
	}
	fn.called = true
	c.depends(fn.node)
	c.frames++
	var v *graph.Value
	run := func() {
		v = c.activate(f, func() *graph.Value {
			c.pass(fn)
			return c.bodyOf(fn.node)
		})
	}
	if fn.node == c.at {
		run() // it is written where it runs, so nothing is called
	} else {
		c.in("helper", c.at, false, run)
	}
	return v
}

func (c call) frameOf(fn *closure) *frame {
	f := &frame{function: fn.node, up: fn.up, caller: c.frame, self: fn.self, site: c.frame.site, depth: c.frame.depth + 1}
	if f.site == nil {
		at := c.span(c.at)
		f.site = &at
	}
	return f
}

// through enters a function and keeps the call as a fact of the test. Its results
// stand for what the function gave.
func (c call) through(fn *closure, s *summary) *graph.Value {
	op := c.operation().Origin
	c.describe(op, fn.node, s)
	gave := c.enter(fn)
	if gave == nil {
		return op.Results[0]
	}
	all := []*graph.Value{gave}
	if gave.Kind == collectionKind && gave.Name == "tuple" && len(op.ResultTypes) > 1 && len(gave.Args) == len(op.ResultTypes) {
		all = gave.Args
	}
	op.Returned = all[0]
	for i, v := range c.results(c.at, op, len(all)) {
		known := c.about[all[i]]
		known.stands = all[i]
		c.about[v] = known
		v.Deps, v.Unknown, v.AlwaysTruthy = append(v.Deps, all[i]), all[i].Unknown, all[i].AlwaysTruthy
		if v.Type == "" {
			v.Type = all[i].Type
		}
	}
	return op.Results[0]
}

func (w *walker) refuses(f *frame) string {
	for up := f.caller; up != nil; up = up.caller {
		if up.function == f.function {
			return "recursion"
		}
	}
	switch {
	case f.depth > maxDepth:
		return "helper depth limit"
	case w.frames >= maxFrames:
		return "helper call limit"
	case !f.function.One(syntax.PartBody).Valid():
		return "a function without a body"
	}
	return ""
}

// lambda is a function that is written as a value.
func (w *walker) lambda(n syntax.Node) *graph.Value {
	v := w.made(n, functionKind)
	v.AlwaysTruthy = true
	c := &closure{node: n, up: w.frame, value: v}
	w.frame.share()
	if !n.Has(syntax.IsOwnSelf) {
		c.self = w.frame.self
	}
	w.about[v] = about{runs: c}
	w.closures = append(w.closures, c)
	if w.rules.ScopeDefaults == language.Around {
		for _, p := range n.All(syntax.PartParameters) {
			if d := p.One(syntax.PartDefault); d.Valid() {
				if c.defaults == nil {
					c.defaults = map[syntax.Node]*graph.Value{}
				}
				c.defaults[p] = w.value(d)
			}
		}
	}
	return v
}

// nested is a function declared inside another one.
func (w *walker) nested(n syntax.Node) *graph.Value {
	v := w.lambda(n)
	w.about[v].runs.self = nil
	for _, a := range slices.Backward(n.All(syntax.PartAnnotations)) {
		v = w.annotated(a, v)
	}
	binder{w}.bindName(n, v)
	return v
}

// class reads a class that is declared inside a function. A static field gets
// its value there. Who calls the other members is not followed, so a check in one
// leaves the test open.
func (w *walker) class(n syntax.Node) *graph.Value {
	u := unknown{reason: "a class in the test", at: n, extent: graph.CallExtent}
	for _, m := range n.All(syntax.PartMembers) {
		may := false
		switch {
		case m.Kind() == syntax.Function:
			may = w.summary(m).acts != no
		case m.Kind() == syntax.Field && m.Has(syntax.IsStatic):
			w.eval(m.One(syntax.PartValue))
		default:
			may = contents(m).mayCheck
		}
		u.mayCheck, u.mayExit = u.mayCheck || may, u.mayExit || may
	}
	v := w.made(n, "type")
	w.frame.share()
	touch := w.Touches(n)
	for _, b := range slices.Concat(touch.Reads, touch.Captures) {
		if x := w.now.env.get(w.slotOf(b)); x != nil {
			u.reach = append(u.reach, x)
			spread{&w.state}.escape(x, v, map[*graph.Value]bool{}) // the class can keep a function, or hand it on
		}
	}
	if u.mayCheck {
		w.unknown(u)
	}
	for _, b := range touch.Writes {
		if !within(b.Scope, n) {
			spread{&w.state}.lose(w.slotOf(b), v)
		}
	}
	return v
}

// annotated passes a function to its annotation, which may run or replace it. An
// annotation that is a type of the project only marks it.
func (w *walker) annotated(a syntax.Node, v *graph.Value) *graph.Value {
	value := a.One(syntax.PartValue)
	if id := w.Identity(value); id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class {
		return v
	}
	return call{walker: w, at: a, callee: w.eval(value), arguments: []argument{{value: v}}}.perform()
}

// yields counts the places where the code of a function hands over.
func yields(n syntax.Node) int {
	switch n.Kind() {
	case syntax.Function, syntax.Lambda, syntax.Class:
		return 0
	}
	all := 0
	for _, c := range n.Children() {
		all += yields(c)
	}
	if n.Kind() == syntax.Yield {
		all++
	}
	return all
}

// handOver runs what is further in, in the middle of a function. The rest of the
// function runs however that ends, and none of its handlers sees a failure.
func (w *walker) handOver(in *inside, v *graph.Value) *graph.Value {
	in.ran = true
	if !in.at.Valid() && yields(w.frame.function.One(syntax.PartBody)) > 1 {
		w.unknown(unknown{reason: "which of several places hands over", at: w.frame.function, extent: graph.DeclarationExtent, mayCheck: true, mayExit: true})
	}
	base := w.fork()
	var sent *graph.Value
	out := w.watch(w.frame.function, func() { sent = in.run(v) })
	in.held = w.wait(base, out)
	return sent
}

// uncalled reads the functions that the body of a test makes and nothing calls.
// Of one that other code has, it is not known whether it runs.
func (w *walker) uncalled(body syntax.Node) {
	end := w.now
	passed := w.passedOn()
	for i := 0; i < len(w.closures); i++ {
		c := w.closures[i]
		if c.called || c.read || !within(c.node, body) {
			continue
		}
		c.read = true
		if c.escaped || passed[c.value] {
			w.mayRun(c)
			continue
		}
		w.aside(c, end, "")
	}
	for i := 0; i < len(w.handed); i++ {
		if h := w.handed[i]; !h.called { // else its checks have run already
			w.aside(h, end, "uninvoked")
		}
	}
	w.now = end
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
func (w *walker) mayRun(c *closure) {
	if w.summary(c.node).acts == no {
		return
	}
	u := unknown{reason: "a function that other code may run", at: c.node, extent: graph.CallExtent, mayCheck: true}
	u.reach = w.seenBy(c)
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

// unused leaves the test open where the body of a call that checks something
// was not seen to run. A value that nothing takes never runs it.
func (w *walker) unused() {
	for _, p := range w.postponed {
		if p.ran || p.test != w.test || p.op.Discarded {
			continue
		}
		if w.summary(p.fn.node).acts != no {
			w.unknown(unknown{reason: "a body that runs when its value is used", at: p.at, extent: graph.CallExtent, call: p.op, reach: slices.Clone(p.op.Arguments), mayCheck: true, mayExit: true})
		}
	}
}

// passedOn lists the values that are a part or an argument of something, and the
// functions that one of those can call.
func (w *walker) passedOn() map[*graph.Value]bool {
	out := map[*graph.Value]bool{}
	add := func(all ...*graph.Value) {
		for _, v := range all {
			out[v] = true
		}
	}
	for _, t := range w.members {
		for _, v := range t.Values {
			add(v.Args...)
			add(v.Deps...)
			add(v.Receiver)
		}
		for _, op := range t.Operations {
			add(op.Arguments...)
		}
		for _, u := range t.Unknowns {
			add(u.Reach...)
		}
	}
	for _, all := range w.byObject {
		for _, s := range all {
			add(w.now.env.kept(s))
		}
	}
	waits := func(c *closure) bool {
		return slices.ContainsFunc(w.postponed, func(p *postponed) bool { return p.fn == c && !p.ran })
	}
	for again := true; again; {
		again = false
		for _, c := range w.closures {
			if !waits(c) && (c.called || !c.escaped && !out[c.value]) {
				continue
			}
			for _, v := range w.seenBy(c) {
				if v != nil && w.about[v].runs != nil && !out[v] {
					out[v], again = true, true
				}
			}
		}
	}
	return out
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
