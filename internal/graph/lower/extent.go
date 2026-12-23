package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// extent runs the subject of a check, and judges how it ends.
func (r *reading) extent(s checks.Step, run func()) *graph.Value {
	operands := r.operands(s.At, s.Operands)
	base := r.fork()
	if s.Row.Effect == "protects" {
		out := r.watch(s.At, func() { r.in("body", s.At, false, run) })
		return r.protected(s, base, out)
	}
	switch s.Subject.Use {
	case "must_fail":
		var region *graph.Region
		out := r.watch(s.At, func() {
			region = r.in("expected_failure", s.At, false, func() {
				run()
				if !silent(blockOf(s)) {
					r.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, s.At, nil)
				}
			})
		})
		region.Variant = "block"
		gather(region, r.test.Regions)
		return r.expected(s, base, out, operands, region)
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
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	c.Fatal = failing(s.Row)
	r.record(c)
	return nil
}

// blockOf is the code that a check of a failure runs, or none if it runs more.
func blockOf(s checks.Step) syntax.Node {
	around := s.At.Parent()
	if around.Valid() && around.Kind() == syntax.Binding {
		around = around.Parent()
	}
	switch block := s.Subject.Node; {
	case around.Valid() && around.Kind() == syntax.Resource:
		if len(around.All(syntax.PartItems)) > 1 {
			return syntax.Node{}
		}
		return around.One(syntax.PartBody)
	case block.Valid() && block.Kind() == syntax.Lambda:
		return block.One(syntax.PartBody)
	default:
		return block
	}
}

// silent says that code certainly throws nothing: it writes literals, and gives
// them to variables. Almost anything else can fail in a way that this reading does
// not follow, such as a call that lacks an argument. A block that expects a failure
// is then never certain to miss it.
func silent(n syntax.Node) bool {
	if !n.Valid() {
		return false
	}
	switch n.Kind() {
	case syntax.Literal:
		return true
	case syntax.Block:
		return !slices.ContainsFunc(n.All(syntax.PartItems), func(x syntax.Node) bool { return !silent(x) })
	case syntax.Binding:
		return n.Attr(syntax.AttrOp) == "" &&
			!slices.ContainsFunc(n.All(syntax.PartTargets), func(x syntax.Node) bool { return x.Kind() != syntax.Name }) &&
			!slices.ContainsFunc(n.All(syntax.PartValues), func(x syntax.Node) bool { return !silent(x) })
	}
	return false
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
	if s.Source.From == "block" && s.Node.Kind() != syntax.Lambda {
		return r.eval(s.Node)
	}
	v := r.valueOf(s.Node)
	fn := r.about[v].runs
	if fn == nil {
		if fns, complete, _ := r.Functions(s.Node); complete && len(fns) == 1 {
			fn = &closure{node: fns[0], up: r.frameAround(fns[0])}
		}
	}
	c := call{walker: r.walker, at: s.Node, callee: v}
	for _, a := range s.Applied {
		c.arguments = append(c.arguments, argument{a.Label(), a.Attr(syntax.AttrSpread) != "", r.valueOf(a)})
	}
	if fn != nil {
		return c.apply(fn)
	}
	return c.unresolved("unresolved call")
}

// protected runs what a row says is like a try: suppress, runCatching or the
// catch of a promise.
func (r *reading) protected(s checks.Step, base *env, out []leaving) *graph.Value {
	result := r.temporary()
	ended := []flow{r.now}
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
			ended = append(ended, r.swallow(l, accepts))
		}
	}
	for _, o := range s.Operands {
		if o.Role != frameworks.AsHandler || !o.Node.Valid() {
			continue
		}
		r.now = r.join(base, ended[1:]...)
		r.in("handler", o.Node, true, func() {
			v := r.eval(o.Node)
			if fn := r.about[v].runs; fn != nil {
				r.set(result, call{walker: r.walker, at: s.At, arguments: []argument{{}}}.enter(fn))
			}
		})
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
		v := r.extent(last, func() {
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
