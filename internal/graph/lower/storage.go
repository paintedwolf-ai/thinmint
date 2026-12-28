package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

type storageKind uint8

const (
	noStorage storageKind = iota
	unknownStorage
	collectionStorage
	recordStorage
	sequenceStorage // a list or a pointer to an array
	arrayStorage    // an array copied like a record
)

func (s storageKind) indexed() bool { return s == sequenceStorage || s == arrayStorage }

func (s storageKind) recordLike() bool { return s == recordStorage || s == arrayStorage }

// A call needs following when storage might be shared. Updating
// another holder with certainty requires knowing that it is.
func (w *knowledge) referenceCollection(v *graph.Value) verdict {
	if v == nil || v.Kind != collectionKind && v.Kind != "id" {
		return no
	}
	kind := language.Collection
	s := w.about[v].storage
	switch {
	case s == noStorage:
		return no
	case s == unknownStorage:
		return perhaps
	case s.recordLike():
		kind = language.Record
	}
	if slices.Contains(w.rules.ValueCopies, kind) {
		return no
	}
	return yes
}

// The same type determines a collection's slots, extent and copy semantics.
func (w *state) layout(n syntax.Node, a *about) (shape syntax.Node) {
	form := n.Attr(syntax.AttrForm)
	a.storage = collectionStorage
	if form == "list" && !n.One(syntax.PartType).Valid() {
		a.storage = sequenceStorage
		return
	}
	if form == "record" {
		a.storage = recordStorage
		return
	}
	if !n.One(syntax.PartType).Valid() && (form != "" || len(w.rules.ValueCopies) == 0) {
		return
	}
	t, pointer := resolve.CollectionShape(n, w.Identity)
	shape = t
	record, array := recordStorage, arrayStorage
	if pointer {
		record, array = collectionStorage, sequenceStorage
	}
	if t.Valid() {
		switch t.Attr(syntax.AttrForm) {
		case "array":
			a.storage = array
			if n, written := resolve.ArrayBound(t, w.Constant); written {
				a.sized = &extents{max(0, n), n}
			}
			return
		case "record":
			a.storage = record
			return
		case "list":
			a.storage = sequenceStorage
			return
		case "map":
			return
		case "named":
			id := w.Identity(t)
			if id.Outcome == resolve.Definite && id.Decl.Valid() && id.Decl.Kind() == syntax.Class && id.Decl.Attr(syntax.AttrForm) == "class" {
				a.storage = record
				return
			}
		}
	}
	// A type outside the tree might supply a fixed length.
	if !pointer {
		a.storage = unknownStorage
	}
	a.sized = &extents{0, -1}
	return
}

// Only an explicit anonymous sequence of a resolved primitive supplies a
// comparable type. Distinct named types can have the same underlying shape.
func (l *Lowerer) sequenceType(n, shape syntax.Node, length int) graph.SequenceType {
	kind := graph.SequenceType{Fixed: shape.Attr(syntax.AttrForm) == "array"}
	if kind.Fixed {
		kind.Length = length
	}
	if n.One(syntax.PartType) == shape {
		rules := shape.Tree().Surface().Rules
		id, ok := outside(l, shape.ElementType())
		if ok && len(id.Assumed) == 0 && len(id.Members) == 1 && slices.Contains(rules.ImportImplicit.Modules, id.Module) && len(rules.ValueTypes[id.FullName()]) == 1 {
			kind.Element = id.FullName()
		}
	}
	return kind
}

// madeOf is the class that a literal states, if it is in the tree.
func (w *knowledge) madeOf(n syntax.Node) *resolve.Identity {
	t := n.One(syntax.PartType)
	if !t.Valid() || !t.One(syntax.PartName).Valid() {
		return nil
	}
	id := w.names.Identity(t.One(syntax.PartName))
	if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Class {
		return nil
	}
	return &id
}

// A record with named fields can transfer each live slot separately.
// Positional literals and arrays cannot rely on field names.
func (w *knowledge) namedRecord(v *graph.Value) bool {
	a := w.about[v]
	return v != nil && v.Kind == collectionKind && !v.Unknown && a.storage == recordStorage && a.instance != nil &&
		!slices.ContainsFunc(v.Args, func(x *graph.Value) bool {
			_, _, ok := x.NamedField()
			return !ok
		})
}

// A group has two slots regardless of the number of views. A write on
// one branch must not change the backing value used on another.
type viewGroup struct {
	base slot
	lost slot
}

// Ranges need not start at zero. Keep distinct element slots for each
// projection, sharing only the history of possible writes.
func (w *ways) shareView(n syntax.Node, object, v *graph.Value) {
	if n.One(syntax.PartKeys).Kind() != syntax.Range || object.Type == graph.TextType {
		return
	}
	switch n.Attr(syntax.AttrView) {
	case "range":
	case "list":
		if !w.indexedStorage(object) {
			return
		}
	default:
		return
	}
	w.linkView(object, v)
}

