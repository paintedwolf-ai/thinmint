package lower

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// The kinds of value that the walk itself looks at.
const (
	expressionKind = "expression"
	collectionKind = "collection"
	elementKind    = "element"
	spreadKind     = "spread"
	pairKind       = "pair"
	functionKind   = "function"
)

// Capture the receiver of the outer access without evaluating it again.
type evaluation struct {
	*walker
	target  *writeLocation
	indexed **graph.Value // storage reached when taking an address
}

// value is what a node gives where a value is needed. If it gives none, what
// stands there is unknown.
func (w *walker) value(n syntax.Node) *graph.Value {
	return evaluation{walker: w}.valueAt(n)
}

func (e evaluation) valueAt(n syntax.Node) *graph.Value {
	w := e.walker
	v := e.evalAt(n)
	if v == nil && n.Valid() && w.now.live() {
		v = w.made(n, "id")
		v.Unknown = true
	}
	return v
}

// run evaluates a statement.
func (w *walker) run(n syntax.Node) *graph.Value {
	before := len(w.temps)
	w.statement = n
	v := w.eval(n)
	for _, s := range w.temps[before:] {
		w.now.env.set(s, nil, 0)
	}
	w.temps = w.temps[:before]
	return v
}

// eval evaluates a node and returns its value, or nil if it has none.
func (w *walker) eval(n syntax.Node) *graph.Value {
	return evaluation{walker: w}.evalAt(n)
}

func (e evaluation) evalAt(n syntax.Node) *graph.Value {
	w := e.walker
	if !n.Valid() || w.exhausted() {
		return nil
	}
	if in := w.frame.inside; in.accepts(n) && !w.speculative && w.now.live() {
		var v *graph.Value
		if n.Kind() == syntax.Yield {
			v = w.eval(n.One(syntax.PartValue))
		}
		return w.handOver(in, v)
	}
	unread := unreadIn(n)
	if n.Kind() == syntax.Exit {
		w.opaques(unread) // nothing comes after it
		unread = nil
	}
	var v *graph.Value
	if skipsSome(n) {
		v = operators{w}.optionalChain(n, func() *graph.Value { return e.node(n) })
	} else {
		v = e.node(n)
	}
	if k := n.Kind(); v != nil && (k == syntax.Call || k == syntax.Member) && !w.about[v].from.Valid() {
		known := w.about[v]
		known.from = n
		w.about[v] = known
	}
	w.opaques(unread)
	consumeDamage(&w.state, v)
	return v
}

func (w *walker) opaques(unread []syntax.Node) {
	for _, u := range unread {
		w.opaque(u)
	}
}

// unreadIn lists what no rule read of a node, and of the parts that are not
// evaluated by themselves.
func unreadIn(n syntax.Node) []syntax.Node {
	out := n.All(syntax.PartUnread)
	for _, c := range n.Children() {
		switch c.Kind() {
		case syntax.Arm, syntax.Handler, syntax.Pattern, syntax.Entry, syntax.Argument, syntax.Parameter:
			out = append(out, unreadIn(c)...)
		}
	}
	return out
}

// node has one function for each kind.
func (e evaluation) node(n syntax.Node) *graph.Value {
	w := e.walker
	switch n.Kind() {
	case syntax.Member:
		return w.fromModule(n, e.member(n))
	case syntax.Index:
		return e.index(n)
	case syntax.OperatorNode:
		return operators{w}.operator(n, e.target)
	case syntax.Block:
		return w.blockItems(n)
	case syntax.Binding:
		return binder{w}.binding(n)
	case syntax.Branch:
		return w.branch(n)
	case syntax.Loop:
		return w.loop(n)
	case syntax.Exit:
		return w.exit(n)
	case syntax.Try:
		return w.try(n)
	case syntax.Resource:
		return w.resource(n, n.All(syntax.PartItems))
	case syntax.Defer:
		return w.deferUntilEnd(n)
	case syntax.Yield:
		return w.yield(n)
	case syntax.Lambda:
		return functions{w}.lambda(n)
	case syntax.Function:
		return functions{w}.nested(n)
	case syntax.Class:
		return functions{w}.class(n)
	case syntax.Call:
		if n.IsElement() {
			c := w.prepare(n)
			return w.derived(n, elementKind, append([]*graph.Value{c.callee}, c.values()...)...)
		}
		return w.call(n)
	case syntax.Spawn:
		return w.spawn(n)
	case syntax.Await:
		return w.await(n)
	case syntax.Opaque, syntax.Loss:
		return w.opaque(n)
	case syntax.Import:
		w.mayLeave(leaving{by: byThrow, failure: failure{unknown: true}}, n, nil)
		return nil
	}
	return w.simple(n)
}

