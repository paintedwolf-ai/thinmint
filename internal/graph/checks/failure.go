package checks

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// failure reports whether a value is a failure, or a class of failures. A call of
// a class gives an instance of it.
func (r *reader) failure(n syntax.Node) frameworks.Settled {
	of := n
	if n.Kind() == syntax.Call {
		of = n.One(syntax.PartCallee)
	}
	if r.class(of) {
		return r.derives(r.names.Identity(of), of.Tree().Surface().Rules.FailureTypes, nil)
	}
	if n.Has(syntax.IsCallable) || r.typeOf(n) != "" {
		return frameworks.Not
	}
	return frameworks.Open
}

// derives reports whether a class is one of the failure types. above has the
// classes whose bases led to it.
func (r *reader) derives(id resolve.Identity, types language.FailureTypes, above []syntax.Node) frameworks.Settled {
	if id.Outcome != resolve.Definite {
		if r.listed(id.FullName(), types) {
			return frameworks.Is
		}
		return frameworks.Open
	}
	if id.Decl.Kind() != syntax.Class || slices.Contains(above, id.Decl) {
		return frameworks.Open
	}
	out := frameworks.Not
	for _, base := range id.Decl.All(syntax.PartBases) {
		switch r.derives(r.names.Identity(base), types, append(slices.Clone(above), id.Decl)) {
		case frameworks.Is:
			return frameworks.Is
		case frameworks.Open:
			out = frameworks.Open
		}
	}
	return out
}

// listed reports whether the language or a framework lists a failure type.
func (r *reader) listed(name string, types language.FailureTypes) bool {
	if _, ok := r.set.Bases(r.surface, name); ok {
		return true
	}
	return name != "" && (name == types.Root || len(types.Parents[name]) > 0)
}
