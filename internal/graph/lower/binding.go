package lower

import (
	"cmp"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// binding gives values to its targets.
func (w binder) binding(n syntax.Node) *graph.Value {
	targets := n.All(syntax.PartTargets)
	if n.Has(syntax.IsRemoves) {
		for _, t := range targets {
			w.remove(t)
		}
		return nil
	}
	if n.Attr(syntax.AttrOp) != "" {
		return w.compound(n, targets[0])
	}
	sources := n.All(syntax.PartValues)
	if len(sources) == 0 {
		return nil
	}
	if n.Has(syntax.IsDeclares) {
		w.declares(targets)
	}
	values := make([]*graph.Value, len(sources))
	for i, s := range sources {
		values[i] = w.value(s)
	}
	if w.succeeds(sources, targets) {
		w.bind(targets[0], values[0])
		w.bind(targets[1], w.derived(n, "success", values[0]))
	} else if len(values) == len(targets) {
		for i, t := range targets {
			w.bind(t, values[i])
		}
	} else if len(values) == 1 && values[0] != nil && values[0].Origin != nil && len(values[0].Origin.Results) > 0 && values[0].Origin.Results[0] == values[0] {
		for i, r := range w.results(n, values[0].Origin, len(targets)) {
			w.bind(targets[i], r)
		}
	} else if len(values) == 1 {
		w.unpack(n, targets, values[0])
	}
	return values[len(values)-1]
}

// succeeds says that a second target gets whether there was a value.
func (w *knowledge) succeeds(sources, targets []syntax.Node) bool {
	if len(sources) != 1 || len(targets) != 2 {
		return false
	}
	by := ""
	switch s := sources[0]; s.Kind() {
	case syntax.Index:
		by = "index"
	case syntax.Conversion:
		by = "conversion"
	case syntax.OperatorNode:
		by = string(s.Ops()[0])
	}
	return slices.Contains(w.rules.BindingSuccess, by)
}

// declares notes the variables that begin here.
func (w *walker) declares(targets []syntax.Node) {
	for _, t := range targets {
		if t.Kind() != syntax.Name {
			continue
		}
		if b := w.Identity(t).Binding; b != (resolve.Binding{}) {
			if s := w.slotOf(b); s.written == 0 && s.first == nil {
				s.declared = true
			}
		}
	}
}

// results gives each of several results of a call a value of its own.
func (w binder) results(at syntax.Node, op *graph.Operation, n int) []*graph.Value {
	known := w.about[op.Results[0]].results
	for i := len(op.Results); i < n; i++ {
		v := w.derived(at, "slot", op.Results[0].Args...)
		// An opaque body can still declare exactly which result each target receives.
		v.Origin, v.Unknown = op, op.Unknown && len(known) != n
		op.Results = append(op.Results, v)
		if i < len(known) {
			w.typed(v, known[i])
		}
	}
	return op.Results[:n]
}

// Compound writes reuse the pointer, receiver and keys from the read, even if the
// right-hand side reassigns the names that selected them.
type writeLocation struct {
	object *graph.Value
	keys   []*graph.Value
}

func (w binder) compound(n, target syntax.Node) *graph.Value {
	op := n.Ops()[0]
	source := n.All(syntax.PartValues)[0]
	if n.Has(syntax.IsTypedOrder) && w.orderMatters(target, source) {
		w.test.HasWrites = true
		return w.unread(n, "the order of a compound assignment depends on operand types")
	}
	var at writeLocation
	before := evaluation{walker: w.walker, target: &at}.valueAt(target)
	if before == nil {
		return nil
	}
	right := func() *graph.Value { return w.value(source) }
	var after *graph.Value
	switch op {
	case syntax.OpAnd, syntax.OpOr, syntax.OpCoalesce:
		after = operators{w.walker}.shortCircuit(op, n, before, right, target, source)
	default:
		after = operators{w.walker}.binary(n, op, before, right())
	}
	if after == nil {
		return nil
	}
	if slices.Contains(w.rules.OperatorUser, string(op)) {
		effects := spread{&w.state}
		if w.about[before].instance != nil {
			// A user operator can change objects retained by its receiver.
			effects.mutation().given(before, after)
		} else {
			effects.mutation().renew(before, after, nothing)
		}
	}
	switch target.Kind() {
	case syntax.Member:
		if at.object != nil {
			w.assign(target, at.object, after)
		}
	case syntax.Index:
		if at.object != nil {
			w.storeAt(target, at.object, at.keys, after)
		}
	case syntax.OperatorNode:
		w.bindThrough(target, at.object, after)
	default:
		w.bind(target, after)
	}
	if n.Attr(syntax.AttrGives) == "before" {
		return before
	}
	return after
}

// Calls can change bindings beyond the ones their syntax names. An inert
// right operand can move ahead of a read unless that read can change it.
func (w binder) orderMatters(target, source syntax.Node) bool {
	if source.Kind() == syntax.Literal && len(unreadIn(source)) == 0 {
		return false
	}
	if source.Kind() == syntax.Name && stableLocation(target) {
		return false
	}
	if target.Kind() != syntax.Name || contents(source).mayCheck {
		return true
	}
	id := w.Identity(target).Binding
	touch := w.Touches(source)
	return id == (resolve.Binding{}) || !touch.Complete || slices.Contains(touch.Writes, id)
}

func stableLocation(n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Member, syntax.Index:
		return stableLocation(n.One(syntax.PartObject)) && !slices.ContainsFunc(n.All(syntax.PartKeys), func(k syntax.Node) bool { return !stableLocation(k) })
	case syntax.Name, syntax.Literal:
		return true
	}
	return false
}

