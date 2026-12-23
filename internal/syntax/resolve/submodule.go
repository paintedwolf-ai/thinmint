package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const either = "the package gives the name to a declaration and to a module inside it"

// whole is what an import of a dotted path gives to a name of its own: the
// last part, as its package has it once the import has run.
func (q *importing) whole(f *file, imp syntax.Node) Identity {
	of := q.imports(f, imp)
	parts := f.split(imp.One(syntax.PartPath))
	if f.rules.ImportPath.By != language.Package || len(parts) < 2 || of.Outcome != Definite {
		return of
	}
	id := q.path(f, parts[0])
	for _, name := range parts[1:] {
		id = q.memberOf(id, name, anySpace, imp)
	}
	return id
}

// attribute settles what a name of a package means if the package also holds a
// module of that name. Loading the module binds the name in the package, once,
// so whichever comes last holds. id is what the package gives otherwise.
func (q *importing) attribute(f *file, name string, id Identity, at syntax.Node) Identity {
	inner := q.submodule(f, name)
	own := f.scopes[f.root]
	if inner.Outcome != Definite || own == nil {
		return id
	}
	given := own.of(f, name)
	if len(given) == 0 {
		got := q.supplied(f, own.wilds, name, anySpace, syntax.Node{})
		if !got.ok && len(got.open) == 0 {
			return id
		}
		given, id = own.wilds, got.id
		if !got.ok {
			id = unknown(unsure)
		}
	}
	if id.same(inner) {
		return id
	}
	last := given[len(given)-1].from
	after, perhaps := false, false
	for _, d := range f.imports {
		switch {
		case !q.loadsModule(f, d.from, name, inner):
		case d.from == last:
			return id
		case d.home != f.root || d.conditional(syntax.Node{}):
			perhaps = true
		case d.from.Span().Start < last.Span().Start:
			return id
		default:
			after = true
		}
	}
	asks := q.fileOf(at)
	after = after || slices.ContainsFunc(asks.imports, func(d *decl) bool {
		return d.home == asks.root && !d.conditional(syntax.Node{}) && d.from.Span().Start <= at.Span().Start && q.loadsModule(asks, d.from, name, inner)
	})
	if after && !perhaps {
		return inner
	}
	out := unknown(either, inner.Decl)
	if id.Decl.Valid() {
		out.Candidates = append(out.Candidates, id.Decl)
	}
	return out
}

// loadsModule reports whether an import loads a module of a package: it names
// the module, one inside it, or the module as a name of the package that holds
// nothing else with this name yet.
func (q *importing) loadsModule(f *file, imp syntax.Node, name string, module Identity) bool {
	id := q.imports(f, imp)
	if id.Outcome != Definite || id.Decl.Kind() != syntax.Module {
		return false
	}
	from, to := id.Decl.Tree().Path(), module.Decl.Tree().Path()
	if from == to || slices.Contains(f.rules.ImportPath.Suffixes, "/"+path.Base(to)) && strings.HasPrefix(from, path.Dir(to)+"/") {
		return true
	}
	return id.Decl == f.root && slices.ContainsFunc(imp.All(syntax.PartNames), func(e syntax.Node) bool {
		key := e.One(syntax.PartKey)
		if !key.Valid() {
			key = e.One(syntax.PartValue)
		}
		return textOf(key) == name
	})
}
