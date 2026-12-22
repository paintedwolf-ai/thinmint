package lower

import (
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// call is a call whose callee and arguments were evaluated.
type call struct {
	at        syntax.Node
	callee    *graph.Value
	receiver  *graph.Value
	arguments []argument
}

func (c call) values() []*graph.Value {
	var out []*graph.Value
	for _, a := range c.arguments {
		if a.value != nil {
			out = append(out, a.value)
		}
	}
	return out
}

// call reads a call by its row, then by the function of the project it runs.
// Without either it is an operation that thinmint does not know.
func (w *walker) call(n syntax.Node) *graph.Value {
	if e, ok := w.Read(w.instance, n); ok {
		return w.steps(n, e, map[syntax.Node]*graph.Value{})
	}
	return w.perform(w.prepare(n))
}

// instance says what a node holds an instance of in this activation.
func (w *walker) instance(n syntax.Node) (resolve.Identity, bool) {
	if n.Kind() == syntax.Name {
		if b := w.Identity(n).Binding; b != (resolve.Binding{}) {
			if id := w.about[w.now.env.get(w.slotOf(b))].instance; id != nil {
				return *id, true
			}
		}
	}
	return resolve.Identity{}, false
}

// memberIdentity resolves a member through what the object holds here.
func (w *walker) memberIdentity(n syntax.Node, object *graph.Value) resolve.Identity {
	if id := w.about[object].instance; id != nil {
		return w.Member(*id, n)
	}
	return w.Identity(n)
}

func (w *walker) prepare(n syntax.Node) call {
	c := call{at: n}
	if callee := n.One(syntax.PartCallee); callee.Valid() {
		c.callee = w.eval(callee)
		if c.callee != nil && callee.Kind() == syntax.Member && len(c.callee.Args) > 0 {
			c.receiver = c.callee.Args[0]
		}
	}
	if c.callee != nil {
		w.skipsNull(n, c.callee)
	}
	for _, a := range n.All(syntax.PartArguments) {
		c.arguments = append(c.arguments, argument{a.Label(), a.Attr(syntax.AttrSpread) != "", w.eval(a)})
	}
	b := n.One(syntax.PartBlock)
	switch {
	case !b.Valid():
	case b.Kind() == syntax.Lambda:
		c.arguments = append(c.arguments, argument{value: w.eval(b)})
	default:
		w.unread(b, "a block that nothing describes")
	}
	return c
}

// prepared evaluates the parts of a deferred call now and makes the call later.
func (w *walker) prepared(n syntax.Node) func() {
	if e, ok := w.Read(w.instance, n); ok {
		values := map[syntax.Node]*graph.Value{}
		for _, s := range e.Steps {
			w.valueOf(values, s.Subject.Node)
			for _, o := range s.Operands {
				w.valueOf(values, o.Node)
			}
		}
		return func() { w.steps(n, e, values) }
	}
	c := w.prepare(n)
	return func() { w.perform(c) }
}

func (w *walker) perform(c call) *graph.Value {
	known := w.about[c.callee]
	if callee := c.at.One(syntax.PartCallee); known.runs == nil && !known.class.Valid() && callee.Valid() {
		if fns, complete := w.Functions(callee); complete && len(fns) == 1 {
			known.runs = &closure{node: fns[0], up: w.frameAround(fns[0]), self: c.receiver}
		}
	}
	switch {
	case known.runs != nil:
		return w.apply(c, known.runs)
	case known.class.Valid():
		return w.construct(c, known.class)
	}
	if id := w.Identity(c.at.One(syntax.PartCallee)); w.isFailureType(id) {
		v := w.operation(c)
		v.Origin.Total = true
		w.about[v] = about{failure: &failure{types: []resolve.Identity{id}}}
		return v
	}
	return w.unresolved(c, "unresolved call")
}

// isFailureType says that an identity is a type that the language declares for
// failures. Making one does nothing else.
func (w *walker) isFailureType(id resolve.Identity) bool {
	name := id.FullName()
	_, ok := w.rules.FailureTypes.Parents[name]
	return name != "" && (ok || name == w.rules.FailureTypes.Root)
}

// apply uses the summary of a function where it says all that the test can
// notice, and enters the function otherwise.
func (w *walker) apply(c call, fn *closure) *graph.Value {
	s := w.summary(fn.node)
	if s.generates || fn.node.Has(syntax.IsAsync) && w.rules.CallAsync == language.Deferred {
		return w.postponed(c, fn)
	}
	written := functionAround(fn.node.Parent()).Valid() // it can see variables of the test
	if s.acts == yes || written || s.callsBack && slices.ContainsFunc(append(c.values(), c.receiver), w.active) {
		return w.enter(c, fn)
	}
	fn.called = true
	if s.acts == perhaps {
		v := w.unresolved(c, "a call that is not fully resolved")
		describe(v.Origin, fn.node, s)
		return v
	}
	v := w.operation(c)
	describe(v.Origin, fn.node, s)
	for _, b := range s.writes {
		w.lose(w.slotOf(b), v)
	}
	if !s.total {
		w.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, c.at, nil)
	}
	return v
}