func (w binder) remove(t syntax.Node) {
	if t.Kind() != syntax.Member && t.Kind() != syntax.Index {
		return
	}
	o := w.value(t.One(syntax.PartObject))
	if o == nil {
		return
	}
	o = w.pointee(o)
	w.all(t.All(syntax.PartKeys))
	spread{&w.state}.mutated(o)
	if t.Kind() == syntax.Index && (slices.Contains(w.rules.FailureOperations, "key") || slices.Contains(w.rules.FailureOperations, "index")) ||
		t.Kind() == syntax.Member && slices.Contains(w.rules.FailureOperations, "member") {
		w.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, t, nil)
	}
}

// bind stores a value in a place, or its parts in the places of a pattern.
func (w *walker) bind(t syntax.Node, v *graph.Value) { binder{w}.bind(t, v) }

// binder gives values to targets, and says which values a pattern accepts.
type binder struct{ *walker }

func (b binder) bind(t syntax.Node, v *graph.Value) {
	if v == nil {
		v = b.made(t, "id")
		v.Unknown = true
	}
	switch t.Kind() {
	case syntax.Name:
		b.bindName(t, v)
	case syntax.Parameter:
		b.bind(t.One(syntax.PartTarget), v)
	case syntax.Binding:
		for _, x := range t.All(syntax.PartTargets) {
			b.bind(x, v)
		}
	case syntax.Member:
		if o := b.value(t.One(syntax.PartObject)); o != nil {
			b.assign(t, b.pointee(o), v)
		}
	case syntax.Index:
		b.store(t, v)
	case syntax.Pattern:
		b.bindPattern(t, v)
	case syntax.Collection:
		b.unpack(t, t.All(syntax.PartEntries), v)
	case syntax.Entry:
		b.bind(t.One(syntax.PartValue), v)
	case syntax.OperatorNode:
		b.bindThrough(t, b.value(t.All(syntax.PartOperands)[0]), v)
	case syntax.Field:
		if b.frame.self != nil {
			b.set(b.memberSlot(b.frame.self, t.Name()), v)
		} else {
			b.bindName(t, v)
		}
	case syntax.Opaque, syntax.Loss:
		b.opaque(t)
	default:
		b.unread(t, "binding without a modeled storage location")
	}
}

// bindThrough stores where a pointer leads.
func (b binder) bindThrough(t syntax.Node, p, v *graph.Value) {
	if p == nil {
		return
	}
	if s := b.about[p].address; s != nil {
		if b.views[p] != nil {
			b.markWrite(p)
			spread{&b.state}.mutation().loseProjections(p, cmp.Or(v, p), t)
		}
		b.set(s, v)
		return
	}
	b.write(t, p, "*", v)
}

