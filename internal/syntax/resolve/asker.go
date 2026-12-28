package resolve

import "github.com/paintedwolf-ai/thinmint/internal/syntax"

type ask struct {
	node syntax.Node
	typ  bool
}

// visit asks what a file or a module gives for a name, or for a wildcard import.
type visit struct {
	file *file
	node syntax.Node // a module inside the file, or the import
	name string
	role role
	at   syntax.Node // the place that asks, where that can change the answer
}

// asker is what every part of the resolver has: the program, and the questions
// through which one part can lead back to another.
type asker struct {
	*Program
	*solver
	to      answerer
	listing bool        // the heirs of all classes are being listed
	relied  Assumptions // what the outermost answers assume
}

// answerer answers the questions of an asker. Only the asker calls it, so that
// the solver sees each question that may come back to itself.
type answerer interface {
	resolve(n syntax.Node) Identity
	established(n syntax.Node) Identity
	memberIn(of Identity, name string, r role, at syntax.Node) Identity
}

// once answers a question about one node.
func (q *asker) once(a ask, answer func(syntax.Node) Identity) Identity {
	if !a.node.Valid() {
		return unknown("nothing is written here")
	}
	id := solve(q.solver, a, unknown(itsOwn), func() Identity { return q.placed(answer(a.node)) })
	if len(q.runs) == 0 && id.Outcome != Unknown {
		q.relied.Add(id.Assumed...)
	}
	return id
}

func (q *asker) identity(n syntax.Node) Identity { return q.once(ask{n, false}, q.to.resolve) }

func (q *asker) typ(n syntax.Node) Identity {
	id := q.once(ask{n, true}, q.to.established)
	if id.Outcome == External {
		id.flags |= flagReceiver
	}
	return id
}

func (q *asker) memberOf(of Identity, name string, r role, at syntax.Node) Identity {
	of = q.placed(of)
	return q.placed(q.to.memberIn(of, name, r, at)).through(of, name).assuming(of.Assumed)
}

// CollectionShape follows the explicit or inherited type of a literal to
// its underlying type. A pointer shares storage but still has the shape
// of its target. Indirection belongs to this element, not its container.
func CollectionShape(n syntax.Node, identity func(syntax.Node) Identity) (t syntax.Node, indirect bool) {
	t = n.One(syntax.PartType)
	if !t.Valid() {
		entry := n.Parent()
		if !entry.Valid() || entry.Kind() != syntax.Entry || !entry.Parent().Valid() || entry.Parent().Kind() != syntax.Collection {
			return syntax.Node{}, false
		}
		outer, _ := CollectionShape(entry.Parent(), identity)
		if !outer.Valid() {
			return syntax.Node{}, false
		}
		if entry.One(syntax.PartKey) == n {
			t = outer.One(syntax.PartArguments)
		} else {
			t = outer.ElementType()
		}
	}
	return UnderlyingType(t, identity)
}

// UnderlyingType follows a declared type through named definitions and pointers.
func UnderlyingType(t syntax.Node, identity func(syntax.Node) Identity) (syntax.Node, bool) {
	indirect := false
	seen := map[syntax.Node]bool{}
	for range deepest {
		if !t.Valid() {
			return t, indirect
		}
		switch t.Attr(syntax.AttrForm) {
		case "pointer":
			indirect = true
			t = t.One(syntax.PartArguments)
		case "named":
			if seen[t] {
				return syntax.Node{}, indirect
			}
			seen[t] = true
			id := identity(t)
			indirect = indirect || id.flags&flagIndirect != 0
			if id.Outcome != Definite || !id.Decl.Valid() || id.Decl.Kind() != syntax.Class {
				return t, indirect
			}
			under := definition(id.Decl)
			if !under.Valid() {
				return t, indirect
			}
			t = under
		default:
			return t, indirect
		}
	}
	return syntax.Node{}, indirect
}

// recordType is what declares the fields of a collection: a class or the type
// of a record. It is not Valid for anything else.
func (q *asker) recordType(n syntax.Node) syntax.Node {
	if !n.One(syntax.PartType).Valid() && n.Parent().Valid() && n.Parent().One(syntax.PartKey) == n {
		return syntax.Node{}
	}
	t, pointer := CollectionShape(n, q.identity)
	if !t.Valid() || pointer {
		return syntax.Node{}
	}
	switch t.Attr(syntax.AttrForm) {
	case "record":
		return t
	case "named":
		if id := q.identity(t); id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
			return id.Decl
		}
	}
	return syntax.Node{}
}
