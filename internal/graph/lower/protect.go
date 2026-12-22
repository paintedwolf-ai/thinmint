package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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