func (b binder) bindName(t syntax.Node, v *graph.Value) {
	id := b.Identity(t)
	if id.Binding == (resolve.Binding{}) {
		return
	}
	s := b.slotOf(id.Binding)
	old := b.now.env.get(s)
	if old != nil && old != v && b.about[old].storage == arrayStorage && b.views[old] != nil {
		group := b.views[old]
		spread{&b.state}.mutation().loseProjections(old, cmp.Or(v, old), t)
		if v != nil {
			if b.views[v] != nil || b.about[v].bound > 0 || b.about[v].storage != arrayStorage {
				// Copy into a fresh value so overwriting data never displaces
				// another variable's view group (e.g. data = other) and keeps
				// unknown caller arrays connected to data's prior views.
				copied := b.keep(&graph.Value{
					Span:    v.Span,
					Kind:    v.Kind,
					Raw:     v.Raw,
					Type:    v.Type,
					Unknown: v.Unknown,
					Args:    slices.Clone(v.Args),
					Deps:    []*graph.Value{v},
				})
				info := b.about[v]
				info.storage = arrayStorage
				info.bound = 0
				if info.sized == nil {
					info.sized = b.about[old].sized
				}
				b.about[copied] = info
				spread{&b.state}.carries(v, copied, nil, nil)
				v = copied
			}
			b.views[v], b.losses[v] = group, b.lossOf(old)
			if b.losses[old] != &group.lost {
				b.now.env.set(&group.base, v, b.tick())
			}
		}
	}
	if old != nil && old != v && b.about[old].bound == 1 && !b.about[old].read && b.once() && !b.seenInside(id.Binding) {
		old.Killed = true
	}
	if v != nil {
		known := b.about[v]
		known.bound++
		if !b.once() {
			known.bound++ // another round can read what this one gives
		}
		b.about[v] = known
	}
	b.set(s, v)
}

// once says that every run of the test comes here, and one time.
func (w *ways) once() bool {
	for r := w.region; r != nil; r = r.Parent {
		if r.Kind == "loop" {
			return false
		}
	}
	return !w.conditional && len(w.controls) == 0
}

// seenInside says that a function inside the one that declares a variable
// mentions it, and can read it whenever it runs.
func (w *state) seenInside(b resolve.Binding) bool {
	var seen func(syntax.Node) bool
	seen = func(n syntax.Node) bool {
		if n.Kind() == syntax.Function || n.Kind() == syntax.Lambda {
			t := w.Touches(n)
			return !t.Complete || slices.Contains(t.Reads, b) || slices.Contains(t.Captures, b)
		}
		return slices.ContainsFunc(n.Children(), seen)
	}
	return !b.Scope.Valid() || slices.ContainsFunc(b.Scope.Children(), seen)
}

// store writes an element. With a key that is not a literal it may be any.
func (b binder) store(t syntax.Node, v *graph.Value) {
	object := b.value(t.One(syntax.PartObject))
	keys := b.all(t.All(syntax.PartKeys))
	if object == nil {
		return
	}
	b.storeAt(t, b.pointee(object), keys, v)
}

func (b binder) storeAt(t syntax.Node, object *graph.Value, keys []*graph.Value, v *graph.Value) {
	if name, ok := b.keyName(keys); ok {
		if v != nil {
			b.stored[v] = true
		}
		b.write(t, object, name, v)
		return
	}
	b.rememberStored(object, v)
	spread{&b.state}.mutated(object)
}

// rememberStored records that v was stored into object without a static member
// slot carrying v directly, so escape analysis and closing still see v.
func (b binder) rememberStored(object, v *graph.Value) {
	if v == nil {
		return
	}
	b.stored[v] = true
	if !slices.Contains(b.storedBy[object], v) {
		b.storedBy[object] = append(b.storedBy[object], v)
	}
}

// assign writes a member, or tells a double what to do.
func (b binder) assign(t syntax.Node, object, v *graph.Value) {
	if known := b.about[object]; known.answers || known.instance != nil || started(known.chain) {
		if e, ok := b.asRow(t); ok && len(e.Steps) > 0 && ofDouble(e.Steps[len(e.Steps)-1]) {
			s, r := e.Steps[len(e.Steps)-1], b.reading()
			r.values[t.One(syntax.PartObject)] = object
			for _, o := range s.Operands {
				if o.Role == frameworks.AsResult && o.Node.Valid() {
					r.values[o.Node] = v
				}
			}
			r.step(s)
			return
		}
	}
	name := t.One(syntax.PartName).Name()
	if s, id := (stage{&b.state}).placeOf(object, name); s.object == nil {
		b.test.HasWrites = true
		if id.Outcome == resolve.External {
			b.rememberStored(object, v)
			if v != nil {
				spread{&b.state}.handoff(cmp.Or(v, object), nil).escape(v)
			}
			v = b.opaqueAttribute(t, object, name, b.now.env.get(s), v)
		}
		b.set(s, v)
		return
	}
	if !b.plainAttribute(object, name) {
		b.rememberStored(object, v)
		v = b.opaqueAttribute(t, object, name, b.now.env.get(b.memberSlot(object, name)), v)
	}
	b.write(t, object, name, v)
}

