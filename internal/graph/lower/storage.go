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

// The literal itself or its enclosing element type can establish what
// gets copied. An unresolved type is not evidence of shared storage.
func (w *state) storageOf(n syntax.Node) storageKind {
	form := n.Attr(syntax.AttrForm)
	if form == "record" {
		return recordStorage
	}
	t := n.One(syntax.PartType)
	if !t.Valid() {
		if form != "" || len(w.rules.ValueCopies) == 0 {
			return collectionStorage
		}
		t = w.enclosingElement(n)
	}
	t = w.unnamed(t)
	if !t.Valid() {
		return unknownStorage
	}
	switch t.Attr(syntax.AttrForm) {
	case "array", "record":
		return recordStorage
	case "list", "map", "pointer":
		return collectionStorage
	}
	if name := t.One(syntax.PartName); name.Valid() {
		id := w.Identity(name)
		if id.Outcome == resolve.Definite && id.Decl.Valid() && id.Decl.Kind() == syntax.Class && id.Decl.Attr(syntax.AttrForm) == "class" {
			return recordStorage
		}
	}
	return unknownStorage
}

func (w *state) enclosingElement(n syntax.Node) syntax.Node {
	p := n.Parent()
	if p.Valid() && p.Kind() == syntax.Entry && p.One(syntax.PartValue) == n {
		p = p.Parent()
	}
	if p.Valid() && p.Kind() == syntax.Collection {
		if t := w.unnamed(p.One(syntax.PartType)); t.Valid() {
			switch t.Attr(syntax.AttrForm) {
			case "list", "array":
				return t.One(syntax.PartArguments)
			case "map":
				if args := t.All(syntax.PartArguments); len(args) == 2 {
					return args[1]
				}
			}
		}
	}
	return syntax.Node{}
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
			return x.Kind != pairKind || len(x.Args) != 1 || x.Name == ""
		})
}