// simple reads the kinds that only make a value.
func (w *walker) simple(n syntax.Node) *graph.Value {
	switch n.Kind() {
	case syntax.Argument, syntax.Entry:
		return w.eval(n.One(syntax.PartValue))
	case syntax.Name:
		return w.fromModule(n, w.read(n))
	case syntax.Literal:
		return w.writtenLiteral(n)
	case syntax.Template:
		if tag := n.One(syntax.PartTag); tag.Valid() {
			return call{walker: w, at: n}.tagged(tag)
		}
		return w.expression(n, "interpolate", w.all(n.All(syntax.PartParts))...)
	case syntax.Collection:
		return w.collection(n)
	case syntax.Conversion:
		return w.conversion(n)
	case syntax.Range:
		return w.derived(n, "interval", w.all([]syntax.Node{n.One(syntax.PartFrom), n.One(syntax.PartTo), n.One(syntax.PartStep)})...)
	case syntax.Comprehension:
		return w.comprehension(n)
	case syntax.Type:
		return w.made(n, "type")
	}
	return nil // a declaration, which does nothing where it stands
}

// blockItems executes the last item even when the block discards its value.
func (w *walker) blockItems(n syntax.Node) *graph.Value {
	var last *graph.Value
	items := n.All(syntax.PartItems)
	discard := n.Has(syntax.DiscardsTail)
	run := func() {
		var fresh *graph.Value
		for at, i := range items {
			if w.overBudget() {
				return
			}
			switch i.Kind() {
			case syntax.Branch, syntax.Loop, syntax.Try, syntax.Exit:
				w.record(spanOf(i))
			}
			w.fresh = firstGuard(i, fresh)
			last = w.run(i)
			w.fresh = lengthGuard{}
			fresh = w.freshBinding(i, last, fresh)
			if at < len(items)-1 || discard || !w.valued(n) {
				w.dropped(i, last)
				if discard {
					last = nil
				}
			}
		}
	}
	if n.Label() == "" {
		run()
		return last
	}
	base := w.fork()
	to := &target{node: n, frame: w.frame}
	w.targets = append(w.targets, to)
	left := w.exits(func() {
		out := w.watch(n, run)
		// Join at the label before separating local breaks from other exits.
		w.proceed(w.wait(base, out), nil)
	})
	w.targets = w.targets[:len(w.targets)-1]
	w.take(base, left, func(l *leaving) bool { return l.to == to })
	return last
}

func (w *walker) all(nodes []syntax.Node) []*graph.Value {
	var out []*graph.Value
	for _, n := range nodes {
		if v := w.value(n); v != nil {
			out = append(out, v)
		}
	}
	return out
}

// read gives what a name holds. A name that the walk has not seen written keeps
// one value, so that two reads of it agree.
func (w *walker) read(n syntax.Node) *graph.Value {
	id := w.Identity(n)
	if id.Binding == (resolve.Binding{}) {
		kind := "id"
		if w.isTypeIdentity(id) {
			kind = "type"
		}
		v := w.made(n, kind)
		w.declared(v, id, nil)
		return v
	}
	s := w.slotOf(id.Binding)
	if v := (stage{&w.state}).readSlot(s, n); v != nil {
		w.noteRead(v)
		return v
	}
	v := w.first(n, id)
	w.discover(s, v)
	if fn := w.about[v].runs; fn != nil && fn.node.One(syntax.PartReceiver).Valid() {
		if object, _ := w.BoundReceiver(id.Binding); object.Valid() {
			fn.self = w.pointee(w.read(object))
		}
	}
	return v
}

