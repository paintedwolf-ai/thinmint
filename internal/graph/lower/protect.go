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
	if w.about[v].later != nil {
		// The name gets what the function hands over, and not the object that waits.
		given := w.derived(items[0], "opened", v)
		given.Unknown = true
		binder{w}.bindTo(items[0], given)
	}
	if made := (stage{&w.state}).among(v, map[*graph.Value]bool{}); len(made) > 0 {
		if one := w.about[v].double; one != nil {
			binder{w}.bindTo(items[0], one.value)
		}
		w.around(n, made, func() {
			for _, d := range made {
				if w.about[v].double == nil {
					stage{&w.state}.doubted(d, v) // which one it is depends on the path
				}
			}
			rest()
		})
		return w.now.env.get(result)
	}
	out := w.watch(n, rest)
	normal := w.now
	if v != nil && v.Origin != nil && v.Origin.Unknown {
		normal = normal.doubtful().doubted()
	}
	absorbed := []flow{normal}
	if v != nil && v.Origin != nil && v.Origin.Unknown {
		for _, l := range out {
			if l.thrown() {
				absorbed = append(absorbed, w.catch(l, yes).doubtful().doubted())
			}
		}
	}
	w.out = append(w.out, out...)
	w.now = w.join(base, absorbed...)
	return w.now.env.get(result)
}
