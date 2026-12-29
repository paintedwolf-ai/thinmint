package lower

import (
	"reflect"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// call is a call whose callee and arguments were evaluated.
type call struct {
	*walker
	at        syntax.Node
	callee    *graph.Value
	receiver  *graph.Value
	arguments []argument
	from      *slot      // where the callee was read
	source    supplyKind // authority of the read before the arguments ran
}

// givesHandle reports whether the call passes the test handle directly as its
// receiver or an argument.
func (c call) givesHandle() bool {
	return (c.receiver != nil && c.receiver.TestingHandle) ||
		slices.ContainsFunc(c.values(), func(x *graph.Value) bool { return x != nil && x.TestingHandle })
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
	live := w.now.live()
	defer func() { callGapFollowed(w, n, live) }()
	if self := w.frame.self; self != nil && namesBase(w.rules, n) {
		v := w.derived(n, "id", self)
		v.Unknown, v.Truth = true, truthWhen(convertsTruth(w.rules.ValueFalsy), graph.CurrentTruth)
		w.about[v] = about{above: self}
		return v
	}
	if e, ok := w.asRow(n); ok && !unnamed(e, n) {
		return w.reading().steps(n, e)
	}
	if e, ok := w.asMatcher(n); ok {
		return w.reading().matcher(n, e)
	}
	if n.Attr(syntax.AttrForm) == "macro" && !w.directMacro(n) {
		return w.unexpanded(n)
	}
	return w.prepare(n).perform()
}

// asRow gives the meaning that the tables have for a call.
func (w *state) asRow(n syntax.Node) (checks.Expression, bool) {
	e, ok := w.Read(w.runners, w.holds, n)
	return w.judged(e), ok
}

// asMatcher reads a value that an equality asks.
func (w *state) asMatcher(n syntax.Node) (checks.Expression, bool) {
	e, ok := w.Matcher(w.runners, w.holds, n)
	return w.judged(e), ok && len(e.Steps)+len(e.Gaps) > 0
}

// holds says what a variable has in this activation.
func (w *state) holds(n syntax.Node) (checks.Held, bool) {
	if n.Kind() == syntax.Call {
		return checks.Held{}, mayDiffer(w, n)
	}
	if n.Kind() != syntax.Name && n.Kind() != syntax.Member {
		return checks.Held{}, false
	}
	b := w.Identity(n).Binding
	if b == (resolve.Binding{}) || n.Kind() == syntax.Member && len(w.standing.in[w.slotOf(b)]) == 0 {
		return checks.Held{}, false
	}
	v := w.now.env.get(w.slotOf(b))
	known := w.about[v]
	held := checks.Held{Chain: known.chain, From: known.from, PerTest: known.perTest}
	typed := known.instance != nil
	if typed {
		held.Identity = *known.instance
	} else if id, ok := w.ofLanguage(v); ok && !started(known.chain) {
		held.Identity, typed = id, true
	}
	return held, typed || started(known.chain) || known.from.Valid()
}

// started says that a value continues a chain.
func started(c checks.Chain) bool { return !reflect.ValueOf(c).IsZero() }

// memberIdentity resolves a member through what the object holds here.
// The bool reports whether a declaration may be used. A saved name can
// still resolve to the original namespace after the value has changed.
func (w *state) memberIdentity(n syntax.Node, object, given *graph.Value) (resolve.Identity, bool) {
	held := w.about[object]
	var member resolve.Identity
	if held.instance != nil {
		member = w.Member(*held.instance, n)
		if member.Outcome == resolve.Definite && member.Decl.Kind() == syntax.Function {
			return member, true
		}
	}
	source := w.memberSource(n, object, given)
	if held.instance != nil && source != opaqueSupply {
		return member, true
	}
	if source != noSupply {
		return resolve.Identity{}, false
	}
	return w.Identity(n), true
}

// A supplied receiver needs positive agreement before its written name
// can identify a member. Apply that rule even if the member was read earlier.
func (w *state) memberSource(n syntax.Node, object, given *graph.Value) supplyKind {
	if n.Kind() != syntax.Member || object == nil {
		return noSupply
	}
	source := w.supplyOf(given)
	base := n.One(syntax.PartObject)
	if !base.Valid() || source == opaqueSupply {
		return source
	}
	id, owner := w.Identity(base), w.about[object].owner
	if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Module && id.Decl.Kind() != syntax.Class {
		return source
	}
	if owner == nil || owner.Outcome != resolve.Definite || owner.Decl != id.Decl {
		return opaqueSupply
	}
	return noSupply
}

// A value taken from a substituted object can be saved past restoration.
// Attribute the substitution to the selection, not the stored object.
func (w *state) selection(n syntax.Node, object, given, held *graph.Value, selected resolve.Identity) *graph.Value {
	// An actual callable already supplies its own authority. Keep its
	// identity for configuration, invocation and verification.
	known := w.about[held]
	if known.runs != nil || known.class().Valid() || known.answers || w.standing.loose[held] || len(w.standing.selected[held]) != 0 {
		return held
	}
	if n.Kind() == syntax.Entry && w.rules.MemberKeys == language.Yes {
		if !otherEntry(w.Identity(n.One(syntax.PartValue)), selected) {
			return held
		}
	} else {
		switch w.memberSource(n, object, given) {
		case noSupply:
			return held
		case bindingSupply:
			w.standing.recordSupply(held, bindingSupply, nil)
			return held
		}
	}
	v := w.derived(n, "member", object, held)
	w.represent(v, held)
	w.standing.supply(v, nil)
	return v
}

func otherEntry(id, selected resolve.Identity) bool {
	return id.Outcome == resolve.Definite && (id.Decl.Kind() == syntax.Function || id.Decl.Kind() == syntax.Class) &&
		(selected.Outcome != resolve.Definite || selected.Decl != id.Decl)
}

func (c call) lexicalCallee() syntax.Node {
	if c.callee != nil && (c.callee.Unknown || c.source != noSupply) {
		return syntax.Node{}
	}
	return c.at.One(syntax.PartCallee)
}

func (w *walker) prepare(n syntax.Node) call {
	c := call{walker: w, at: n}
	if callee := n.One(syntax.PartCallee); callee.Valid() {
		w.readFrom = nil
		c.callee, c.from = w.eval(callee), w.readFrom
		if c.callee != nil && callee.Kind() == syntax.Name {
			if b := w.Identity(callee).Binding; b != (resolve.Binding{}) {
				c.from = w.slotOf(b)
			}
		}
		c.source = w.supplyOf(c.callee)
		if c.callee != nil && callee.Kind() == syntax.Member && len(c.callee.Args) > 0 {
			c.receiver = w.itself(c.callee.Args[0])
		}
	}
	if c.callee != nil {
		operators{w}.skipsNull(n, c.callee)
	}
	for _, a := range n.All(syntax.PartArguments) {
		c.arguments = append(c.arguments, supplied(a, w.value(a)))
	}
	return c
}

// prepared evaluates the parts of a deferred call now and makes the call later.
func (w *walker) prepared(n syntax.Node) func() {
	if e, ok := w.asRow(n); ok && !unnamed(e, n) {
		r := w.reading()
		var gap *call
		if len(e.Steps) == 0 && len(e.Gaps) != 0 {
			c := w.prepare(n)
			gap = &c
		}
		for i, s := range e.Steps {
			if i > 0 && s.Row.OpenCompletion {
				// The previous link has already evaluated its inputs.
				r.values[e.Steps[i-1].At] = nil
			}
			if s.Row.OpenCompletion {
				r.prepareCallback(s)
				continue
			}
			r.valueOf(s.Subject.Node)
			for _, o := range s.Operands {
				r.valueOf(o.Node)
			}
		}
		return func() {
			live := w.now.live()
			defer func() { callGapFollowed(w, n, live) }()
			if gap != nil {
				r.brokenChain(*gap, e)
				return
			}
			r.steps(n, e)
		}
	}
	c := w.prepare(n)
	return func() { c.perform() }
}

func (c call) perform() *graph.Value {
	live := c.now.live()
	defer func() { callGapFollowed(c.walker, c.at, live) }()
	if v, ok := c.answering(); ok {
		return v
	}
	known := c.about[c.callee]
	callee := c.lexicalCallee()
	if known.runs == nil && !known.class().Valid() && callee.Valid() {
		if fns, complete, _ := c.Functions(callee); complete && len(fns) == 1 && !c.replacedByAnnotation(fns[0]) {
			known.runs = &closure{node: fns[0], up: c.frameAround(fns[0]), self: c.receiver}
		}
	}
	switch {
	case known.runs != nil && c.replaced && !functionAround(known.runs.node.Parent()).Valid():
		return c.unresolved("a double may answer this call")
	case known.runs != nil:
		fn := c.bindReceiver(c.at.One(syntax.PartCallee), known.runs)
		if fn == nil {
			return c.unresolved("the explicit receiver of a method expression is unknown")
		}
		from := len(c.test.Operations)
		v := c.apply(fn)
		c.mayBeReplaced(c.test.Operations[from:])
		return v
	case known.class().Valid():
		return c.construct(known.class())
	}
	if callee.Valid() {
		id := c.Identity(callee)
		if c.isFailureType(id) {
			v, made := c.operation(), c.makes(id, c.at.All(syntax.PartArguments))
			v.Origin.Total = true
			c.about[v] = about{failure: &made}
			return v
		}
		if c.isPredeclaredConversion(id) {
			return c.derived(c.at, "conversion", c.arguments[0].value)
		}
	}
	if c.registers() {
		return nil
	}
	v := c.unresolved("unresolved call")
	if c.source != noSupply {
		c.standing.supply(v, nil)
	}
	return v
}

// isPredeclaredConversion reports whether a call expression is a single-argument
// conversion to an implicitly imported built-in type in a language without
// callable or keyword construction (such as Go's bool(false) or uint(1)).
func (c call) isPredeclaredConversion(id resolve.Identity) bool {
	if len(c.arguments) != 1 || c.arguments[0].spread || c.arguments[0].label() != "" || c.arguments[0].value == nil {
		return false
	}
	if len(c.at.All(syntax.PartTypeArguments)) != 0 {
		return false
	}
	if !slices.Equal(c.rules.Construct.By, []language.Choice{language.Literal}) {
		return false
	}
	return id.Outcome == resolve.External &&
		len(id.Assumed) == 0 &&
		len(id.Members) == 1 &&
		slices.Contains(c.rules.ImportImplicit.Modules, id.Module) &&
		c.isTypeIdentity(id)
}

// bindReceiver puts a method value and a method expression in the same
// calling convention before binding parameters or applying a summary.
func (c *call) bindReceiver(callee syntax.Node, fn *closure) *closure {
	if !callee.Valid() {
		return fn
	}
	if !fn.node.One(syntax.PartReceiver).Valid() {
		// Decorators can change how a method binds its first parameter.
		if fn.self == nil || len(fn.node.All(syntax.PartAnnotations)) != 0 || !c.takesSelf(c.rules, fn.node) {
			return fn
		}
	}
	if callee.Kind() == syntax.Name {
		c.receiver = fn.self
		if c.receiver == nil && slices.ContainsFunc(c.summary(fn.node).changes, func(x changing) bool { return x.of == itself }) {
			c.unknown(unknown{reason: "the receiver of a method that can write", at: c.at, extent: graph.DeclarationExtent})
		}
	}
	if fn.self != nil && c.about[fn.self].address != nil {
		c.receiver = c.pointee(fn.self)
	}
	if c.receiver == nil || c.receiver.Kind != "type" {
		return fn
	}
	receiver := c.takeReceiver(fn.node)
	if receiver == nil {
		return nil
	}
	// A stored expression can be called again with a different receiver.
	bound := *fn
	c.receiver = c.pointee(receiver)
	bound.self = c.receiver
	return &bound
}

// apply uses the summary of a function where it says all that the test can
// notice, and enters the function otherwise.
func (c call) apply(fn *closure) *graph.Value {
	s := c.summary(fn.node)
	if s.generates || fn.node.Has(syntax.IsAsync) && c.rules.CallAsync == language.Deferred {
		return c.postpone(fn, s)
	}
	if fn.node.Has(syntax.IsAsync) && c.rules.CallAsync == language.Eager {
		return c.eager(fn, s)
	}
	written := functionAround(fn.node.Parent()).Valid() // it can see variables of the test
	inTest, _ := c.TestCode(fn.node)
	enter := written || s.acts == yes || s.recovery == localRecovery || inTest && (s.deep || s.throws || s.mayCheck)
	if enter || s.acts == no && c.needsMembers(s) || (s.callsBack || len(s.changes) > 0) && c.runsWhatItGets(s, inTest) {
		// What fails in a block that expects a failure is asked of each call.
		if reason, _ := c.refuses(c.frameOf(fn)); inTest && (fn.node == c.at || !answersFor(c.region)) || reason != "" {
			return c.enter(fn)
		}
		return c.through(fn, s, c.operationSite())
	}
	if inTest && len(c.standing.begun) > 0 {
		return c.through(fn, s, c.operationSite()) // a helper may call what a double stands for
	}
	fn.called = true
	if s.acts == perhaps && !inTest {
		// What production code leaves open is about the call, not the test.
		v := c.operation()
		c.describe(v.Origin, fn.node, s)
		v.Origin.Unknown = true
		given := append(c.values(), c.receiver)
		c.mayRunIn(fn.up, s.changes, given, v.Origin) // before what it holds is lost
		if s.hides {
			c.reachable(v, given)
		} else {
			// The calls that are not resolved got no more than what is listed.
			spread{&c.state}.handoff(v, nil).elsewhere()
			for _, x := range given {
				spread{&c.state}.handoff(v, nil).escape(x)
			}
		}
		c.leaves(v, fn.node, s, s.hides)
		gapReason, hasGap := takeUnfollowedCallGap(c.walker, c.at)
		open := hasGap || c.givesHandle()
		if open || s.mayCheck {
			reason := gapReason
			if !open {
				reason = sharedAssertion
			} else if reason == "" {
				reason = "a call that is not fully resolved"
			}
			certainExit := s.never && !c.replaced
			// A total guard settles only its own exit, not a replacement or a separate gap.
			mayExit := !certainExit && (open || c.replaced || !s.total)
			c.unknown(unknown{reason: reason, at: c.at, extent: graph.DeclarationExtent, call: v.Origin, reach: given, mayCheck: true, mayExit: mayExit})
			if certainExit {
				c.gaveUp(s)
			}
		} else {
			c.gaveUp(s)
		}
		return v
	}
	if s.acts == perhaps {
		v := c.unresolved("a call that is not fully resolved")
		c.leaves(v, fn.node, s, true)
		c.describe(v.Origin, fn.node, s)
		return v
	}
	v := c.operation()
	c.describe(v.Origin, fn.node, s)
	v.Origin.HiddenCalls = inTest && s.calls && c.live()
	if len(c.standing.begun) > 0 {
		v.Origin.Total, v.Origin.Pure = false, false // it may call a double
	}
	c.returns(v, fn, s)
	c.leaves(v, fn.node, s, false)
	if !s.total {
		c.gaveUp(s)
	}
	return v
}

// A summary tells which object may change, but not which field holds a
// caller's collection. Follow the actual stores and writes in that case.
func (c call) needsMembers(s *summary) bool {
	if s.stores && slices.ContainsFunc(c.arguments, func(a argument) bool { return c.sharedInput(a.value, a.spread) }) {
		return true
	}
	if c.receiver == nil || !slices.ContainsFunc(s.changes, func(m changing) bool { return m.of == itself }) {
		return false
	}
	// Renewed literals hold their fields in slots.
	if c.about[c.receiver].storage != noStorage {
		for _, slot := range c.byObject[c.receiver] {
			if v := c.now.env.kept(slot); v != nil && c.sharedInput(v, false) {
				return true
			}
		}
	}
	for _, v := range c.receiver.Args {
		if v != nil && v.Kind == pairKind && len(v.Args) == 1 {
			v = v.Args[0]
		}
		if c.sharedInput(v, false) {
			return true
		}
	}
	return false
}

// A temporary container can still hold a caller's mutable collection.
func (c call) sharedInput(v *graph.Value, expanded bool) bool {
	if c.referenceCollection(v) == no {
		return false
	}
	shared := func(x *graph.Value) bool {
		return c.referenceCollection(x) != no && x.Name != "tuple" && c.directHolder(c.now.env, x).slot != nil
	}
	return !expanded && shared(v) || slices.ContainsFunc((spread{&c.state}).inside([]*graph.Value{v}), shared)
}

// leaves loses what a function that was not entered writes: variables around it,
// and what is in the values that it can reach. lost says that what the call was
// given is lost already.
func (c call) leaves(by *graph.Value, fn syntax.Node, s *summary, lost bool) {
	// A nested write can also mark the root binding as written. Follow
	// its members before losing the link to the caller's object.
	w := spread{&c.state}
	for _, of := range s.changes {
		if of.of == aVariable && of.inside {
			w.mutation().loseInside(c.now.env.reachable(c.slotOf(*of.name)), by)
		}
	}
	c.loseWritten(s, by)
	w.done(s.changes, by, func(of changing) []*graph.Value {
		if of.of == aVariable && of.inside || of.of != aVariable && lost {
			return nil
		}
		if of.of == anArgument && slices.ContainsFunc(c.arguments, func(a argument) bool { return a.spread }) {
			indices, _ := argumentCandidates(fn, of.param, passedArgs(c.arguments), c.receiver != nil && c.takesSelf(c.rules, fn))
			var direct []*graph.Value
			for _, ai := range indices {
				a := c.arguments[ai]
				if a.value == nil {
					continue
				}
				if a.spread {
					w.mutation().loseInside(a.value, by)
				} else {
					direct = append(direct, a.value)
				}
			}
			return direct
		}
		values, _ := c.changedBy(of, fn, c.now.env.reachable)
		return values
	})
}

// changedBy gives the values that a change in a function is about, and whether
// each of them is certain to have changed if the change was made.
func (c call) changedBy(of changing, fn syntax.Node, read func(*slot) *graph.Value) (values []*graph.Value, sure bool) {
	switch of.of {
	case itself:
		return []*graph.Value{c.receiver}, !of.maybe
	case aVariable:
		return []*graph.Value{read(c.slotOf(*of.name))}, false
	}
	indices, known := argumentCandidates(fn, of.param, passedArgs(c.arguments), c.receiver != nil && c.takesSelf(c.rules, fn))
	if known {
		return []*graph.Value{c.arguments[indices[0]].value}, !of.maybe
	}
	out := make([]*graph.Value, 0, len(indices))
	for _, ai := range indices {
		if v := c.arguments[ai].value; v != nil {
			out = append(out, v)
		}
	}
	return out, false
}

// effects lists what a function writes that outlives the call.
func (c call) effects(fn syntax.Node, s *summary) []*graph.Effect {
	var out []*graph.Effect
	if slices.ContainsFunc(s.writes, func(b *resolve.Binding) bool { return !b.Scope.Valid() || b.Scope.Kind() != syntax.Class }) {
		out = append(out, &graph.Effect{Span: spanOf(fn)})
	}
	for _, of := range s.changes {
		values, sure := c.changedBy(of, fn, c.now.env.get)
		e := &graph.Effect{Span: spanOf(of.at)}
		if sure && len(values) == 1 && values[0] != nil {
			e.Subject = values[0]
		} else {
			e.Possible = values
		}
		if sure || len(values) > 0 {
			out = append(out, e)
		}
	}
	return out
}

// runsWhatItGets says that a function which calls or hands on what it is given
// has to be entered. Follow test callbacks through recovery boundaries even
// when the production summary leaves the outcome open.
func (c call) runsWhatItGets(s *summary, inTest bool) bool {
	if !inTest && s.acts == perhaps && s.recovery == noRecovery {
		return c.givesHandle()
	}
	return slices.ContainsFunc(append(c.values(), c.receiver), func(v *graph.Value) bool {
		return c.acts(v, inTest, map[*graph.Value]bool{nil: true})
	})
}

// mayRunIn leaves the test open where production code that was not entered was
// given code of the test that checks something, also inside another value. What
// the framework runs by itself, such as the other tests of a class, is not that.
func (w *walker) mayRunIn(up *frame, changes []changing, given []*graph.Value, op *graph.Operation) {
	seen := map[*graph.Value]bool{}
	var look func(v *graph.Value)
	look = func(v *graph.Value) {
		if v == nil || seen[v] || w.overBudget() {
			return
		}
		seen[v] = true
		if fn := w.about[v].runs; fn != nil && !w.production(fn.node) {
			fn.read = true
			w.mayRun(fn, op)
		}
		if id := w.about[v].instance; id != nil && id.Outcome == resolve.Definite {
			members := id.Decl.All(syntax.PartMembers)
			w.cost.Work += len(members)
			for _, m := range members {
				if m.Kind() == syntax.Function && !w.production(m) && !w.framework[m] {
					w.mayRun(&closure{node: m, up: w.globals, self: v}, op)
				}
			}
		}
		held := w.heldBy(v)
		w.cost.Work += len(held)
		for _, x := range held {
			look(x)
		}
	}
	for _, v := range given {
		look(v)
	}
	w.exposedBindings(up, changes, look)
}

// acts says that a value can act for the test when code receives it: a function
// or an object of a class of the test, a handle, a double, or what holds one of
// these. Code of the test is followed with any function and any object;
// production code is not entered for a no-op test callback.
func (c call) acts(v *graph.Value, inTest bool, seen map[*graph.Value]bool) bool {
	if seen[v] {
		return false
	}
	seen[v] = true
	ofTest := func(n syntax.Node) bool { return inTest || !c.production(n) }
	known := c.about[v]
	if v.TestingHandle {
		return true
	}
	if known.runs != nil && ofTest(known.runs.node) {
		if inTest {
			return true
		}
		s := c.summary(known.runs.node)
		return s.acts != no || s.throws || s.callsBack || s.defers
	}
	if of := known.instance; of != nil && (of.Decl.Valid() && !c.production(of.Decl) || !of.Decl.Valid() && (inTest || v.Double)) {
		return true
	}
	return slices.ContainsFunc(c.heldBy(v), func(x *graph.Value) bool { return c.acts(x, inTest, seen) })
}

// postpone reads a call whose body runs only when its value is used.
func (c call) postpone(fn *closure, s *summary) *graph.Value {
	inTest, _ := c.TestCode(fn.node)
	op := c.operationSite()
	// Keep the handle distinct from the result. The production operation
	// belongs to the first live await, after any intervening calls.
	through := !s.generates && !inTest
	var v *graph.Value
	if through {
		v = c.derived(c.at, "pending", op.Arguments...)
		v.Name, v.Receiver = op.Name, c.receiver
		if c.receiver != nil {
			c.addDeps(v, c.receiver)
		}
	} else {
		v = c.start(op)
	}
	reason := graph.HandleTruth
	if s.generates {
		reason = graph.ConstructedTruth
	}
	v.Truth = truthWhen(convertsTruth(c.rules.ValueFalsy), reason)
	fn.called = true
	p := &postponed{fn: fn, op: op, at: c.at, test: c.test}
	c.postponed = append(c.postponed, p)
	c.about[v] = deferredResult(func(syntax.Node) *graph.Value {
		if through && (p.ran || !c.live()) {
			out := c.derived(c.at, "await", v)
			out.Unknown = true
			if c.live() {
				c.unknown(unknown{reason: "a pending value awaited in several places", at: c.at, extent: graph.CallExtent, call: op, reach: []*graph.Value{v, out}, mayCheck: true, mayExit: true})
			}
			return out
		}
		p.ran = true
		if !through {
			return c.enter(fn)
		}
		out := c.through(fn, s, op)
		c.addDeps(out, v)
		return out
	})
	return v
}

func (w *walker) await(n syntax.Node) *graph.Value {
	v := w.eval(n.One(syntax.PartValue))
	if v == nil {
		return nil
	}
	if later := w.about[v].later; later != nil {
		return later.read(n)
	}
	return v
}

func (c call) construct(class syntax.Node) *graph.Value {
	v := c.operation()
	v.Truth = truthWhen(c.objectAlwaysTruthy(), graph.CurrentTruth)
	id := resolve.Identity{Outcome: resolve.Definite, Decl: class}
	c.about[v] = about{instance: &id, failure: &failure{types: []resolve.Identity{id}}}
	made := c.Named(id, c.rules.Construct.Constructor)
	if made.Outcome == resolve.Definite && made.Decl.Kind() == syntax.Function {
		c.apply(&closure{node: made.Decl, up: c.globals, self: v})
	}
	if v.AlwaysTruthy() && c.live() && c.at.Attr(syntax.AttrForm) == "construct" {
		v.Truth = graph.ConstructedTruth
	}
	return v
}

// operation records a call and its result.
func (c call) operation() *graph.Value {
	return c.start(c.operationSite())
}

func (c call) operationSite() *graph.Operation {
	op := &graph.Operation{Span: spanOf(c.at), Name: nameOf(c.at), Arguments: c.values(), Discarded: c.at.Parent().Valid() && c.at.Parent().Kind() == syntax.Block}
	for i, a := range c.arguments {
		label := a.label()
		if !a.spread && label == "" && a.value != nil {
			continue
		}
		if op.Roles == nil {
			op.Roles = &graph.ArgumentRoles{Labels: make([]string, len(c.arguments))}
		}
		// A spread leaves binding uncertain without erasing the other roles.
		op.Roles.Uncertain = op.Roles.Uncertain || a.spread || a.value == nil
		switch {
		case a.keyed:
			op.Roles.Labels[i] = "**"
		case a.spread:
			op.Roles.Labels[i] = "*"
		default:
			op.Roles.Labels[i] = label
		}
	}
	return op
}

func (c call) start(op *graph.Operation) *graph.Value {
	c.test.Operations = append(c.test.Operations, op)
	if c.live() {
		c.region.Operations = append(c.region.Operations, op)
	}
	v := c.derived(c.at, "call", c.values()...)
	v.Name, v.Origin, v.Receiver = op.Name, op, c.receiver
	if c.receiver != nil {
		v.MemberCall = !c.names(c.at.One(syntax.PartCallee).One(syntax.PartObject))
		if v.MemberCall || !c.replaced {
			c.addDeps(v, c.receiver)
		}
	}
	op.Results = []*graph.Value{v}
	c.record(op)
	return v
}

// names says that an expression is a module or a class, and not an object.
func (w *state) names(n syntax.Node) bool {
	of := w.Identity(n)
	return of.Outcome == resolve.External || of.Outcome == resolve.Definite && (of.Decl.Kind() == syntax.Module || of.Decl.Kind() == syntax.Class)
}

// nameOf writes a callee of names alone in full, such as shop.price, and of any
// other only the member that is called.
func nameOf(call syntax.Node) string {
	callee := call.One(syntax.PartCallee)
	if !callee.Valid() {
		return ""
	}
	n, name := callee, ""
	for n.Valid() && n.Kind() == syntax.Member {
		name = "." + n.One(syntax.PartName).Name() + name
		n = n.One(syntax.PartObject)
	}
	switch {
	case n.Valid() && n.Kind() == syntax.Name:
		return n.Name() + name
	case callee.Kind() == syntax.Member:
		return callee.One(syntax.PartName).Name()
	}
	return callee.Name()
}

// spawn runs its body beside the test. The callee and arguments of a call are
// evaluated here. Nothing yet says whether the test waits.
func (w *walker) spawn(n syntax.Node) *graph.Value {
	run := w.atEnd(n.One(syntax.PartBody))
	base := w.fork()
	start := flow{slices.Clone(w.now.paths), base.push()}
	outer := w.watcher
	w.watched = 0
	w.exits(func() {
		w.in("detached", n, true, run)
	})
	version := w.version
	w.watcher = outer
	w.version = version
	task, written := w.made(n, "task"), w.changedBeside(base, n)
	if !w.now.live() {
		w.now = start
	}
	for _, s := range written {
		spread{&w.state}.lose(s, task)
	}
	return task
}

// changedBeside lists what code that ran beside the test wrote to places that
// the test can see. When it writes them is not known.
func (w *scope) changedBeside(base *env, n syntax.Node) (out []*slot) {
	visible := func(s *slot) bool {
		if s.frame == nil {
			return s.ofLoss || s.object != nil && base.get(s) != nil
		}
		for f := w.frame; f != nil; f = f.up {
			if f == s.frame {
				return true
			}
		}
		return s.frame == w.globals
	}
	for _, s := range changedSlots(base, []flow{w.now}) {
		if (s.ofLoss || w.now.env.get(s) != base.get(s)) && visible(s) {
			out = append(out, s)
		}
	}
	for _, b := range w.names.Touches(n).Writes {
		if s := w.slotOf(b); !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

// atEnd evaluates what a statement needs where it stands and returns the rest.
func (w *walker) atEnd(body syntax.Node) func() {
	if body.Kind() == syntax.Call {
		return w.prepared(body)
	}
	return func() { w.eval(body) }
}

// yield hands a value to the code that runs this function.
func (w *walker) yield(n syntax.Node) *graph.Value {
	return w.derived(n, "sent", w.eval(n.One(syntax.PartValue)))
}