// fromModule notes on a value that is read here for the first time whether a
// module of the code under test holds it. The module of a name that no source
// declares, such as one of compiled code, still says so. What an import brings
// from outside the tree may be code under test that was not scanned, unless it
// comes with the language.
func (w *walker) fromModule(n syntax.Node, v *graph.Value) *graph.Value {
	if v == nil || v.Span != spanOf(n) || v.OfProduction {
		return v
	}
	id := w.Identity(n)
	object, outermost := n.One(syntax.PartObject), n
	for outermost.Kind() == syntax.Member && outermost.One(syntax.PartObject).Valid() {
		outermost = outermost.One(syntax.PartObject)
	}
	root := w.Identity(outermost)
	from, _, _ := strings.Cut(root.Module, w.rules.NamePath.Separator)
	brought := root.Outcome == resolve.External && root.Binding.Scope.Valid() && !slices.Contains(w.rules.ImportPath.Library.Modules, from)
	v.MayBeOfProduction = root.Outcome == resolve.Unknown || brought
	switch {
	case object.Valid():
		of := w.Identity(object)
		v.OfProduction = of.Outcome == resolve.Definite && of.Decl.Kind() == syntax.Module && w.production(of.Decl) && id.Outcome != resolve.External
	case id.Outcome == resolve.Definite:
		v.OfProduction = w.production(id.Decl)
	}
	return v
}

// first is the value of a variable that nothing on these paths has written.
func (w *state) first(n syntax.Node, id resolve.Identity) *graph.Value {
	if w.importedLate(id) {
		v := w.made(n, "id")
		v.Unknown = true
		return v
	}
	if c, ok := w.Constant(n); ok && c.Literal.Complete {
		v := w.literal(n, c.Literal)
		v.Unknown = v.Unknown || w.replaced && id.Decl.Valid() && !id.Decl.Has(syntax.IsConstant)
		return v
	}
	kind := "id"
	if w.isTypeIdentity(id) {
		kind = "type"
	}
	v := w.made(n, kind)
	recordBindingLoss(w, v, id)
	w.declared(v, id, nil)
	if id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Name && len(id.Writes) == 0 && !v.Unknown {
		seedMethods(w, v, id.Decl)
	}
	w.dependsOnMachine(v, n)
	return v
}

func (w *state) isTypeIdentity(id resolve.Identity) bool {
	if id.Outcome == resolve.Definite && id.Decl.Valid() && id.Decl.Kind() == syntax.Class {
		return true
	}
	if id.Outcome == resolve.External && id.Module != "" {
		full := id.Module
		if len(id.Members) > 0 {
			full += w.rules.NamePath.Separator + strings.Join(id.Members, w.rules.NamePath.Separator)
		}
		return len(w.rules.ValueTypes[full]) > 0
	}
	return false
}

// importedLate says that code imports a name while it runs, after a double has
// stood in its place. What it then has depends on when that was.
func (w *state) importedLate(id resolve.Identity) bool {
	if id.Outcome != resolve.Definite || !id.Binding.Scope.Valid() || id.Binding.Scope.Kind() == syntax.Module {
		return false
	}
	return slices.ContainsFunc(w.standing.begun, func(d *double) bool {
		at := d.at.name
		return at.Scope.Valid() && at.Scope != id.Binding.Scope && at.Name == id.Decl.Name() && id.Decl.Tree() == at.Scope.Tree() && !functionAround(id.Decl.Parent()).Valid()
	})
}

// preservesIdentity reports whether annotation a has explicit decorator
// metadata matching its syntactic shape (direct identity or call factory
// returning its target unchanged).
func (w *state) preservesIdentity(a syntax.Node) bool {
	value := a.One(syntax.PartValue)
	if !value.Valid() {
		return false
	}
	if value.Kind() == syntax.Call {
		r := w.Row(value.One(syntax.PartCallee))
		return r != nil && r.Decorator == "factory_identity"
	}
	r := w.Row(value)
	return r != nil && r.Decorator == "identity"
}

