package lower

import (
	"cmp"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// In some languages each place has a structure of its own. Here the places that
// got it from each other share one value until something writes to it through one
// of them. That place then gets a value of its own.

// places finds the places that expressions name, and keeps those apart that hold a
// copy.
type places struct{ *walker }

// copies says whether a place that is given a value has a copy of it. Of a value that
// is one of several it is certain if it holds for all of them.
func (w *state) copies(v *graph.Value) verdict {
	if v == nil || len(w.rules.ValueCopies) == 0 {
		return no
	}
	found, all := false, perhaps
	walk(v, func(v *graph.Value) (leadsTo []*graph.Value, more bool) {
		is, from := w.copiesOne(v)
		if len(from) > 0 {
			return from, true
		}
		if !found {
			found, all = true, is
		} else if is != all {
			all = perhaps
		}
		return nil, all != perhaps
	})
	return all
}

// copiesOne answers for one value, or names those that the answer rests on.
func (w *state) copiesOne(v *graph.Value) (is verdict, from []*graph.Value) {
	known := w.about[v]
	switch {
	case v == nil:
		return no, nil
	case known.stands != nil:
		return perhaps, []*graph.Value{known.stands}
	case known.literal != nil, known.address != nil, known.runs != nil, known.class.Valid(), v.Kind == functionKind:
		return no, nil
	case v.Kind == collectionKind:
		kind := language.Collection
		if known.record {
			kind = language.Record
		}
		return certainly(slices.Contains(w.rules.ValueCopies, kind)), nil
	case v.Kind == joinKind && len(v.Deps) > 0:
		return perhaps, v.Deps
	case known.typ.Valid():
		return w.copiesType(known.typ), nil
	case known.was != nil:
		return perhaps, []*graph.Value{known.was}
	}
	return perhaps, nil
}

// walk visits a value and those that it leads to, each of them once, however many
// ways lead there. It ends early if a visit wants no more.
func walk(from *graph.Value, visit func(*graph.Value) (leadsTo []*graph.Value, more bool)) {
	seen := map[*graph.Value]bool{from: true}
	for todo := []*graph.Value{from}; len(todo) > 0; {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		next, more := visit(v)
		if !more {
			return
		}
		for _, x := range next {
			if !seen[x] {
				seen[x] = true
				todo = append(todo, x)
			}
		}
	}
}

func certainly(is bool) verdict {
	if is {
		return yes
	}
	return no
}

// copying is what a type says of its values, and what that relies on.
type copying struct {
	is     verdict
	relies reliance
}

// copiesType says the same of a type. It depends on the source alone.
func (l *Lowerer) copiesType(t syntax.Node) verdict {
	if !t.Valid() {
		return perhaps
	}
	known, ok := l.copied.Load(t)
	if !ok {
		c := &copying{}
		c.is = l.noting(&c.relies).readCopies(t, 0)
		known, _ = l.copied.LoadOrStore(t, c)
	}
	c := known.(*copying)
	if r, ok := l.meanings.(relying); ok {
		r.add(c.relies.on...)
	}
	return c.is
}

// readCopies does the work of copiesType. What a type outside the project is, or the
// value behind an interface, is not known.
func (l *Lowerer) readCopies(t syntax.Node, depth int) verdict {
	if !t.Valid() || depth > maxDepth {
		return perhaps
	}
	copied := t.Tree().Surface().Rules.ValueCopies
	if t.Kind() == syntax.Type {
		switch t.Attr(syntax.AttrForm) {
		case "record", "array":
			return certainly(slices.Contains(copied, language.Record))
		case "list", "map":
			return certainly(slices.Contains(copied, language.Collection))
		case "pointer", "function", "channel", "reference":
			return no
		case "", "named":
		default:
			return perhaps
		}
		t = t.One(syntax.PartName)
	}
	if !t.Valid() {
		return perhaps
	}
	id := l.Identity(t)
	if id.Outcome == resolve.Definite && id.Decl.Kind() == syntax.Class {
		if under := id.Decl.One(syntax.PartUnderlying); under.Valid() {
			return l.readCopies(under, depth+1)
		}
		if id.Decl.Attr(syntax.AttrForm) == "class" {
			return certainly(slices.Contains(copied, language.Record))
		}
		return perhaps
	}
	if len(t.Tree().Surface().Rules.ValueTypes[id.FullName()]) > 0 {
		return no // nothing can write into it
	}
	return perhaps
}

// stated notes the type that the source gives for a value, if none is known.
func (w *state) stated(v *graph.Value, t syntax.Node) {
	if v == nil || !t.Valid() || len(w.rules.ValueCopies) == 0 {
		return
	}
	if known := w.about[v]; !known.typ.Valid() && w.copiesType(t) != perhaps {
		known.typ = t
		w.about[v] = known
	}
}

// typeOfLiteral is the type of a collection, which it states itself or leaves to
// the collection around it.
func (l *Lowerer) typeOfLiteral(n syntax.Node) syntax.Node {
	if t := n.One(syntax.PartType); t.Valid() {
		return t
	}
	entry := n.Parent()
	if !entry.Valid() || entry.Kind() != syntax.Entry || entry.Parent().Kind() != syntax.Collection {
		return syntax.Node{}
	}
	around := l.unnamed(l.typeOfLiteral(entry.Parent()))
	if !around.Valid() {
		return syntax.Node{}
	}
	if args := around.All(syntax.PartArguments); around.Attr(syntax.AttrForm) == "map" && len(args) == 2 && entry.One(syntax.PartKey) == n {
		return args[0]
	}
	return l.elementType(around)
}

// elementType is what a list, an array or a map of a type holds.
func (l *Lowerer) elementType(t syntax.Node) syntax.Node {
	t = l.unnamed(t)
	if !t.Valid() {
		return t
	}
	args := t.All(syntax.PartArguments)
	switch form := t.Attr(syntax.AttrForm); {
	case form == "map" && len(args) == 2:
		return args[1]
	case (form == "list" || form == "array") && len(args) > 0:
		return args[0]
	}
	return syntax.Node{}
}

// typeOfVariable is the type that a declaration gives a variable, or that of the
// literal it starts with.
func (l *Lowerer) typeOfVariable(decl syntax.Node) syntax.Node {
	switch decl.Kind() {
	case syntax.Parameter, syntax.Field:
		return decl.One(syntax.PartType)
	case syntax.Name:
	default:
		return syntax.Node{}
	}
	in := decl.Parent()
	if !in.Valid() || in.Kind() != syntax.Binding {
		return syntax.Node{}
	}
	if t := in.One(syntax.PartType); t.Valid() {
		return t
	}
	targets, values := in.All(syntax.PartTargets), in.All(syntax.PartValues)
	if i := slices.Index(targets, decl); i >= 0 && len(values) == len(targets) && values[i].Kind() == syntax.Collection {
		return l.typeOfLiteral(values[i])
	}
	return syntax.Node{}
}

// unnamed is the type that a named type stands for.
func (l *Lowerer) unnamed(t syntax.Node) syntax.Node {
	for range maxDepth {
		if !t.Valid() || t.Attr(syntax.AttrForm) != "named" {
			return t
		}
		id := l.Identity(t.One(syntax.PartName))
		if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Class || !id.Decl.One(syntax.PartUnderlying).Valid() {
			return t
		}
		t = id.Decl.One(syntax.PartUnderlying)
	}
	return syntax.Node{}
}

// placeAt is the slot that an expression names, if that is certain. The
// expression was evaluated before, so this only looks.
func (w places) placeAt(n syntax.Node) *slot {
	switch n.Kind() {
	case syntax.Name:
		if b := w.Identity(n).Binding; b != (resolve.Binding{}) {
			return w.slotOf(b)
		}
	case syntax.Member:
		if o := w.at(n.One(syntax.PartObject)); o != nil {
			s, _ := stage{&w.state}.placeOf(n.One(syntax.PartObject), o, n.One(syntax.PartName).Name())
			return s
		}
	case syntax.Index:
		keys := n.All(syntax.PartKeys)
		if o := w.at(n.One(syntax.PartObject)); o != nil && len(keys) == 1 {
			key := w.at(keys[0])
			if keys[0].Kind() == syntax.Literal {
				l := keys[0].Literal()
				return w.memberSlot(o, w.itemKey(l.Form, l.Value))
			}
			if name, ok := w.keyName([]*graph.Value{key}); ok {
				return w.memberSlot(o, name)
			}
		}
	case syntax.OperatorNode:
		if ops := n.Ops(); len(ops) == 1 && ops[0] == syntax.OpDereference {
			return w.leadsTo(n.All(syntax.PartOperands)[0])
		}
	}
	return nil
}

// leadsTo is where the pointer that an expression names leads.
func (w places) leadsTo(n syntax.Node) *slot {
	if s := w.placeAt(n); s != nil {
		v := w.inPlace(s)
		for v != nil && w.about[v].stands != nil {
			v = w.about[v].stands
		}
		return w.about[v].address
	}
	return nil
}

// at is the object that an expression names, through a pointer if it has one.
func (w places) at(n syntax.Node) *graph.Value {
	s := w.placeAt(n)
	if s == nil {
		return nil
	}
	v := w.inPlace(s)
	if v == nil {
		return nil
	}
	return w.pointee(v)
}

// inPlace is what a slot holds, or the element of a literal that has that place.
func (w places) inPlace(s *slot) *graph.Value {
	v := w.now.env.get(s)
	if v == nil && s.object != nil {
		v = w.entryOf(s.object, s.member)
	}
	return v
}

// writtenAt is the slot of the object that a write to n goes to: what n names, or
// where the pointer in it leads.
func (w places) writtenAt(n syntax.Node) *slot {
	if s := w.leadsTo(n); s != nil {
		return s
	}
	return w.placeAt(n)
}

// ownAt gives the object that an expression names a value that no other place
// has, and that value. Where the type is not known, or the place is not, shared
// is true if another place may have the same object.
func (w places) ownAt(n syntax.Node, object *graph.Value) (own *graph.Value, shared bool) {
	is := w.copies(object)
	if is == no {
		return object, false
	}
	s := w.writtenAt(n)
	if s != nil && s.alias {
		return object, w.hasOther(object, s)
	}
	if s != nil && is == yes {
		if up := w.wholeOf(n); up.Valid() { // the object that it is a part of comes first
			if o := w.at(up); o != nil {
				if whole, _ := w.ownAt(up, o); whole != o {
					s = w.writtenAt(n)
				}
			}
		}
	}
	if !w.hasOther(object, s) {
		return object, false
	}
	if s == nil || is == perhaps {
		return object, true
	}
	return w.separate(object, s)
}

// wholeOf is the object that a part belongs to, if a write to the part writes it.
func (w places) wholeOf(n syntax.Node) syntax.Node {
	switch n.Kind() {
	case syntax.Member, syntax.Index:
		if w.leadsTo(n) == nil {
			return n.One(syntax.PartObject)
		}
	}
	return syntax.Node{}
}

// hasOther says that an object is in a place other than s, or may be.
func (w places) hasOther(object *graph.Value, s *slot) bool {
	if s != nil && s.object == nil && w.someOf[object] != nil {
		return true // the collection that it was read from has it too
	}
	return len(w.others(object, s)) > 0 || slices.ContainsFunc(w.containers[object], func(c *graph.Value) bool {
		return (s == nil || s.object != c) && w.isHeld(c, map[*graph.Value]bool{})
	})
}

// others lists the slots other than s that have an object here, or may have it.
func (w places) others(object *graph.Value, s *slot) (out []*slot) {
	for _, v := range append([]*graph.Value{object}, w.standIns[object]...) {
		for _, h := range w.holders[v] {
			switch {
			case h.slot == s, h.slot.over(), h.slot.frame == nil && h.slot.object == nil:
			case h.root != v && h.root.Kind != joinKind, w.now.env.kept(h.slot) != h.root, slices.Contains(out, h.slot):
			default:
				out = append(out, h.slot)
			}
		}
	}
	return out
}

// separate gives a place its own value for an object that other places have too.
// If a pointer leads into the object, the others get the new value.
func (w places) separate(object *graph.Value, s *slot) (own *graph.Value, shared bool) {
	if !w.about[object].pinned {
		own = w.copyOf(object)
		w.keeps(s, own)
		return own, false
	}
	if s.object == nil && w.someOf[object] != nil || slices.ContainsFunc(w.containers[object], func(c *graph.Value) bool { return s.object != c && w.isHeld(c, map[*graph.Value]bool{}) }) {
		return object, true
	}
	other := w.copyOf(object)
	for _, o := range w.others(object, s) {
		if w.now.env.get(o).Kind == joinKind {
			return object, true
		}
	}
	for _, o := range w.others(object, s) {
		w.keeps(o, other)
	}
	return object, false
}

// keeps puts a value in a place. A literal that the place is in no longer says
// what it holds.
func (w places) keeps(s *slot, v *graph.Value) {
	if s.object != nil && s.object.Kind == collectionKind {
		binder{w.walker}.write(s.object, s.member, v)
		return
	}
	w.set(s, v)
}

// copyOf is another value that holds the same.
func (w places) copyOf(v *graph.Value) *graph.Value {
	c := *v
	c.Args, c.Deps = slices.Clone(v.Args), append(slices.Clone(v.Deps), v)
	known := w.about[v]
	known.bound, known.read, known.pinned = 0, true, false
	out := w.keep(&c)
	w.about[out] = known
	if v.Kind == collectionKind {
		all, _ := w.parts(v)
		for _, p := range all {
			if p.value != nil && w.about[p.value].literal == nil {
				w.containers[p.value] = append(w.containers[p.value], out)
			}
		}
	}
	for _, s := range slices.Clone(w.byObject[v]) {
		if held := w.now.env.get(s); held != nil {
			w.set(w.memberSlot(out, s.member), held)
		}
	}
	return out
}

// uncertain is what a place has after a write that may have gone to another.
func (w places) uncertain(v, object *graph.Value) *graph.Value {
	by := cmp.Or(v, object)
	return w.keep(&graph.Value{Span: by.Span, Kind: "id", Raw: by.Raw, Type: by.Type, Unknown: true, Deps: slices.DeleteFunc([]*graph.Value{v, object}, func(x *graph.Value) bool { return x == nil })})
}

// pointerTo is a pointer to a place that holds v.
func (w places) pointerTo(at syntax.Node, s *slot, v *graph.Value) *graph.Value {
	out := w.expression(at, symbol(syntax.OpAddress), v)
	if s == nil {
		s = w.memberSlot(out, "*")
		w.put(w.now.env, s, v)
	}
	s.frame.share()
	known := w.about[v]
	w.about[out] = about{address: s, instance: known.instance, failure: known.failure, from: known.from}
	return out
}

// pointsTo makes the result of a call a pointer to a copy of its argument, if that
// is a value and no type. In new(a) only what a name stands for tells which.
func (w places) pointsTo(at syntax.Node, v *graph.Value) {
	n, of := at.All(syntax.PartArguments)[0].One(syntax.PartValue), v.Origin.Arguments[0]
	named := n.Kind() == syntax.Type && n.Attr(syntax.AttrForm) == "named" && n.One(syntax.PartName).Valid()
	if named {
		n = n.One(syntax.PartName)
	}
	switch n.Kind() {
	case syntax.Type:
		return
	case syntax.Name, syntax.Member:
		if id := w.Identity(n); id.Outcome != resolve.Definite || id.Decl.Kind() == syntax.Class || id.Decl.Kind() == syntax.Module {
			return
		}
	}
	if named {
		of = w.value(n)
	}
	s := w.memberSlot(v, "*")
	w.put(w.now.env, s, of)
	known := w.about[v]
	known.address = s
	w.about[v] = known
}

// partFor is the place of a part of an object, for a pointer that leads there.
// From then on the object has to stay the same one.
func (w places) partFor(n syntax.Node, v *graph.Value) *slot {
	up := w.wholeOf(n)
	if !up.Valid() || w.placeAt(n) == nil {
		return nil
	}
	o := w.at(up)
	if o == nil {
		return nil
	}
	o, shared := w.ownAt(up, o)
	if shared {
		return nil
	}
	if o.Kind == collectionKind {
		spread{&w.state}.renew(o, v, entries)
		if o = w.at(up); o == nil || o.Kind == collectionKind {
			return nil
		}
	}
	s := w.placeAt(n)
	if s == nil || s.object != o {
		return nil
	}
	if w.now.env.get(s) == nil {
		w.set(s, v)
	}
	known := w.about[o]
	known.pinned = true
	w.about[o] = known
	return s
}

// receives is the object that a method gets as its receiver. A method of a
// pointer that is called on a variable gets the address of that variable, and one
// of a value gets what a pointer leads to.
func (c call) receives(fn *closure) (self *graph.Value, alias bool) {
	r := fn.node.One(syntax.PartReceiver)
	if !r.Valid() || fn.self == nil || len(c.rules.ValueCopies) == 0 {
		return fn.self, false
	}
	t := r.One(syntax.PartType)
	if !t.Valid() || t.Attr(syntax.AttrForm) != "pointer" {
		of := fn.self
		for c.about[of].stands != nil {
			of = c.about[of].stands
		}
		if c.about[of].address != nil {
			return c.pointee(of), false
		}
		return fn.self, false
	}
	on, is := places{c.walker}, c.copies(fn.self)
	if is == no {
		return fn.self, false
	}
	if callee := c.at.One(syntax.PartCallee); is == yes && callee.Valid() && callee.Kind() == syntax.Member {
		if object := callee.One(syntax.PartObject); object.Valid() && on.at(object) == fn.self {
			if s := on.writtenAt(object); s != nil {
				return on.pointerTo(object, s, fn.self), false
			}
		}
	}
	return fn.self, true
}
