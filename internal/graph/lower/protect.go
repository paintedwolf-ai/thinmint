package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// try runs a body, sends what it throws to the handlers, and runs the cleanup
// on every way out of both.
func (w *walker) try(n syntax.Node) *graph.Value {
	t := &trying{w, w.fork(), w.temporary()}
	protected := func() {
		out := w.watch(n, func() {
			w.in("body", n, false, func() { t.give(n.One(syntax.PartBody)) })
		})
		if o := n.One(syntax.PartOtherwise); o.Valid() {
			t.give(o)
		}
		t.handle(out, n.All(syntax.PartHandlers))
	}
	finally := n.One(syntax.PartFinally)
	if !finally.Valid() {
		protected()
		return w.now.env.get(t.result)
	}
	out := w.watch(n, protected)
	w.cleanup(t.base, out, func() {
		w.in("cleanup", finally, false, func() { w.eval(finally) })
	})
	return w.now.env.get(t.result)
}

// trying is the reading of one try.
type trying struct {
	*walker
	base   *env
	result *slot
}

func (t *trying) give(body syntax.Node) { t.set(t.result, t.eval(body)) }

// handle gives each failure to the first handler that accepts it. One that may
// or may not be accepted goes on both ways.
func (t *trying) handle(out []leaving, handlers []syntax.Node) {
	ended := []flow{t.now}
	for _, h := range handlers {
		var entering []flow
		var what failure
		var rest []leaving
		open, certain := false, false
		for _, l := range out {
			accepts := no
			if l.thrown() {
				accepts = t.accepts(h.All(syntax.PartTypes), l.failure)
				if accepts == yes && (h.One(syntax.PartTest).Valid() || !leftOut(h)) {
					accepts = perhaps
				}
			}
			open, certain = open || l.opens(accepts), certain || accepts == perhaps && l.exit.Certain
			if accepts != yes {
				rest = append(rest, l.unless(accepts))
			}
			if accepts != no {
				entering = append(entering, t.swallow(l, accepts))
				what = what.or(l.failure)
			}
		}
		out = rest
		t.now = t.join(t.base, append(entering, flow{env: t.base.push()})...)
		if open {
			t.mayNotTake(h, !certain)
		}
		t.handler(h, what)
		ended = append(ended, t.now)
	}
	t.out = append(t.out, out...)
	t.now = t.join(t.base, ended...)
}

func (t *trying) handler(h syntax.Node, what failure) {
	t.handling = append(t.handling, &what)
	t.in("handler", h, true, func() {
		v := t.keep(&graph.Value{Span: t.span(h), Kind: "exception"})
		t.about[v] = about{failure: &what}
		if name := h.One(syntax.PartTarget); name.Valid() {
			t.bind(name, v)
		}
		t.eval(h.One(syntax.PartTest))
		t.give(h.One(syntax.PartBody))
	})
	t.handling = t.handling[:len(t.handling)-1]
}