// replacedByAnnotation reports whether n carries an annotation that can replace
// it where the language allows name replacement. Class methods decorated with
// a resolved MemberSelf.Static annotation (such as builtins.staticmethod) keep
// their call target without an implicit receiver, and generators wrapped only
// by identity-preserving or direct resource_factory rows keep their postponed
// generator semantics.
func (w *state) replacedByAnnotation(n syntax.Node) bool {
	if w.rules.NameReplaces != language.Yes {
		return false
	}
	anns := n.All(syntax.PartAnnotations)
	if len(anns) == 0 {
		return false
	}
	inClass := n.Kind() == syntax.Function && n.Parent().Valid() && n.Parent().Kind() == syntax.Class
	return slices.ContainsFunc(anns, func(a syntax.Node) bool {
		if w.preservesIdentity(a) {
			return false
		}
		if inClass && resolve.StaticAnnotation(w.rules, w.Identity, a) {
			return false
		}
		if n.Kind() == syntax.Function {
			value := a.One(syntax.PartValue)
			if value.Valid() && value.Kind() != syntax.Call {
				if r := w.Row(value); r != nil && r.Effect == "resource_factory" && w.summary(n).generates {
					return false
				}
			}
		}
		return true
	})
}

// declared records a known function or namespace on a fresh value.
func (w *state) declared(v *graph.Value, id resolve.Identity, self *graph.Value) {
	if id.Outcome == resolve.External {
		owner := id
		w.about[v] = about{owner: &owner}
		return
	}
	if id.Outcome != resolve.Definite || w.replacedByAnnotation(id.Decl) {
		return
	}
	switch id.Decl.Kind() {
	case syntax.Function:
		v.Truth = w.declarationTruth(id.Decl, convertsTruth(w.rules.ValueFalsy) && len(id.Decl.All(syntax.PartAnnotations)) == 0) // one can make a property of it
		w.about[v] = about{runs: &closure{node: id.Decl, up: w.frameAround(id.Decl), self: self}}
	case syntax.Class:
		v.Truth = w.declarationTruth(id.Decl, w.objectAlwaysTruthy())
		fallthrough
	case syntax.Module:
		owner := id
		w.about[v] = about{owner: &owner}
	}
}

// A class evaluated inside a function can differ on every call.
func (a about) namespace() *resolve.Identity {
	if a.instance != nil || a.class().Valid() && functionAround(a.owner.Decl.Parent()).Valid() {
		return nil
	}
	return a.owner
}

func (a about) class() syntax.Node {
	if a.owner != nil && a.owner.Outcome == resolve.Definite && a.owner.Decl.Kind() == syntax.Class {
		return a.owner.Decl
	}
	return syntax.Node{}
}

// method notes what a member of an object runs. Which one a method is depends on
// the class that the object was made from. If that is not known here, it is a
// method that nothing else can take the place of.
func (w *state) method(v *graph.Value, n syntax.Node, object, given *graph.Value, id resolve.Identity) {
	if w.about[object].instance == nil && id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Function {
		fns, complete, _ := w.Functions(n)
		if !complete || len(fns) != 1 {
			return
		}
		id.Decl = fns[0]
	}
	// A saved pointer method follows the address, including the implicit
	// address of a record variable. A value method takes a snapshot.
	if id.Outcome == resolve.Definite && pointerReceiver(id.Decl) {
		base := n.One(syntax.PartObject)
		switch {
		case w.about[given].address != nil:
			object = given
		case w.about[given].storage.recordLike() && base.Kind() == syntax.Name:
			object = w.address(base, base, given, nil)
		}
	}
	w.declared(v, id, w.itself(object))
}

func pointerReceiver(fn syntax.Node) bool {
	if !fn.Valid() {
		return false
	}
	receiver := fn.One(syntax.PartReceiver)
	if !receiver.Valid() {
		return false
	}
	typ := receiver.One(syntax.PartType)
	return typ.Valid() && typ.Attr(syntax.AttrForm) == "pointer"
}

// itself is the object that a method gets which is called on a value.
func (w *knowledge) itself(v *graph.Value) *graph.Value {
	if of := w.about[v].above; of != nil {
		return of
	}
	return v
}

