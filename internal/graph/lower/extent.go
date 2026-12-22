package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// extent runs the subject of a check, and judges how it ends.
func (w *walker) extent(s checks.Step, values map[syntax.Node]*graph.Value, run func()) *graph.Value {
	operands := w.operands(s.Operands, values)
	base := w.fork()
	if s.Row.Effect == "protects" {
		out := w.watch(s.At, func() { w.in("body", s.At, false, run) })
		return w.protected(s, base, out)
	}
	switch s.Subject.Use {
	case "must_fail":
		var region *graph.Region
		out := w.watch(s.At, func() { region = w.in("expected_failure", s.At, false, run) })
		region.Variant = "block"
		return w.expected(s, base, out, operands)
	case "must_not_fail":
		out := w.watch(s.At, run)
		w.out = append(w.out, out...)
	default:
		run()
	}
	if s.Row.Effect != "check" || s.Subject.Use == "holds_checks" {
		return nil
	}
	c := w.newCheck(s.At, string(s.Kind), operands...)
	c.Fatal = failing(s.Row)
	w.record(c)
	return nil
}

// subject runs the code that a check is about.
func (w *walker) subject(s checks.Subject, values map[syntax.Node]*graph.Value) {
	if !s.Node.Valid() {
		return
	}
	if s.Source.From == "block" && s.Node.Kind() != syntax.Lambda {
		w.eval(s.Node)
		return
	}
	v := w.valueOf(values, s.Node)
	fn := w.about[v].runs
	if fn == nil {
		if fns, complete := w.Functions(s.Node); complete && len(fns) == 1 {
			fn = &closure{node: fns[0], up: w.frameAround(fns[0])}
		}
	}
	c := call{at: s.Node, callee: v}
	for _, a := range s.Applied {
		c.arguments = append(c.arguments, argument{a.Label(), a.Attr(syntax.AttrSpread) != "", w.valueOf(values, a)})
	}
	if fn != nil {
		w.apply(c, fn)
		return
	}
	w.unresolved(c, "unresolved call")
}

// failures are the types that a check expects or a row accepts. Without one,
// any failure will do.
func (w *walker) failures(s checks.Step) []syntax.Node {
	var out []syntax.Node
	for _, o := range s.Operands {
		if o.Role == "failure" && o.Node.Valid() {
			out = append(out, o.Node)
		}
	}
	return out
}

// expected judges the extent of an expected failure. It holds on a path where a
// failure that it accepts leaves the extent, and fails on every other.
func (w *walker) expected(s checks.Step, base *env, out []leaving, operands []*graph.Value) *graph.Value {
	types := w.failures(s)
	completed := w.now
	var held []flow
	var what failure
	for _, l := range out {
		accepts := no
		if l.thrown() {
			accepts = w.accepts(types, l.failure)
		}
		if accepts != no {
			held = append(held, w.catch(l, accepts))
			what = what.or(l.failure)
		}
		if accepts != yes {
			w.out = append(w.out, l)
		}
	}
	w.now = completed
	if w.now.live() {
		w.sometimesIf(len(held) > 0, func() { w.fail(s.At, s.Row.Failure, failure{assertion: true}, nil) })
	}
	w.now = w.join(base, append(held, w.now)...)
	c := w.newCheck(s.At, string(s.Kind), operands...)
	c.Fatal = failing(s.Row)
	for _, t := range types {
		c.ExpectedFailures = append(c.ExpectedFailures, w.typeName(t))
	}
	c.Caught = w.keep(&graph.Value{Span: c.Span, Kind: "exception"})
	w.about[c.Caught] = about{failure: &what}
	w.record(c)
	return c.Caught
}

func (w *walker) typeName(t syntax.Node) string {
	id := w.Identity(t)
	if id.Outcome == resolve.Definite {
		return id.Decl.Name()
	}
	if name := id.FullName(); name != "" {
		return name
	}
	return w.text(t)
}

// protected runs what a row says is like a try: suppress, runCatching or the
// catch of a promise.
func (w *walker) protected(s checks.Step, base *env, out []leaving) *graph.Value {
	result := w.temporary()
	ended := []flow{w.now}
	types := w.failures(s)
	for _, l := range out {
		accepts := no
		if l.thrown() {
			accepts = w.acceptsNamed(s.Row.Accepts, types, l.failure)
		}
		if accepts != yes {
			w.out = append(w.out, l)
		}
		if accepts != no {
			ended = append(ended, w.catch(l, accepts))
		}
	}
	for _, o := range s.Operands {
		if o.Role != "handler" || !o.Node.Valid() {
			continue
		}
		w.now = w.join(base, ended[1:]...)
		w.in("handler", o.Node, true, func() {
			v := w.eval(o.Node)
			if fn := w.about[v].runs; fn != nil {
				w.set(result, w.enter(call{at: s.At, arguments: []argument{{}}}, fn))
			}
		})
		ended = []flow{ended[0], w.now}
	}
	w.now = w.join(base, ended...)
	return w.now.env.get(result)
}

// acceptsNamed also takes the types that a row names in full.
func (w *walker) acceptsNamed(names []string, types []syntax.Node, f failure) verdict {
	if len(names) == 0 {
		return w.accepts(types, f)
	}
	best := no
	for _, name := range names {
		switch {
		case name == w.rules.FailureTypes.Root:
			return yes
		case f.unknown:
			best = max(best, perhaps)
		case f.assertion:
			best = max(best, w.below(w.rules.FailureTypes.Assertion, name))
		default:
			for _, t := range f.types {
				best = max(best, w.isNamed(t, name))
			}
		}
	}
	return best
}

func (w *walker) isNamed(t resolve.Identity, name string) verdict {
	if t.Outcome == resolve.External {
		return w.below(t.FullName(), name)
	}
	return perhaps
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
	e, ok := w.Read(w.instance, source)
	if !ok || len(e.Steps) == 0 || len(e.Gaps) > 0 {
		return nil
	}
	last := e.Steps[len(e.Steps)-1]
	if last.Subject.Source.From != "block" {
		return nil
	}
	return func(rest func()) *graph.Value {
		values := map[syntax.Node]*graph.Value{}
		for _, s := range e.Steps[:len(e.Steps)-1] {
			w.step(s, values)
		}
		v := w.extent(last, values, func() {
			w.bindItem(item, source)
			rest()
		})
		w.bindTo(item, v)
		return v
	}
}

// bindItem gives the name of an item a value for the body.
func (w *walker) bindItem(item, source syntax.Node) {
	if item != source {
		w.bindTo(item, w.derived(source, "opened"))
	}
}

func (w *walker) bindTo(item syntax.Node, v *graph.Value) {
	if item.Kind() == syntax.Binding && v != nil {
		for _, t := range item.All(syntax.PartTargets) {
			w.bind(t, v)
		}
	}
}