func (b binder) opaqueAttribute(t syntax.Node, object *graph.Value, name string, old, v *graph.Value) *graph.Value {
	by := cmp.Or(v, object)
	deps := slices.DeleteFunc([]*graph.Value{v, old, object}, func(x *graph.Value) bool { return x == nil })
	held := b.keep(&graph.Value{Span: spanOf(t), Kind: "member", Name: name, Raw: name, ValueMutation: graph.ValueMutation{Was: old, PossibleWriter: by.Origin}, Deps: deps})
	// Saving the value cannot restore the method a setter may have replaced.
	b.standing.supply(held, nil)
	return held
}

// plainAttribute reports whether assigning object.name in a language with
// attribute accessors is proven to be a plain field store rather than a
// property setter, descriptor, or externally owned attribute hook.
func (w *state) plainAttribute(object *graph.Value, name string) bool {
	if w.rules.MemberAccessor == language.None {
		return true
	}
	if object.Double || object.DoubleAutoMembers || w.about[object].answers {
		return true
	}
	inst := w.about[object].instance
	if inst == nil || inst.Outcome != resolve.Definite || inst.Decl.Kind() != syntax.Class {
		return false
	}
	surface := inst.Decl.Tree().Surface().Name
	classes, outside, assumed := w.Lineage(inst.Decl)
	if len(assumed) > 0 {
		return false
	}
	for _, b := range outside {
		if b.Outcome != resolve.External || !w.SuiteBase(surface, b.Identity) {
			return false
		}
	}
	intercepts := func(mn string) bool {
		return mn == name || slices.Contains(w.rules.MemberDynamic, mn) || slices.Contains(w.rules.MemberWriteHooks, mn)
	}
	for _, class := range classes {
		if w.replacedByAnnotation(class) {
			return false
		}
		for _, m := range class.All(syntax.PartMembers) {
			if m.Kind() == syntax.Binding {
				for _, tgt := range m.All(syntax.PartTargets) {
					if tgt.Kind() != syntax.Name || intercepts(tgt.Name()) {
						return false
					}
				}
				continue
			}
			if intercepts(m.Name()) {
				return false
			}
		}
	}
	return true
}

// write stores a member. What is read from the object as a whole is no longer
// what it was.
func (b binder) write(target syntax.Node, object *graph.Value, name string, v *graph.Value) {
	b.markWrite(object)
	if object.Kind == graph.JoinKind {
		for _, d := range object.Deps {
			spread{&b.state}.mutated(d) // it is one of them
		}
	}
	by := cmp.Or(v, object)
	m := spread{&b.state}.mutation()
	m.loseProjections(object, by, target)
	if b.sharedByValue(object) {
		old := b.now.env.get(b.memberSlot(object, name))
		if old == nil {
			old = b.entryOf(object, name)
		}
		if old != v {
			// Both candidates are inputs, but neither is a definite dependency.
			args := slices.DeleteFunc([]*graph.Value{v, old}, func(x *graph.Value) bool { return x == nil })
			v = b.keep(&graph.Value{Span: by.Span, Kind: "id", Raw: by.Raw, Type: by.Type, Unknown: true, ValueMutation: graph.ValueMutation{Was: old, PossibleWriter: by.Origin}, Args: args})
		}
	} else if v != nil && b.frame != nil && b.frame.function.Valid() && b.production(b.frame.function) {
		// Read a production store as an output, even if it forwards an
		// input. A collection still leads to the same underlying storage.
		switch v.Type {
		case graph.TextType, graph.BoolType, graph.NumberType, graph.NullType, graph.BytesType, collectionKind:
			stored := b.derived(target, "id", v)
			b.represent(stored, v)
			v = stored
		}
	}
	current := m.replaceSlot(object, by, name)
	if current != object && (len(b.storedBy[object]) > 0 || b.storedPrev[object] != nil) {
		// Link current to its prior revision in O(1) without mutating stored[v]
		// or exposing unrelated historical byObject slots.
		b.storedPrev[current] = object
	}
	b.set(b.memberSlot(current, name), v)
	if current != object && b.namedRecord(current) {
		for _, s := range b.byObject[current] {
			if held := b.now.env.get(s); held != nil {
				current.Deps = append(current.Deps, held)
			}
		}
	}
}

// sharedByValue reports whether object may be copied by value and is currently
// held in more than one live place. Writing a member of such an object leaves
// the member uncertain rather than mutating every copy certainly.
func (w *state) sharedByValue(object *graph.Value) bool {
	if len(w.rules.ValueCopies) == 0 {
		return false
	}
	if w.referenceCollection(object) == yes {
		return false
	}
	var first *slot
	for _, h := range w.holders[object] {
		if h.root != object || h.slot.over() || w.now.env.kept(h.slot) != h.root {
			continue
		}
		if first == nil {
			first = h.slot
		} else if h.slot != first {
			return true
		}
	}
	if first == nil || len(w.containers[object]) == 0 {
		return false
	}
	m := spread{w}.mutation()
	return slices.ContainsFunc(w.containers[object], func(outer *graph.Value) bool {
		return m.reachableHolder(outer).slot != nil
	})
}

