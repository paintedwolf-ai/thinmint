package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// try runs a body, sends what it throws to the handlers, and runs the cleanup
// on every way out of both.
func (w *walker) try(n syntax.Node) *graph.Value {
	base, result := w.fork(), w.temporary()
	protected := func() {
		out := w.watch(n, func() {
			w.in("body", n, false, func() { w.set(result, w.eval(n.One(syntax.PartBody))) })
		})
		if o := n.One(syntax.PartOtherwise); o.Valid() {
			w.set(result, w.eval(o))
		}
		w.handle(base, out, n.All(syntax.PartHandlers), result)
	}
	finally := n.One(syntax.PartFinally)
	if !finally.Valid() {
		protected()
		return w.now.env.get(result)
	}
	out := w.watch(n, protected)
	w.cleanup(base, out, func() {
		w.in("cleanup", finally, false, func() { w.eval(finally) })
	})
	return w.now.env.get(result)
}

// verdict answers whether something holds: no, perhaps or yes.
type verdict int

const (
	no verdict = iota
	perhaps
	yes
)

// handle gives each failure to the first handler that accepts it. One that may
// or may not be accepted goes on both ways.
func (w *walker) handle(base *env, out []leaving, handlers []syntax.Node, result *slot) {
	ended := []flow{w.now}
	for _, h := range handlers {
		var entering []flow
		var what failure
		var rest []leaving
		for _, l := range out {
			accepts := no
			if l.thrown() {
				accepts = w.accepts(h.All(syntax.PartTypes), l.failure)
				if accepts == yes && h.One(syntax.PartTest).Valid() {
					accepts = perhaps
				}
			}
			if accepts != yes {
				rest = append(rest, l)
			}
			if accepts != no {
				entering = append(entering, w.catch(l, accepts))
				what = what.or(l.failure)
			}
		}
		out = rest
		w.now = w.join(base, append(entering, flow{env: base.push()})...)
		w.handler(h, what, result)
		ended = append(ended, w.now)
	}
	w.out = append(w.out, out...)
	w.now = w.join(base, ended...)
}

// catch is the flow of a failure after it was caught.
func (w *walker) catch(l leaving, accepts verdict) flow {
	f := flow{slices.Clone(l.flow.paths), l.flow.env}
	for i := range f.paths {
		w.recordOn(&f.paths[i], caught{l.exit})
		f.paths[i].unknown = f.paths[i].unknown || accepts == perhaps
	}
	return f
}

func (w *walker) handler(h syntax.Node, what failure, result *slot) {
	outer := w.handling
	w.handling = &what
	w.in("handler", h, true, func() {
		v := w.keep(&graph.Value{Span: w.span(h), Kind: "exception"})
		w.about[v] = about{failure: &what}
		if t := h.One(syntax.PartTarget); t.Valid() {
			w.bind(t, v)
		}
		if t := h.One(syntax.PartTest); t.Valid() {
			w.eval(t)
		}
		w.set(result, w.eval(h.One(syntax.PartBody)))
	})
	w.handling = outer
}

func (f failure) or(g failure) failure {
	if len(f.types) == 0 && !f.unknown && !f.assertion {
		return g
	}
	return failure{append(slices.Clone(f.types), g.types...), f.assertion && g.assertion, f.unknown || g.unknown || f.assertion != g.assertion}
}

// accepts says whether a handler that names these types takes a failure.
func (w *walker) accepts(types []syntax.Node, f failure) verdict {
	if len(types) == 0 {
		return yes
	}
	best := no
	for _, t := range types {
		best = max(best, w.acceptsType(w.Identity(t), f))
	}
	return best
}

func (w *walker) acceptsType(handler resolve.Identity, f failure) verdict {
	tree := w.rules.FailureTypes
	name := handler.FullName()
	if name != "" && name == tree.Root {
		return yes
	}
	if handler.Outcome == resolve.Unknown || f.unknown {
		return perhaps
	}
	if f.assertion {
		if tree.Assertion == "" {
			return perhaps
		}
		return w.below(tree.Assertion, name)
	}
	least, most := yes, no
	for _, t := range f.types {
		v := w.isKind(t, handler)
		least, most = min(least, v), max(most, v)
	}
	if least == most {
		return least
	}
	return perhaps
}

// below says whether a failure type of the language is the other one or
// something under it. A name that the rules do not list may be either.
func (w *walker) below(name, above string) verdict {
	parents := w.rules.FailureTypes.Parents
	for at, ok := name, true; ok; at, ok = parents[at] {
		if at == above {
			return yes
		}
	}
	if _, known := parents[above]; !known {
		return perhaps
	}
	return no
}

// isKind says whether an instance of one type is an instance of another.
func (w *walker) isKind(t, of resolve.Identity) verdict {
	switch t.Outcome {
	case resolve.External:
		if of.Outcome == resolve.Definite {
			return no
		}
		if _, listed := w.rules.FailureTypes.Parents[t.FullName()]; !listed && t.FullName() != of.FullName() {
			return perhaps
		}
		return w.below(t.FullName(), of.FullName())
	case resolve.Definite:
		classes, outside := w.Lineage(t.Decl)
		if of.Outcome == resolve.Definite {
			if slices.Contains(classes, of.Decl) {
				return yes
			}
			for _, b := range outside {
				if b.Outcome == resolve.Unknown {
					return perhaps
				}
			}
			return no
		}
		best := no
		for _, b := range outside {
			best = max(best, w.isKind(b.Identity, of))
		}
		return best
	}
	return perhaps
}

// resource opens its items in order, runs the body, and closes them on every
// way out. An item without a meaning may also absorb a failure.
func (w *walker) resource(n syntax.Node, items []syntax.Node) *graph.Value {
	if len(items) == 0 {
		return w.eval(n.One(syntax.PartBody))
	}
	base, result := w.fork(), w.temporary()
	rest := func() { w.set(result, w.resource(n, items[1:])) }
	if around := w.opens(items[0]); around != nil {
		around(rest)
		return w.now.env.get(result)
	}
	v := w.run(items[0])
	out := w.watch(n, rest)
	absorbed := []flow{w.now}
	if v != nil && v.Origin != nil && v.Origin.Unknown {
		for _, l := range out {
			if l.thrown() {
				absorbed = append(absorbed, w.catch(l, perhaps))
			}
		}
	}
	w.out = append(w.out, out...)
	w.now = w.join(base, absorbed...)
	return w.now.env.get(result)
}
