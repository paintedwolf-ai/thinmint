package resolve

import (
	"iter"
	"math"
	"slices"
	"strconv"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// FieldKey reports whether the entry names a field and whether that is known.
// A computed key is always evaluated. An omitted form needs the resolver's
// answer for the named or inherited type.
func FieldKey(entry syntax.Node, identity func(syntax.Node) Identity) (field, known bool) {
	if !entry.HasKeyName() {
		return false, true
	}
	if form := entry.Parent().Attr(syntax.AttrForm); form != "" {
		return form == "record", true
	}
	id := identity(entry.One(syntax.PartKey))
	if id.Outcome == Unknown && id.Binding == (Binding{}) {
		return false, false
	}
	return id.flags&flagFieldKey != 0, true
}

// PossibleKeyReads yields local bindings a bare key may read instead of
// naming a field. The key itself has no definite binding.
func (id Identity) PossibleKeyReads(identity func(syntax.Node) Identity) iter.Seq[Binding] {
	return func(yield func(Binding) bool) {
		if id.flags&flagFieldKey == 0 || id.Outcome != Unknown {
			return
		}
		for _, candidate := range id.Candidates {
			if b := identity(candidate).Binding; b != (Binding{}) && !yield(b) {
				return
			}
		}
	}
}

// key resolves the name of a field in front of a value, as in C{limit: 1}. It
// is false for a key that is an expression, as in a map.
func (q *naming) key(f *file, n syntax.Node) (Identity, bool) {
	entry := n.Parent()
	if entry.Kind() != syntax.Entry || entry.One(syntax.PartKey) != n || entry.Has(syntax.IsComputed) || entry.Parent().Kind() != syntax.Collection {
		return Identity{}, false
	}
	collection := entry.Parent()
	t, _ := CollectionShape(collection, q.identity)
	if !t.Valid() {
		// Without either an explicit form or an inherited type, this could
		// be a field label even when a local value has the same name.
		if collection.Attr(syntax.AttrForm) == "" {
			return q.possibleKey(f, n, Identity{}), true
		}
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
		return q.possibleKey(f, n, of), true
	case of.Outcome == Unknown || of.Decl.Kind() != syntax.Class:
		return q.possibleKey(f, n, Identity{}), true
	}
	ds, _ := q.kinship.own(q.partsOf(of.Decl), n.Name(), valueSpace, n)
	if ds = slices.DeleteFunc(ds, func(d *decl) bool { return d.kind != field }); len(ds) != 1 {
		return unknown(absent), true
	}
	return q.declared(q.fileOf(ds[0].node()), ds[0], valueSpace), true
}

// A bare key of an external type has to name a field if it has no other
// meaning. Otherwise preserve the possible read, including through aliases.
func (q *naming) possibleKey(f *file, n syntax.Node, of Identity) Identity {
	local, ok := q.lookup(asking{file: f, name: n.Name(), at: n, role: valueSpace})
	if !ok && of.Outcome == External {
		return of.member(n.Name())
	}
	possible := local.Candidates
	if ds := q.declarations(local.Binding); len(ds) != 0 {
		possible = []syntax.Node{ds[0].node()}
	} else if local.Decl.Valid() {
		possible = []syntax.Node{local.Decl}
	}
	return unknown("a collection key can be a field or a value", possible...)
}

// Position is a sequence index. Negative means the position is unknown.
type Position int

func IndexPosition(key *syntax.LiteralValue) Position {
	if key != nil && key.Complete && key.Form == "number" {
		if n, err := strconv.Atoi(key.Value); err == nil && n >= 0 {
			return Position(n)
		}
	}
	return -1
}

// Next follows the last position, including a written index.
func (p Position) Next() Position {
	if p < 0 || p == math.MaxInt {
		return -1
	}
	return p + 1
}

// ArrayBound distinguishes an inferred length from a written length.
// A negative written length means its value could not be established.
func ArrayBound(t syntax.Node, constant func(syntax.Node) (Constant, bool)) (length int, written bool) {
	args := t.All(syntax.PartArguments)
	if len(args) < 2 {
		return 0, false
	}
	if c, ok := constant(args[1]); ok {
		if n := IndexPosition(&c.Literal); n >= 0 && n <= math.MaxInt32 {
			return int(n), true
		}
	}
	return -1, true
}

// sequenceShape reports whether the entries belong to a typed sequence
// and whether their count agrees with any fixed bound.
func sequenceShape(n syntax.Node, count int, identity func(syntax.Node) Identity, constant func(syntax.Node) (Constant, bool)) (sequence, fits bool) {
	if !n.Valid() || n.Kind() != syntax.Collection {
		return false, true
	}
	if form := n.Attr(syntax.AttrForm); form != "" && (form != "list" || !n.One(syntax.PartType).Valid()) {
		return false, true
	}
	t, _ := CollectionShape(n, identity)
	if !t.Valid() {
		return false, false
	}
	switch t.Attr(syntax.AttrForm) {
	case "array":
		length, written := ArrayBound(t, constant)
		return true, !written || length == count
	case "list":
		return true, true
	case "map", "record":
		return false, true
	}
	return false, false
}

// IterationEntries puts a typed sequence in index order only when every
// slot is written once. Never allocate from an index or declared length.
func IterationEntries(n syntax.Node, entries []syntax.Node, identity func(syntax.Node) Identity, constant func(syntax.Node) (Constant, bool)) (ordered []syntax.Node, sequence, complete bool) {
	sequence, complete = sequenceShape(n, len(entries), identity, constant)
	if !sequence || !complete {
		return entries, sequence, complete
	}
	var at Position
	for i, entry := range entries {
		if key := entry.One(syntax.PartKey); key.Valid() {
			c, ok := constant(key)
			if !ok || c.Items != nil {
				// There is no constant index to retain, even as a sparse key.
				return nil, true, false
			}
			at = IndexPosition(&c.Literal)
		}
		if at < 0 || int(at) >= len(entries) {
			return entries, true, false
		}
		if ordered == nil && int(at) != i {
			ordered = make([]syntax.Node, len(entries))
			copy(ordered, entries[:i])
		}
		if ordered != nil {
			if ordered[at].Valid() {
				return entries, true, false
			}
			ordered[at] = entry
		}
		at = at.Next()
	}
	if ordered == nil {
		ordered = entries
	}
	return ordered, true, true
}

// Iteration reports a typed sequence and whether all items are present.
// Only dense sequences have their keys consumed when the constant is built.
func (c Constant) Iteration(identity func(syntax.Node) Identity, constant func(syntax.Node) (Constant, bool)) (sequence, complete bool) {
	sequence, fits := sequenceShape(c.At, len(c.Items), identity, constant)
	return sequence, fits && (!sequence || len(c.Keys) == 0)
}