func (b binder) bindPattern(p syntax.Node, v *graph.Value) {
	switch p.Attr(syntax.AttrForm) {
	case "bind":
		if !b.compares(p) {
			b.bindName(p, v)
		}
		for _, x := range p.All(syntax.PartParts) {
			b.bind(x, v)
		}
	case "list":
		b.unpack(p, p.All(syntax.PartParts), v)
	case "record":
		for _, e := range p.All(syntax.PartParts) {
			b.bindEntry(e, v)
		}
	case "type", "alternatives":
		for _, x := range p.All(syntax.PartParts) {
			b.bind(x, v)
		}
	}
}

func (b binder) bindEntry(e syntax.Node, v *graph.Value) {
	key := e.One(syntax.PartKey)
	if e.Attr(syntax.AttrSpread) != "" || !key.Valid() {
		b.bind(e.One(syntax.PartValue), b.derived(e, "member", v))
		return
	}
	name := key.Name()
	if e.Has(syntax.IsComputed) || key.Kind() == syntax.Literal {
		var k *graph.Value
		var l syntax.LiteralValue
		if e.Has(syntax.IsComputed) {
			k = b.value(key)
			if literal := b.about[k].literal; literal != nil {
				l = *literal
			}
		} else {
			l = key.Literal()
		}
		l = l.AsKey(b.rules.MemberKeys)
		if !l.Complete {
			part := b.derived(e, "member", v, k)
			part.Unknown = true
			b.someOf[part] = v
			b.bind(e.One(syntax.PartValue), part)
			return
		}
		name = l.Value
	}
	b.bind(e.One(syntax.PartValue), b.memberOf(e, v, name))
}

// unpack gives each target the part of the value at its position.
func (b binder) unpack(at syntax.Node, targets []syntax.Node, v *graph.Value) {
	if v == nil {
		v = b.made(at, "id")
		v.Unknown = true
	}
	b.requestElements(v)
	items := b.items(v)
	if len(items) != len(targets) {
		b.fails("unpack", at)
	}
	exact := true // false after a rest element
	for i, t := range targets {
		if t.Kind() == syntax.Entry && t.Attr(syntax.AttrSpread) != "" {
			exact = false
		}
		var part *graph.Value
		switch {
		case exact && len(items) == len(targets):
			part = items[i]
		case exact:
			part = b.memberOf(t, v, "["+strconv.Itoa(i)+"]")
		default:
			part = b.derived(t, "member", v)
		}
		b.bind(t, part)
	}
}

// matches is the condition that a pattern accepts a value.
func (b binder) matches(p syntax.Node, v *graph.Value) *graph.Value {
	parts := p.All(syntax.PartParts)
	switch p.Attr(syntax.AttrForm) {
	case "any":
		return b.always(p)
	case "bind":
		if b.compares(p) {
			return b.expression(p, "==", v, b.made(p, "id"))
		}
		if len(parts) == 0 {
			return b.always(p)
		}
		return b.matches(parts[0], v)
	case "value":
		return b.matchesValue(p, v)
	case "alternatives":
		var out *graph.Value
		for _, x := range parts {
			out = b.either(out, b.matches(x, v), p)
		}
		return out
	}
	res := b.expression(p, "matches", v)
	res.Unknown = true
	return res
}

func (b binder) matchesValue(p syntax.Node, v *graph.Value) *graph.Value {
	value := b.value(p.One(syntax.PartValue))
	if v == nil && value != nil {
		return value // without a subject, the pattern is a test
	}
	if value == nil {
		res := b.expression(p, "matches", v)
		res.Unknown = true
		return res
	}
	op := syntax.OpEq
	if s := p.Attr(syntax.AttrOp); s != "" {
		op = syntax.Operator(s)
	}
	return b.expression(p, symbol(op), v, value)
}

// compares says that a bare name in a pattern is a constant and not a binding.
func (b binder) compares(p syntax.Node) bool {
	if b.rules.PatternName != language.Constant {
		return false
	}
	id := b.Identity(p)
	return id.Outcome == resolve.External || id.Outcome == resolve.Definite && id.Decl != p
}

func (b binder) always(at syntax.Node) *graph.Value {
	return b.literal(at, syntax.LiteralValue{Form: "bool", Value: "true", Complete: true})
}