func (w *walker) collection(n syntax.Node) *graph.Value {
	form := n.Attr(syntax.AttrForm)
	var parts []*graph.Value
	for _, e := range n.All(syntax.PartEntries) {
		parts = append(parts, w.entry(e))
	}
	v := w.derived(n, collectionKind, parts...)
	v.Type, v.Name = collectionKind, form
	var a about
	shape := w.layout(n, &a)
	a.instance = w.madeOf(n)
	a.handed = writtenAsArgument(n) && !w.varies(parts, map[*graph.Value]bool{})
	w.about[v] = a
	least, most := w.size(v)
	v.Iterates(least, most)
	all, keyed := w.parts(v)
	if a.storage.indexed() || form == "tuple" {
		v.ItemsComplete = !keyed && least == most && most == len(parts) && len(parts) == len(v.Args)
		if shape.Valid() {
			v.Cardinality = &graph.CardinalityInputs{Sequence: w.sequenceType(n, shape, most)}
		}
	}
	for _, p := range all {
		if !p.known {
			v.ItemsComplete = false
		}
		if p.value != nil && w.about[p.value].literal == nil { // what cannot change needs no note
			w.containers[p.value] = append(w.containers[p.value], v)
		}
	}
	return v
}

// writtenAsArgument says that a collection stands in a call as an argument or
// inside one, where nothing else can hold it.
func writtenAsArgument(n syntax.Node) bool {
	for in := n.Parent(); in.Valid(); n, in = in, in.Parent() {
		switch in.Kind() {
		case syntax.Argument:
			return true
		case syntax.Call:
			return slices.Contains(in.All(syntax.PartArguments), n)
		case syntax.Collection, syntax.Entry:
		default:
			return false
		}
	}
	return false
}

// varies says that one of some values is not made of literals alone.
func (w *knowledge) varies(values []*graph.Value, seen map[*graph.Value]bool) bool {
	return slices.ContainsFunc(values, func(v *graph.Value) bool {
		switch {
		case v == nil:
			return true
		case seen[v] || w.about[v].literal != nil:
			return false
		}
		seen[v] = true
		return v.Kind != collectionKind && v.Kind != pairKind || w.varies(v.Args, seen)
	})
}

// A field label has no effects. Evaluate an expression key before the
// value of this entry, even when the key or value may leave the caller.
func (w *walker) entry(e syntax.Node) *graph.Value {
	if e.Kind() != syntax.Entry {
		return w.value(e)
	}
	key := e.One(syntax.PartKey)
	field, known := resolve.FieldKey(e, w.Identity)
	var k *graph.Value
	if !known {
		k = w.uncertainKey(key)
	} else if key.Valid() && !field {
		k = w.value(key)
	}
	value := w.value(e.One(syntax.PartValue))
	if value == nil {
		return nil
	}
	if spread := e.Attr(syntax.AttrSpread); spread != "" {
		if spread == "list" {
			w.requestElements(value)
		}
		value = w.derived(e, spreadKind, value)
	}
	if !key.Valid() {
		return value
	}
	if field {
		v := w.derived(e, pairKind, value)
		v.Name = key.Name()
		return v
	}
	return w.pair(e, k, value)
}

func (m *maker) pair(e syntax.Node, key, value *graph.Value) *graph.Value {
	v := m.derived(e, pairKind, key, value)
	if l := m.about[key].literal; l != nil && l.Complete {
		v.Name = l.Value
	}
	return v
}

func (e evaluation) member(n syntax.Node) *graph.Value {
	w := e.walker
	object := n.One(syntax.PartObject)
	if !object.Valid() {
		return w.made(n, "id")
	}
	o := evaluation{walker: w, indexed: e.indexed}.valueAt(object)
	if o == nil {
		return nil
	}
	// A field behind an evaluated pointer belongs to its pointee.
	if e.indexed != nil && *e.indexed != nil && w.about[w.represented(o)].address != nil {
		*e.indexed = nil
	}
	operators{w}.skipsNull(n, o)
	if e.target != nil {
		e.target.object = w.pointee(o)
	}
	if v, ok := w.recorded(n, o); ok {
		return v
	}
	return w.memberOf(n, o, n.One(syntax.PartName).Name())
}

// represented follows a call or a stored result to the value it denotes.
func (w *knowledge) represented(v *graph.Value) *graph.Value {
	for w.about[v].stands != nil {
		v = w.about[v].stands
	}
	return v
}

