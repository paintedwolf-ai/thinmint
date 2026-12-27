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
)

// A call needs following when storage might be shared. Updating
// another holder with certainty requires knowing that it is.
func (w *knowledge) referenceCollection(v *graph.Value) verdict {
	if v == nil || v.Kind != collectionKind && v.Kind != "id" {
		return no
	}
	kind := language.Collection
	switch w.about[v].storage {
	case noStorage:
		return no
	case unknownStorage:
		return perhaps
	case recordStorage:
		kind = language.Record
	}
	if slices.Contains(w.rules.ValueCopies, kind) {
		return no
	}
	return yes
}

// The same type determines an array's extent and what a copy shares.
func (w *state) layout(n syntax.Node) (storageKind, *extents) {
	form := n.Attr(syntax.AttrForm)
	if form == "record" {
		return recordStorage, nil
	}
	if !n.One(syntax.PartType).Valid() && (form != "" || len(w.rules.ValueCopies) == 0) {
		return collectionStorage, nil
	}
	t, pointer := resolve.CollectionShape(n, w.Identity)
	record := recordStorage
	if pointer {
		record = collectionStorage
	}
	if t.Valid() {
		switch t.Attr(syntax.AttrForm) {
		case "array":
			if n, written := resolve.ArrayBound(t, w.Constant); written {
				return record, &extents{max(0, n), n}
			}
			return record, nil
		case "record":
			return record, nil
		case "list", "map":
			return collectionStorage, nil
		case "named":
			id := w.Identity(t)
			if id.Outcome == resolve.Definite && id.Decl.Valid() && id.Decl.Kind() == syntax.Class && id.Decl.Attr(syntax.AttrForm) == "class" {
				return record, nil
			}
		}
	}
	// A type outside the tree might supply a fixed length.
	if !pointer {
		return unknownStorage, &extents{0, -1}
	}
	return collectionStorage, &extents{0, -1}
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
