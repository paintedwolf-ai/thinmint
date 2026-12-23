package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// key resolves the name of a field in front of a value, as in C{limit: 1}. It
// is false for a key that is an expression, as in a map.
func (q *naming) key(f *file, n syntax.Node) (Identity, bool) {
	entry := n.Parent()
	if entry.Kind() != syntax.Entry || entry.One(syntax.PartKey) != n || entry.Parent().Kind() != syntax.Collection {
		return Identity{}, false
	}
	t := q.shape(entry.Parent())
	if !t.Valid() {
		return Identity{}, false
	}
	switch t.Attr(syntax.AttrForm) {
	case "list", "array", "map", "set":
		return Identity{}, false
	case "record":
		for _, c := range t.Children() {
			if c.Kind() == syntax.Field && c.Name() == n.Name() {
				return q.identity(c), true
			}
		}
		return unknown(absent), true
	}
	of := q.identity(t)
	switch {
	case of.Outcome == External:
		// Its type can be a record or a map. A name that means nothing else has to be a field.
		if _, ok := q.lookup(asking{file: f, name: n.Name(), at: n, role: valueSpace}); ok {
			return unknown("a key of a type outside the tree can be a field or a value"), true
		}
		return of.member(n.Name()), true
	case of.Outcome == Unknown || of.Decl.Kind() != syntax.Class:
		return unknown("the type of the collection is not known"), true
	}
	ds := q.kinship.own(q.partsOf(of.Decl), n.Name(), valueSpace, f)
	if ds = slices.DeleteFunc(ds, func(d *decl) bool { return d.kind != field }); len(ds) != 1 {
		return unknown(absent), true
	}
	return q.declared(q.fileOf(ds[0].node), ds[0]), true
}

// shape is the type of a collection, which it states itself or leaves to the
// collection around it. A named type gives what it stands for, if that is a
// list or a map.
func (q *asker) shape(n syntax.Node) syntax.Node {
	if t := n.One(syntax.PartType); t.Valid() {
		return q.underlying(t)
	}
	entry := n.Parent()
	if entry.Kind() != syntax.Entry || entry.Parent().Kind() != syntax.Collection {
		return syntax.Node{}
	}
	t := q.shape(entry.Parent())
	if !t.Valid() {
		return syntax.Node{}
	}
	args := t.All(syntax.PartArguments)
	if len(args) == 0 {
		return syntax.Node{}
	}
	if entry.One(syntax.PartKey) == n {
		return q.underlying(args[0])
	}
	return q.underlying(args[len(args)-1])
}

func (q *asker) underlying(t syntax.Node) syntax.Node {
	for range deepest {
		if t.Attr(syntax.AttrForm) == "pointer" {
			t = first(t.All(syntax.PartArguments))
		}
		if !t.Valid() || t.Attr(syntax.AttrForm) != "named" {
			return t
		}
		id := q.identity(t)
		if id.Outcome != Definite || id.Decl.Kind() != syntax.Class {
			return t
		}
		under := id.Decl.One(syntax.PartUnderlying)
		if !under.Valid() {
			return t
		}
		t = under
	}
	return t
}