// A pointer can lead to a variable holding a result from another call.
func (w *state) pointee(v *graph.Value) *graph.Value {
	v = w.represented(v)
	known := w.about[v]
	if known.address == nil {
		return v
	}
	if to := w.now.env.get(known.address); to != nil {
		return w.represented(to)
	}
	to := w.keep(&graph.Value{Span: v.Span, Kind: "id", Raw: known.address.title()})
	w.discover(known.address, to)
	return to
}

// doubt says that a part of an object is not known if a call may have changed the
// object since the test had it.
func doubt(part, object *graph.Value) {
	if object.Unknown && object.PossibleWriter != nil {
		part.Unknown, part.PossibleWriter = true, object.PossibleWriter
	}
}

// Keep the known value for control flow without making an output the input.
func (w *state) represent(v, held *graph.Value) {
	known := w.about[held]
	known.stands, known.written = held, false
	w.about[v] = known
	v.Unknown, v.Truth = held.Unknown, held.Truth
	v.Type, v.NumberMayBeBool = held.Type, held.NumberMayBeBool
}

func standsFor(w *state, v, held *graph.Value, s *slot) *graph.Value {
	w.represent(v, held)
	w.discover(s, v)
	return v
}

// A type alone cannot exclude a custom property or a proxy.
func receiverValue(v *graph.Value) *graph.Value {
	if v == nil || v.Unknown || v.Mutated || v.Killed {
		return nil
	}
	if op := v.Origin; op != nil {
		if op.Unknown || op.Summary == nil || !op.Summary.Complete || len(op.Results) == 0 || op.Results[0] != v {
			return nil
		}
		v = op.Returned
	}
	if v == nil || v.Unknown || v.Mutated || v.Killed {
		return nil
	}
	return v
}

func listValue(v *graph.Value) *graph.Value {
	v = receiverValue(v)
	if v == nil || v.Kind != collectionKind || v.Name != "list" {
		return nil
	}
	return v
}

func hasSizeProperty(v *graph.Value) bool {
	v = receiverValue(v)
	text, decoded := v.DecodedText()
	return v != nil && (v.Kind == collectionKind && v.Name == "list" || v.Kind == "text" && decoded && graph.IsASCII(text))
}

// memberOf reads a member of an object, or what was last written to it.
func (w *walker) memberOf(n syntax.Node, object *graph.Value, name string) *graph.Value {
	given := object
	object = w.pointee(object)
	s := w.memberSlot(object, name)
	keyed := n.Kind() == syntax.Entry && w.rules.MemberKeys == language.Yes
	var selected resolve.Identity
	if n.Kind() == syntax.Member || keyed {
		s, selected = stage{&w.state}.placeOf(object, name)
	}
	w.readFrom = s
	if v := (stage{&w.state}).readSlot(s, n); v != nil {
		return w.selection(n, object, given, v, selected)
	}
	if held := w.entryOf(object, name); held != nil {
		held = w.selection(n, object, given, held, selected)
		if w.about[given].stands == nil {
			// A copied receiver can still hold the same backing storage.
			if w.referenceCollection(held) == yes {
				w.discover(s, held)
			}
			return held
		}
		v := w.derived(n, "member", given)
		v.Name = name
		return standsFor(&w.state, v, held, s)
	}
	if n.Kind() == syntax.Member && name != "" && name == w.rules.MemberSize && hasSizeProperty(given) {
		return w.sizeProjection(n, given)
	}
	if object.DoubleAutoMembers {
		v := w.derived(n, "member", object)
		v.Name = name
		w.another(v, object)
		w.discover(s, v)
		return v
	}
	w.fails("null_member", n)
	w.fails("member", n)
	var id resolve.Identity
	source, allowed := object, true
	if n.Kind() == syntax.Member {
		id, allowed = w.memberIdentity(n, object, given)
		// An unfilled direct field is independent of the record's other
		// contents. A promoted member may depend on the embedded receiver.
		if id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Field &&
			w.namedRecord(object) && id.Decl.Parent() == w.about[object].instance.Decl {
			source = nil
		}
	}
	v := w.derived(n, "member", source)
	v.Name = name
	doubt(v, object)
	if !allowed {
		v.Unknown = true
		w.standing.supply(v, nil)
		return v
	}
	if object.Kind == graph.JoinKind {
		w.possibleMembers(v, object, name)
	}
	if owner := w.about[object].namespace(); owner != nil && owner.Outcome == resolve.Definite {
		if id.Outcome == resolve.Definite {
			selected = id
		}
		recordBindingLoss(&w.state, v, selected)
	}
	if n.Kind() == syntax.Member {
		w.method(v, n, object, given, id)
		w.dependsOnMachine(v, n)
		// An alias can reach a shared slot without independently resolving
		// its declaration. Such a read cannot initialize the shared value.
		if s.object == nil && w.about[object].owner != nil && id.Binding != s.name {
			return v
		}
		// Fixed methods bind at selection, not in a field of the record.
		if receiver := w.about[object].instance; receiver != nil && receiver.Supplied() {
			if row, _ := w.registrationRow(v); row != nil && row.FixedMethod {
				return v
			}
		}
		if f := w.about[v].runs; f != nil && f.node.One(syntax.PartReceiver).Valid() {
			return v
		}
	}
	// A pattern may name a project function even when the evaluated
	// object no longer supplies that declaration. Ordinary fields still
	// share the value discovered by the first read.
	if keyed {
		id := w.Identity(n.One(syntax.PartValue))
		if otherEntry(id, selected) {
			v.Unknown = true
			w.standing.supply(v, nil)
			return v
		}
		if selected.Outcome == resolve.Definite && selected.Decl == id.Decl {
			w.method(v, n.One(syntax.PartValue), object, given, selected)
		}
		if s.object == nil {
			return v
		}
	}
	w.discover(s, v)
	return v
}