// active says that a value can act for the test when code receives it: a
// function, or a value that the framework supplies.
func (w *walker) active(v *graph.Value) bool {
	return v != nil && (v.TestingHandle || w.about[v].runs != nil || w.about[v].instance != nil)
}

// postponed is a call whose body runs only when its value is used.
func (w *walker) postponed(c call, fn *closure) *graph.Value {
	v := w.operation(c)
	fn.called = true
	w.about[v] = about{later: func() *graph.Value { return w.enter(c, fn) }}
	return v
}

func (w *walker) await(n syntax.Node) *graph.Value {
	v := w.eval(n.One(syntax.PartValue))
	if v == nil {
		return nil
	}
	v.Awaited = true
	if later := w.about[v].later; later != nil {
		return later()
	}
	return v
}

func (w *walker) construct(c call, class syntax.Node) *graph.Value {
	v := w.operation(c)
	v.AlwaysTruthy = true
	id := resolve.Identity{Outcome: resolve.Definite, Decl: class}
	w.about[v] = about{instance: &id, failure: &failure{types: []resolve.Identity{id}}}
	made := w.Named(id, w.rules.Construct.Constructor)
	if made.Outcome == resolve.Definite && made.Decl.Kind() == syntax.Function {
		w.apply(c, &closure{node: made.Decl, up: w.globals, self: v})
	}
	return v
}

// operation records a call and its result.
func (w *walker) operation(c call) *graph.Value {
	op := &graph.Operation{Span: w.span(c.at), Name: nameOf(c.at), Arguments: c.values(), Discarded: c.at.Parent().Valid() && c.at.Parent().Kind() == syntax.Block}
	w.test.Operations = append(w.test.Operations, op)
	w.region.Operations = append(w.region.Operations, op)
	v := w.derived(c.at, "call", c.values()...)
	v.Name, v.Origin, v.Receiver = op.Name, op, c.receiver
	if c.receiver != nil {
		v.Deps = append(v.Deps, c.receiver)
	}
	op.Results = []*graph.Value{v}
	w.record(op)
	return v
}

func nameOf(call syntax.Node) string {
	callee := call.One(syntax.PartCallee)
	switch {
	case !callee.Valid():
		return ""
	case callee.Kind() == syntax.Member:
		return callee.One(syntax.PartName).Name()
	}
	return callee.Name()
}

// describe names the function an operation ran and what is known of it.
func describe(op *graph.Operation, fn syntax.Node, s *summary) {
	op.Target = fn.Tree().Path() + ":" + strconv.Itoa(fn.Span().Start) + ":" + fn.Name()
	op.Total, op.Pure = s.total, s.acts == no && len(s.writes) == 0
}

// spawn runs its body beside the test. Nothing yet says whether the test waits.
func (w *walker) spawn(n syntax.Node) *graph.Value {
	start := flow{slices.Clone(w.now.paths), w.fork().push()}
	outer := w.watcher
	w.watched = 0
	w.exits(func() {
		r := w.in("detached", n, true, func() { w.eval(n.One(syntax.PartBody)) })
		r.SettledUnknown = true
	})
	version := w.version
	w.watcher = outer
	w.version = version
	if !w.now.live() {
		w.now = start
	}
	return w.made(n, "task")
}

// yield hands a value to the code that runs this function.
func (w *walker) yield(n syntax.Node) *graph.Value {
	return w.derived(n, "sent", w.eval(n.One(syntax.PartValue)))
}
