package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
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
		out := r.watch(s.At, func() { region = r.in("expected_failure", s.At, false, run) })
		region.Variant = "block"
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

// failures are the types that a check expects or a row accepts. Without one,
// any failure will do.
func (r *reading) failures(s checks.Step) []syntax.Node {
	var out []syntax.Node
	for _, o := range s.Operands {
		if o.Role == frameworks.AsFailure && o.Node.Valid() {
			out = append(out, o.Node)
		}
	}
	return out
}

// expected judges the extent of an expected failure. It holds on a path where a
// failure that it accepts leaves the extent, and fails on every other.
func (r *reading) expected(s checks.Step, base *env, out []leaving, operands []*graph.Value, region *graph.Region) *graph.Value {
	types := r.failures(s)
	completed := r.now
	var held []flow
	var what failure
	for _, l := range out {
		accepts := no
		if l.thrown() {
			accepts = min(r.accepts(types, l.failure), r.passes(s.Row.NeverAccepts, types, l.failure))
		}
		if accepts != no {
			held = append(held, r.catch(l, accepts))
			what = what.or(l.failure)
		}
		if accepts != yes {
			r.out = append(r.out, l.unless(accepts))
		}
	}
	r.now = completed
	if r.now.live() {
		r.sometimesIf(len(held) > 0, func() { r.fail(s.At, s.Row, nil) })
	}
	r.now = r.join(base, append(held, r.now)...)
	outer := r.region
	r.region = region // the check is about what runs in it
	c := r.newCheck(s.At, string(s.Kind), operands...)
	r.region = outer
	if len(s.Unknown) > 0 || len(s.Gaps) > 0 {
		c.Kind = "condition"
	}
	c.Fatal = failing(s.Row)
	for _, t := range types {
		id := r.Identity(t)
		if r.broad(id) {
			c.Variant = "root_failure"
		}
		c.ExpectedFailures = append(c.ExpectedFailures, typeNamed(id, t))
	}
	if len(types) == 0 && !slices.Contains(s.Unknown, "operands") {
		c.Variant = "any"
	}
	caught := r.keep(&graph.Value{Span: c.Span, Kind: "exception"})
	r.about[caught] = about{failure: &what}
	if p := s.At.Parent(); p.Kind() != syntax.Block && p.Kind() != syntax.Resource {
		c.Caught = caught // the test can look at it
	}
	r.record(c)
	return caught
}

// typeNamed is the full name of a type. One of the project is told apart by
// where it stands.
func typeNamed(id resolve.Identity, t syntax.Node) string {
	if id.Outcome == resolve.Definite {
		return id.Decl.Tree().Path() + "#" + id.Decl.Name()
	}
	if name := id.FullName(); name != "" {
		return name
	}
	return textOf(t)
}

// protected runs what a row says is like a try: suppress, runCatching or the
// catch of a promise.
func (r *reading) protected(s checks.Step, base *env, out []leaving) *graph.Value {
	result := r.temporary()
	ended := []flow{r.now}
	types := r.failures(s)
	for _, l := range out {
		accepts := no
		if l.thrown() {
			accepts = r.acceptsNamed(s.Row.Accepts, types, l.failure)
		}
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