// A write through an unresolved member of a joined receiver can reach
// that field in any alternative, even when the member read stays unknown.
func (w *walker) possibleMembers(v, object *graph.Value, name string) {
	var fields []*graph.Value
	for _, alternative := range object.Deps {
		record := w.pointee(alternative)
		// A record created on just one branch joins with absence elsewhere.
		if record.Kind == graph.JoinKind && len(record.Deps) == 1 {
			record = record.Deps[0]
		}
		field := w.now.env.get(w.memberSlot(record, name))
		if field == nil {
			field = w.entryOf(record, name)
		}
		if field != nil {
			fields = append(fields, field)
		}
	}
	if len(fields) > 0 {
		w.someOf[v] = w.joined(fields)
	}
}

func (e evaluation) index(n syntax.Node) *graph.Value {
	w := e.walker
	object := w.value(n.One(syntax.PartObject))
	if object == nil {
		return nil
	}
	operators{w}.skipsNull(n, object)
	given := object
	object = w.pointee(object)
	keys := w.all(n.All(syntax.PartKeys))
	if e.target != nil {
		e.target.object, e.target.keys = object, keys
	}
	if e.indexed != nil && n.One(syntax.PartKeys).Kind() != syntax.Range && w.indexedStorage(object) {
		*e.indexed = object
	}
	var held *graph.Value
	var at *slot
	var selected resolve.Identity
	name, ok := w.keyName(keys)
	if ok {
		if w.rules.MemberKeys == language.Yes {
			at, selected = stage{&w.state}.placeOf(object, name)
			w.readFrom = at
		} else {
			at = w.memberSlot(object, name)
		}
		if v := (stage{&w.state}).readSlot(at, n); v != nil {
			return v
		}
		held = w.entryOf(object, name)
		if held != nil && w.about[given].stands == nil {
			return held
		}
	}
	if held == nil {
		w.fails("index", n)
		w.fails("key", n)
		given = object
	}
	v := w.derived(n, "member", append([]*graph.Value{given}, keys...)...)
	recordBindingLoss(&w.state, v, selected)
	v.IndexAccess = true
	v.NeedsKey = slices.Contains(w.rules.FailureOperations, "key")
	doubt(v, object)
	if k := n.One(syntax.PartKeys); object.Ambient && len(keys) > 0 && k.Kind() == syntax.Range && k.One(syntax.PartFrom).Valid() && len(keys[0].Args) > 0 {
		known := w.about[v]
		from, ok := w.whole(keys[0].Args[0])
		known.anySize = ok && from > 0
		w.about[v] = known
	}
	if held != nil {
		return standsFor(&w.state, v, held, at)
	}
	if ok {
		w.discover(at, v)
	} else {
		wholeModuleLoss(&w.state, object)
		w.someOf[v] = w.selectedMembers(n, object, keys)
		e.project(n, object, v)
	}
	return v
}

