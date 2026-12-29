package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Evaluate the receiver and actual arguments at the call site, including
// unclaimed options. A row's operands are projections, not an evaluation plan.
func (r *reading) prepareCallback(s checks.Step) {
	r.receiver(s.At)
	for _, a := range s.At.All(syntax.PartArguments) {
		if !r.now.live() {
			return
		}
		n := a.One(syntax.PartValue)
		if _, done := r.values[n]; done {
			continue
		}
		v := r.valueOf(n)
		if n.Kind() != syntax.Collection || !r.now.live() {
			continue
		}
		entries := n.All(syntax.PartEntries)
		var parts []part
		if v != nil && v.Kind == collectionKind && len(v.Args) == len(entries) {
			parts, _ = r.walker.parts(v)
		}
		// Missing values must not cause a second evaluation of the entry.
		for i, e := range entries {
			key := e.One(syntax.PartValue)
			if key.Valid() {
				var value *graph.Value
				if parts != nil {
					value = parts[i].value
				}
				r.values[key] = value
			}
		}
	}
}

// extent runs the subject of a check, and judges how it ends.
func (r *reading) extent(s checks.Step, exposesResult bool, run func()) *graph.Value {
	r.prepareCallback(s)
	if s.Row.OpenCompletion {
		if !r.now.live() {
			return nil
		}
		return r.openCallback(s, r.operands(s.At, &s), run)
	}
	operands := r.operands(s.At, &s)
	r.evalGaps(s)
	base := r.fork()
	if s.Row.Effect == "protects" {
		r.record(spanOf(s.At))
		out := r.watch(s.At, func() { r.in("body", s.At, false, run) })
		return r.protected(s, base, out)
	}
	switch s.Subject.Use {
	case "must_fail":
		if s.Negated {
			r.rejectFailure(s, operands, base, run)
			return nil
		}
		var region *graph.Region
		var c *graph.Check
		out := r.watch(s.At, func() {
			region = r.in("expected_failure", s.At, false, func() {
				c = r.activateExpected(s, operands)
				run()
			})
		})
		gather(region, r.test.Regions)
		caught := r.expected(s, base, out, c, region)
		if exposesResult {
			c.Caught = caught
		}
		return caught
	case "must_not_fail":
		out := r.watch(s.At, run)
		r.out = append(r.out, out...)
	default:
		run()
	}
	if s.Row.Effect != "check" || s.Subject.Use == "holds_checks" {
		return nil
	}
	c := r.newCheck(s.At, string(s.Kind), operands...)
	recordRelation(c, s, false)
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	c.Fatal = failing(s.Row)
	r.record(c)
	return nil
}

// A wrapper can retry or keep a failure inside its callback.
// Neither the callback's exits nor its result settle the caller.
func (r *reading) openCallback(s checks.Step, operands []*graph.Value, run func()) *graph.Value {
	callback := r.values[s.Subject.Node]
	caller := r.now.uncertainContinuation()
	base := r.fork()
	r.now = r.now.uncertainContinuation()
	out := r.watch(s.At, func() { r.sometimes(run) })
	ended := []flow{caller, r.now}
	for _, l := range out {
		switch l.by {
		case byThrow, byFailure:
			ended = append(ended, r.catchWith(l, yes, caught{contained: true}))
		default:
			r.out = append(r.out, l)
		}
	}
	r.now = r.join(base, ended...)
	r.result = r.opened(s, callback, operands)
	return r.result
}

// answersFor says that a check asks how each call in a region ends: the region is
// a block that expects a failure, or a branch or a loop in it.
func answersFor(in *graph.Region) bool {
	for in != nil && partOf(in) {
		in = in.Parent
	}
	return in != nil && in.Kind == "expected_failure"
}

// partOf says that code in a region belongs to the region around it.
func partOf(in *graph.Region) bool { return in.Kind == "branch" || in.Kind == "loop" }

// gather gives a block the calls of the regions that belong to it.
func gather(block *graph.Region, regions []*graph.Region) {
	own := map[*graph.Region]bool{block: true}
	for _, in := range regions {
		if own[in.Parent] && partOf(in) {
			own[in] = true
		}
	}
	for _, in := range regions {
		if own[in] && in != block {
			block.Operations = append(block.Operations, in.Operations...)
		}
	}
}