func (w *ways) indexedStorage(object *graph.Value) bool {
	return w.views[object] != nil || w.about[object].storage.indexed()
}

func (w *ways) linkView(object, v *graph.Value) {
	group := w.views[object]
	if group == nil {
		w.cost.Work += 2 // one step per backing slot, shared by all projections
		if w.views == nil {
			w.views = make(map[*graph.Value]*viewGroup)
		}
		group = &viewGroup{
			base: slot{at: w.nextSlot(), first: object},
			lost: slot{at: w.nextSlot(), object: object, ofLoss: true},
		}
		w.views[object] = group
	}
	w.views[v], w.losses[v] = group, &group.lost
}

func (w *ways) viewBase(v *graph.Value) *graph.Value {
	if group := w.views[v]; group != nil && w.losses[v] == &group.lost {
		return w.now.env.get(&group.base)
	}
	return nil
}

// The first write through a projection can reach the initial elements.
// A later write may also reach aliases installed through a different view.
func (w *mutation) nestedWrite(object, by *graph.Value, target syntax.Node) {
	g := w.views[object]
	if g == nil || w.backing[g] {
		return
	}
	if w.backing == nil {
		w.backing = make(map[*viewGroup]bool)
	}
	w.backing[g] = true
	base := w.now.env.get(&g.base)
	if base == g.base.first && base.Kind == collectionKind && w.now.env.cell(&g.lost).loss == nil {
		if base != object {
			w.cost.Work += 1 + len(base.Args) + len(base.Deps) + len(w.byObject[base]) + len(w.storedBy[base])
			if w.overBudget() {
				return
			}
			for _, x := range w.heldBy(base) {
				w.given(x, by)
			}
		}
		return
	}
	if !w.now.live() {
		return
	}
	u := &graph.Unknown{
		Reason: "a write through an indexed view may change a separately held reference",
		Site:   by.Span, Call: by.Origin, Extent: graph.VariableExtent,
		Reach: []*graph.Value{g.base.first},
	}
	if target.Valid() {
		u.Site, u.Call = spanOf(target), nil
	}
	w.test.Record(u)
	w.now = w.now.uncertainContinuation()
	w.changed(nil)
}

// A write to an element can reach the backing storage through any live
// element slot, even when the element was read earlier. Follow only the
// evaluated receiver chain. Literal parents are handled by stale.
func (w *mutation) loseViews(object, by *graph.Value, target syntax.Node) bool {
	if len(w.views) == 0 {
		return false
	}
	if w.about[object].address != nil && w.someOf[object] != nil {
		w.nestedWrite(object, by, target)
	}
	for v := object; v != nil; {
		w.cost.Work += 1 + len(w.holders[v])
		if w.overBudget() {
			return false
		}
		for _, h := range w.holders[v] {
			parent := h.slot.object
			if w.views[parent] == nil || !h.live(w.now.env) {
				continue
			}
			if v.Kind == "member" {
				w.nestedWrite(parent, by, target)
			}
			if w.loseGroup(parent, by) && target.Valid() && h.root == v {
				// This is still the very element being written.
				w.set(h.slot, v)
			}
		}
		if v.Kind != "member" || len(v.Args) == 0 {
			break
		}
		if selected := w.someOf[v]; selected != nil && w.views[v] == nil {
			w.nestedWrite(selected, by, target)
			w.loseGroup(selected, by)
		}
		v = v.Args[0]
	}
	return w.loseGroup(object, by)
}

// A view can change any slot of the base, including unread literals.
func (w *mutation) loseGroup(object, by *graph.Value) bool {
	group := w.views[object]
	if group == nil {
		return false
	}
	w.loseAt(&group.lost, by)
	w.changed(&group.lost)
	base := w.viewBase(object)
	if base == nil {
		return false
	}
	loss := w.lossOf(base)
	w.loseAt(loss, by)
	w.changed(loss)
	w.renew(base, by, nothing)
	return true
}

// Revisions of a literal keep their storage after its size becomes unknown.
// Slicing a call result gives no additional reason to replace that result.
func (w *ways) revisedLiteral(v *graph.Value) bool {
	g := w.views[v]
	return g != nil && w.losses[v] != &g.lost && g.base.first.Kind == collectionKind
}

// Aliases held on every path must use the same join as the current backing
// value. The first such slot creates it in out. Rebinding breaks this proof.
func (w *merging) joinStorage(base, out *env, envs []*env, values []*graph.Value) (*graph.Value, bool) {
	g := w.views[values[0]]
	if g == nil || w.losses[values[0]] == &g.lost {
		return w.joined(values), false
	}
	for i, e := range envs {
		if e.kept(&g.base) != values[i] {
			return w.joined(values), false
		}
	}
	if current := out.cell(&g.base); current.at != base.cell(&g.base).at {
		return current.value, true
	}
	v := w.joined(values)
	w.views[v], w.losses[v] = g, w.lossOf(values[0])
	out.set(&g.base, v, w.tick())
	return v, false
}