// A write through a selected member can affect any of the alternatives.
// Retain the object fallback unless all selected slots have known contents.
func (w *walker) selectedMembers(n syntax.Node, object *graph.Value, keys []*graph.Value) *graph.Value {
	if w.rules.MemberKeys != language.Yes || len(keys) != 1 || keys[0].Kind != graph.JoinKind || len(keys[0].Deps) == 0 || len(keys[0].Deps) > maxPaths {
		return object
	}
	var held []*graph.Value
	for _, key := range keys[0].Deps {
		name, ok := w.itemKey(w.about[key].literal)
		if !ok {
			return object
		}
		at, _ := stage{&w.state}.placeOf(object, name)
		value := (stage{&w.state}).readSlot(at, n)
		if value == nil {
			return object
		}
		held = append(held, value)
	}
	return w.joined(held)
}

// keyName names the slot of an element whose key is a literal.
func (w *walker) keyName(keys []*graph.Value) (string, bool) {
	if len(keys) != 1 {
		return "", false
	}
	return w.itemKey(w.about[keys[0]].literal)
}

func (w *walker) comprehension(n syntax.Node) *graph.Value {
	base, result := w.fork(), w.temporary()
	var over *graph.Value
	var sources []*graph.Value
	lazy := n.Attr(syntax.AttrForm) == "lazy"
	clauses := n.All(syntax.PartClauses)
	none := flow{slices.Clone(w.now.paths), base.push()}
	w.sometimes(func() {
		for _, c := range clauses {
			if c.Kind() != syntax.Loop {
				w.eval(c)
				continue
			}
			over = w.value(c.One(syntax.PartOver))
			if lazy {
				sources = append(sources, over)
			} else {
				w.requestElements(over)
			}
			if t := c.One(syntax.PartTarget); t.Valid() {
				w.bind(t, w.derived(c, "member", over))
			}
		}
		w.set(result, w.eval(n.One(syntax.PartEntry)))
	})
	each := w.now.env.get(result)
	w.now = w.join(base, none, w.now)
	v := w.derived(n, "comprehension", over, each)
	switch n.Attr(syntax.AttrForm) {
	case "lazy":
		// Clauses identify input iterators without proving result cardinality.
		if len(sources) > 0 {
			v.Cardinality = &graph.CardinalityInputs{Sources: sources}
		}
		known := w.about[v]
		known.forwards = len(sources) > 0
		w.about[v] = known
	case "list", "set":
		v.Type = "collection"
	case "map":
		v.Type = "object"
	}
	if len(clauses) == 1 && clauses[0].Kind() == syntax.Loop && over != nil {
		least, most := w.size(over)
		if form := n.Attr(syntax.AttrForm); form == "set" || form == "map" {
			least = min(1, least)
		}
		known := w.about[v]
		known.sized = &extents{least, most}
		w.about[v] = known
	}
	return v
}

func (w *walker) conversion(n syntax.Node) *graph.Value {
	value := w.value(n.One(syntax.PartValue))
	if n.Has(syntax.IsErased) {
		return value
	}
	if s := n.One(syntax.PartSpec); s.Valid() && contents(s).mayCheck {
		w.eval(s) // the form of the text is an expression too
	}
	if value == nil {
		return nil
	}
	switch n.Attr(syntax.AttrForm) {
	case "test":
		if p := n.One(syntax.PartPattern); p.Valid() {
			v := binder{w}.matches(p, value)
			w.bind(p, value)
			return v
		}
		return w.expression(n, "is", value, w.eval(n.One(syntax.PartType)))
	case "present":
		w.fails("present", n)
		return value
	case "checked":
		w.fails("convert", n)
		return value
	}
	return w.derived(n, "conversion", value)
}

// dependsOnMachine marks a name that is read, not called, whose value comes from
// the machine that runs the test, as the platform does.
func (w *state) dependsOnMachine(v *graph.Value, n syntax.Node) {
	if row := w.Row(n); row != nil && row.Effect == "ambient" {
		v.Ambient = true
	}
}