// subject runs the code that a check is about, and returns its result.
func (r *reading) subject(s checks.Subject) *graph.Value {
	if !s.Node.Valid() {
		return nil
	}
	if s.Source.From == "block" {
		return r.eval(s.Node)
	}
	v := r.valueOf(s.Node)
	fn := r.about[v].runs
	if fn == nil {
		if fns, complete, _ := r.Functions(s.Node); complete && len(fns) == 1 && !r.replacedByAnnotation(fns[0]) {
			fn = &closure{node: fns[0], up: r.frameAround(fns[0])}
		}
	}
	c := call{walker: r.walker, at: s.Node, callee: v}
	for _, a := range s.Applied {
		c.arguments = append(c.arguments, supplied(a, r.valueOf(a)))
	}
	if fn != nil {
		return c.apply(fn)
	}
	return c.unresolved("unresolved call")
}

// protected runs what a row says is like a try: suppress or a promise catch.
func (r *reading) protected(s checks.Step, base *env, out []leaving) *graph.Value {
	result := r.temporary()
	ended := []flow{r.now}
	var handlerNode syntax.Node
	var handlerRegion *graph.Region
	for _, o := range s.Operands {
		if o.Role == frameworks.AsHandler && o.Node.Valid() {
			handlerNode = o.Node
			handlerRegion = r.newRegion("handler", o.Node, r.region)
			break
		}
	}
	types, open := r.failures(s), false
	for _, l := range out {
		accepts := no
		if l.thrown() {
			accepts = r.acceptsNamed(s.Row.Accepts, types, l.failure)
		}
		open = open || l.opens(accepts)
		if accepts != yes {
			r.out = append(r.out, l.unless(accepts))
		}
		if accepts != no {
			ended = append(ended, r.swallow(l, accepts, handlerRegion))
		}
	}
	for _, o := range s.Operands {
		if o.Role != frameworks.AsHandler || !o.Node.Valid() {
			continue
		}
		r.now = r.join(base, ended[1:]...)
		run := func() {
			v := r.eval(o.Node)
			if fn := r.about[v].runs; fn != nil {
				r.set(result, call{walker: r.walker, at: s.At, arguments: []argument{{}}}.enter(fn))
			}
		}
		if o.Node == handlerNode && handlerRegion != nil {
			r.enterRegion(handlerRegion, true, run)
		} else {
			r.in("handler", o.Node, true, run)
		}
		ended = []flow{ended[0], r.now}
	}
	r.now = r.join(base, ended...)
	if open {
		r.mayNotTake(s.At, true)
	}
	return r.now.env.get(result)
}

// opens says how an item of a resource takes part in how the body ends: it
// expects a failure, or absorbs one. It is nil for any other item.
func (w *walker) opens(item syntax.Node) func(rest func()) *graph.Value {
	source := item
	if item.Kind() == syntax.Binding {
		if values := item.All(syntax.PartValues); len(values) == 1 {
			source = values[0]
		}
	}
	if source.Kind() != syntax.Call {
		return nil
	}
	e, ok := w.asRow(source)
	if !ok || len(e.Steps) == 0 || len(e.Gaps) > 0 {
		return nil
	}
	last := e.Steps[len(e.Steps)-1]
	if last.Subject.Source.From != "block" {
		return nil
	}
	return func(rest func()) *graph.Value {
		r := w.reading()
		for _, s := range e.Steps[:len(e.Steps)-1] {
			r.step(s)
		}
		v := r.extent(last, item.Kind() == syntax.Binding, func() {
			binder{w}.bindItem(item, source)
			rest()
		})
		binder{w}.bindTo(item, v)
		return v
	}
}

// bindItem gives the name of an item a value for the body.
func (b binder) bindItem(item, source syntax.Node) {
	if item != source {
		b.bindTo(item, b.derived(source, "opened"))
	}
}

func (b binder) bindTo(item syntax.Node, v *graph.Value) {
	if item.Kind() == syntax.Binding && v != nil {
		for _, t := range item.All(syntax.PartTargets) {
			b.bind(t, v)
		}
	}
}
