package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// replacements lists the values, apart from those its class declares, that a member
// can have where a node reads it. The assignment can stand in a class below, in
// a base or in any file. known is false if an object that nothing identifies
// gets a member of this name.
func (q *naming) replacements(n syntax.Node, b Binding) (out []*decl, known bool) {
	if !b.Scope.Valid() || b.Scope.Kind() != syntax.Class && b.Scope.Kind() != syntax.Module {
		return nil, true
	}
	f := q.fileOf(b.Scope)
	if b.Scope.Kind() == syntax.Module {
		return nil, f.rules.ImportPath.By != language.Package || len(q.setOnUnknown(b)) == 0 // a module is a value there
	}
	of := Identity{Outcome: Definite, Decl: b.Scope, itself: f.ordered()}
	if n.Kind() == syntax.Member {
		if of = q.holder(n.One(syntax.PartObject)); of.Outcome != Definite || of.Decl.Kind() != syntax.Class {
			of = Identity{Outcome: Definite, Decl: b.Scope}
		}
	}
	h := q.heirs()
	object := []syntax.Node{of.Decl} // the classes that it can have
	known = true
	if !of.itself && of.from != made {
		object = append(object, h.of[of.Decl]...)
		known = !h.loose[q.fileOf(of.Decl).tree.Surface()]
	}
	sees := func(class syntax.Node) bool { // the value that a class itself has
		return slices.ContainsFunc(object, func(o syntax.Node) bool { return o == class || slices.Contains(h.of[class], o) })
	}
	for _, class := range object {
		if class != b.Scope {
			out = append(out, q.kinship.own(q.partsOf(class), b.Name, valueSpace, f)...)
		}
		if of.itself {
			continue
		}
		for _, s := range q.kinship.lineage(class) {
			for _, p := range s.parts {
				if p.node != b.Scope {
					out = append(out, q.kinship.assignedTo(p, b.Name)...)
				}
			}
		}
	}
	for _, w := range q.members[b.Name] {
		on := w.said.One(syntax.PartObject)
		if !q.fileOf(w.said).sees(f) || q.kinship.selfClass(q.fileOf(w.said), on).Valid() {
			continue
		}
		switch to := q.holder(on); {
		case to.Outcome == Unknown:
			known = false
		case to.Outcome != Definite || to.Decl.Kind() != syntax.Class:
		case to.itself:
			if sees(to.Decl) && (to.Decl == b.Scope || slices.Contains(h.of[b.Scope], to.Decl)) {
				out = append(out, w)
			}
		case of.itself: // the object gets a value, and the class keeps its own
		case slices.Contains(object, to.Decl), to.from != made && sees(to.Decl):
			out = append(out, w)
		}
	}
	return out, known
}

// setOnUnknown lists the assignments of a member of this name to an object that
// nothing identifies. The object can be the module or one of the class.
func (q *naming) setOnUnknown(b Binding) []syntax.Node {
	var out []syntax.Node
	for _, w := range q.members[b.Name] {
		on := w.said.One(syntax.PartObject)
		if on.Valid() && q.fileOf(w.said).sees(q.fileOf(b.Scope)) && q.holder(on).Outcome == Unknown {
			out = append(out, w.said)
		}
	}
	return out
}

// replaceable adds to a function, a class or an import the places that may put
// something else under its name in a module or class.
func (q *naming) replaceable(f *file, id Identity) Identity {
	var at []syntax.Node
	if home := id.Binding.Scope; home.Valid() && home.Kind() == syntax.Module {
		at = saidBy(q.outsideWrites(home, id.Binding.Name))
	}
	return q.unplaced(f, id.rewritten(at))
}

// unplaced adds those that state no object that is known, or the name only as text.
func (q *naming) unplaced(f *file, id Identity) Identity {
	b := id.Binding
	var at []syntax.Node
	if b.Scope.Valid() && (b.Scope.Kind() == syntax.Module && f.rules.ImportPath.By == language.Package || b.Scope.Kind() == syntax.Class && f.swaps()) {
		at = q.setOnUnknown(b)
	}
	named, assumed := q.setByName(b, false)
	return id.rewritten(append(at, named...)).assuming(assumed)
}
