package lower

import (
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
}

// closure is a function with the activation whose variables it sees.
type closure struct {
	node            syntax.Node
	up              *frame
	self            *graph.Value
	called, escaped bool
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

func (w *walker) owner(b resolve.Binding) *frame { return w.activation(functionAround(b.Scope)) }

func (w *walker) frameAround(declaration syntax.Node) *frame {
	return w.activation(functionAround(declaration.Parent()))
}

// activation finds the frame of a function among those the current code sees.
func (w *walker) activation(function syntax.Node) *frame {
	for f := w.frame; f != nil && function.Valid(); f = f.up {
		if f.function == function {
			return f
		}
	}
	return w.globals
}

// activate runs the body of a function. Its returns end here, after what it
// deferred.
func (w *walker) activate(f *frame, body func() *graph.Value) *graph.Value {
	base, result := w.fork(), w.temporary()
	outer := w.place
	w.place = place{frame: f}
	f.target = &target{node: f.function, frame: f}
	if w.ends == nil {
		w.ends = f.target
	}
	run := func() {
		if v := body(); v != nil {
			w.set(result, v)
		}
	}
	left := w.exits(func() {
		if !w.summary(f.function).defers {
			run()
			return
		}
		out := w.watch(f.function, run)
		w.cleanup(base, out, func() { w.runDeferred(f) })
	})
	w.place = outer
	for i := range left {
		if l := &left[i]; l.to == f.target {
			l.flow.env = l.flow.env.push()
			w.put(l.flow.env, result, l.value)
		}
	}
	w.take(base, left, func(l *leaving) bool { return l.to == f.target })
	return w.now.env.get(result)
}

// bodyOf runs the code of a function and returns the value it ends with, if
// the language makes that the result.
func (w *walker) bodyOf(fn syntax.Node) *graph.Value {
	body := fn.One(syntax.PartBody)
	if !body.Valid() {
		return nil
	}
	v := w.eval(body)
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
func (w *walker) enter(c call, fn *closure) *graph.Value {
	f := &frame{function: fn.node, up: fn.up, caller: w.frame, self: fn.self, site: w.frame.site, depth: w.frame.depth + 1}
	if f.site == nil {
		at := w.span(c.at)
		f.site = &at
	}
	if reason := w.refuses(f); reason != "" {
		return w.unresolved(c, reason)
	}
	fn.called = true
	w.frames++
	var v *graph.Value
	w.in("helper", c.at, false, func() {
		v = w.activate(f, func() *graph.Value {
			w.pass(fn, c.arguments)
			return w.bodyOf(fn.node)
		})
	})
	return v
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
	c := &closure{node: n, up: w.frame}
	if !n.Has(syntax.IsOwnSelf) {
		c.self = w.frame.self
	}
	w.about[v] = about{runs: c}
	w.closures = append(w.closures, c)
	return v
}

// nested is a function declared inside another one.
func (w *walker) nested(n syntax.Node) *graph.Value {
	v := w.lambda(n)
	w.about[v].runs.self = nil
	w.bindName(n, v)
	return v
}

// uncalled reads the functions that the test makes and nothing can run.
func (w *walker) uncalled() {
	end := w.now
	for i := 0; i < len(w.closures); i++ {
		c := w.closures[i]
		if c.called || c.escaped {
			continue
		}
		w.now = flow{env: end.env.push()}
		w.exits(func() {
			w.in("uninvoked", c.node, true, func() {
				f := &frame{function: c.node, up: c.up, caller: w.globals, self: c.self}
				w.activate(f, func() *graph.Value {
					w.pass(c, nil)
					return w.bodyOf(c.node)
				})
			})
		})
	}
	w.now = end
}
