package resolve

import (
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Visible lists the files whose names a file of a surface can see, by path. Its
// own files are among them.
func (p *Program) Visible(surface string) []*syntax.Tree {
	i := slices.IndexFunc(p.order, func(f *file) bool { return f.tree.Surface().Name == surface })
	if i < 0 {
		return nil
	}
	var out []*syntax.Tree
	for _, other := range p.order {
		if p.order[i].sees(other) {
			out = append(out, other.tree)
		}
	}
	return out
}

// Imports lists the files that a file loads itself, in order. complete is false
// if it may load others: an import that is not known, one that only an
// assumption places, or a call that loads what it is told to.
func (p *Program) Imports(path string) (files []string, complete bool) {
	f := p.files[path]
	if f == nil {
		return nil, false
	}
	q := p.query()
	out := map[string]bool{}
	complete = !f.tree.HasLoss()
	take := func(id Identity) {
		if id.Outcome == Definite && id.space != nil {
			for _, one := range id.space.parts {
				if !one.file.tests() && !one.file.excluded {
					out[one.file.path] = true
				}
			}
		} else if id.Outcome == Definite {
			out[q.fileOf(id.Decl).path] = true
			for _, up := range p.paths.around(f.rules.ImportPath, q.fileOf(id.Decl).path) {
				out[up] = true
			}
		}
	}
	for _, d := range f.imports {
		id := q.imports(f, d.from)
		take(id)
		complete = complete && len(id.Assumed) == 0 && (id.Outcome != Unknown || id.dir != "")
		for _, e := range d.from.All(syntax.PartNames) { // a name can be a module of the package
			if said := f.saidAt(e.One(syntax.PartValue)); said != nil {
				if one := q.imported(f, said, anySpace); one.Outcome == Definite && one.Decl.Kind() == syntax.Module {
					take(one)
				} else if id.dir != "" {
					complete = false
				}
			}
		}
	}
	for _, call := range f.loads {
		id, ok := q.loaded(f, call)
		take(id)
		complete = complete && ok && id.Outcome != Unknown && len(id.Assumed) == 0
	}
	complete = complete && !q.loadsAny(f.root)
	delete(out, f.path)
	return slices.Sorted(maps.Keys(out)), complete
}

// loadsAny reports whether a node has a call that loads whatever file it is
// told to.
func (q *query) loadsAny(n syntax.Node) bool {
	if callee := n.One(syntax.PartCallee); n.Kind() == syntax.Call && callee.Valid() {
		if id := q.identity(callee); id.Outcome == External && slices.Contains(q.fileOf(n).rules.ImportPath.Dynamic, id.FullName()) {
			return true
		}
	}
	return slices.ContainsFunc(n.Children(), q.loadsAny)
}
