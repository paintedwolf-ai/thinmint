package resolve

import (
	"slices"
	"strings"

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
		return nil, f.rules.ImportPath.By != language.Package || !q.setOnUnknown(b) // a module is a value there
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

// setOnUnknown reports whether an object that nothing identifies gets a member
// of this name. The object can be the module.
func (q *naming) setOnUnknown(b Binding) bool {
	return slices.ContainsFunc(q.members[b.Name], func(w *decl) bool {
		on := w.said.One(syntax.PartObject)
		return on.Valid() && q.fileOf(w.said).sees(q.fileOf(b.Scope)) && q.holder(on).Outcome == Unknown
	})
}

// setByName reports whether a call may give a member another value through its
// name, as setattr(shop, "LIMIT", 5) and vars(shop)["LIMIT"] = 5 do. A call that states neither the name
// nor the object could set any member, which the answer then assumes it does not.
func (q *naming) setByName(b Binding) (set bool, assumed []Assumption) {
	if !b.Scope.Valid() || b.Scope.Kind() != syntax.Class && b.Scope.Kind() != syntax.Module {
		return false, nil
	}
	for _, setter := range q.fileOf(b.Scope).rules.MemberSetters {
		for _, n := range q.words().all[setter[strings.LastIndex(setter, ".")+1:]] {
			up := n.Parent()
			member := up.Kind() == syntax.Member && up.One(syntax.PartName) == n
			if member {
				n = up
			}
			var object, name syntax.Node
			switch {
			case !strings.Contains(setter, "."):
				if !member {
					continue
				}
				object = n.One(syntax.PartObject)
			case q.identity(n).FullName() != setter:
				continue
			default:
				object, name = setterArguments(n)
			}
			if name.Valid() && name.Kind() == syntax.Literal && name.Literal().Complete {
				if name.Literal().Value != b.Name {
					continue
				}
			} else {
				name = syntax.Node{}
			}
			of := unknown(noType)
			if object.Valid() {
				of = q.holder(object)
			}
			switch {
			case of.Outcome == Unknown && !name.Valid():
				assumed = append(assumed, Assumption{Reason: SetsElsewhere, Name: b.Name, At: n})
			case of.Outcome == Unknown, of.Outcome == Definite && q.related(of.Decl, b.Scope):
				return true, nil
			}
		}
	}
	return false, assumed
}

// setterArguments gives the object and the name that a call of a setter states.
// Neither is Valid if the setter is only passed on.
func setterArguments(setter syntax.Node) (object, name syntax.Node) {
	call := setter.Parent()
	if call.Kind() != syntax.Call || call.One(syntax.PartCallee) != setter {
		return object, name
	}
	for i, arg := range call.All(syntax.PartArguments) {
		switch {
		case arg.Attr(syntax.AttrSpread) != "":
			return object, name
		case i == 0:
			object = arg.One(syntax.PartValue)
		case i == 1:
			name = arg.One(syntax.PartValue)
		}
	}
	return object, name
}

// related reports whether two scopes are one, or one a class below the other.
func (q *naming) related(a, b syntax.Node) bool {
	return a == b || slices.Contains(q.heirs().of[a], b) || slices.Contains(q.heirs().of[b], a)
}
