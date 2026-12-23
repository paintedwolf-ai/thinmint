package resolve

import (
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// replacements lists the values, apart from those its class declares, that a member
// can have where a node reads it. The assignment can stand in a class below, in
// a base or in any file. known is false if an object that nothing identifies
// gets a member of this name.
func (q *naming) replacements(n syntax.Node, b Binding) (out []*decl, known bool) {
	if !b.Scope.Valid() || b.Scope.Kind() != syntax.Class {
		return nil, true
	}
	f := q.fileOf(b.Scope)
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

// setByName reports whether a call may give a member another value through its
// name, as setattr(shop, "LIMIT", 5) does.
func (q *naming) setByName(b Binding) bool {
	if !b.Scope.Valid() {
		return false
	}
	related := func(a, c syntax.Node) bool { return a == c || slices.Contains(q.heirs().of[a], c) }
	for _, setter := range q.fileOf(b.Scope).rules.MemberSetters {
		for _, callee := range q.words().all[setter[strings.LastIndex(setter, ".")+1:]] {
			if up := callee.Parent(); up.Kind() == syntax.Member && up.One(syntax.PartName) == callee {
				callee = up
			}
			call := callee.Parent()
			if call.Kind() != syntax.Call || call.One(syntax.PartCallee) != callee || q.identity(callee).FullName() != setter {
				continue
			}
			args := call.All(syntax.PartArguments)
			if len(args) < 2 {
				continue
			}
			key := args[1].One(syntax.PartValue)
			stated := key.Kind() == syntax.Literal && key.Literal().Complete
			if stated && key.Literal().Value != b.Name {
				continue
			}
			of := q.holder(args[0].One(syntax.PartValue))
			switch {
			case of.Outcome == Unknown:
				if stated && b.Scope.Kind() == syntax.Class {
					return true
				}
			case of.Outcome == Definite && (related(b.Scope, of.Decl) || related(of.Decl, b.Scope)):
				return true
			}
		}
	}
	return false
}
