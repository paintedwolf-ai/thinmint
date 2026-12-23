package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// importer is one file that imports packages whose names nothing states.
type importer struct {
	imports map[string]*decl // by path
	free    []string         // names with a member behind them that nothing else in the file explains
}

// settle finds the names of packages outside the tree. Where an unused import
// is an error, the name of each imported package stands in the file, and
// nothing else there declares it. The files that import a package often have
// only one such name in common.
func (p *Program) settle() {
	var files []*importer
	for _, f := range p.order {
		p.linking = f.path
		if f.rules.ImportPath.Used {
			if u := p.importer(f); u != nil {
				files = append(files, u)
			}
		}
	}
	p.packages = map[string]string{}
	for more := true; more; {
		more = false
		could := map[string][]string{}
		for _, u := range files {
			free := slices.DeleteFunc(slices.Clone(u.free), func(name string) bool {
				for path := range u.imports {
					if p.packages[path] == name {
						return true
					}
				}
				return false
			})
			for path := range u.imports {
				if before, ok := could[path]; ok {
					could[path] = slices.DeleteFunc(before, func(name string) bool { return !slices.Contains(free, name) })
				} else {
					could[path] = slices.Clone(free)
				}
			}
		}
		for path, names := range could {
			if len(names) == 1 && p.packages[path] == "" {
				p.packages[path] = names[0]
				more = true
			}
		}
	}
	p.answers.Clear() // those that were given without the names
	p.lines.Clear()
	p.sets.Clear()
}

// importer reads one file. It is nil if the file has no such import, or a part
// that could use one unseen.
func (p *Program) importer(f *file) *importer {
	q := p.query()
	u := &importer{imports: map[string]*decl{}}
	for _, d := range f.imports {
		if id := q.imports(f, d.from); f.namedByPath(d, id) {
			u.imports[id.Module] = d
		}
	}
	if len(u.imports) == 0 || !u.read(q, f, f.root) {
		return nil
	}
	return u
}

// namedByPath reports whether only the path of an import says what name it binds.
func (f *file) namedByPath(d *decl, id Identity) bool {
	return d.name != "" && !d.entry.Valid() && d.from.Attr(syntax.AttrForm) != "wildcard" && f.rules.ImportPath.By == language.Directory &&
		id.Outcome == External && !slices.Contains(f.rules.ImportPath.Library.Modules, id.Module)
}

func (u *importer) read(q *query, f *file, n syntax.Node) bool {
	switch n.Kind() {
	case syntax.Opaque, syntax.Loss:
		if !n.Has(syntax.IsComplete) {
			return false
		}
	case syntax.Member:
		of := n.One(syntax.PartObject)
		if of.Valid() && of.Kind() == syntax.Name && !slices.Contains(u.free, of.Name()) && u.leaves(q, f, of) {
			u.free = append(u.free, of.Name())
		}
	}
	return all(n.Children(), func(c syntax.Node) bool { return u.read(q, f, c) })
}

// leaves reports whether nothing but an import without a stated name explains a name.
func (u *importer) leaves(q *query, f *file, n syntax.Node) bool {
	id, ok := q.lookup(asking{file: f, name: n.Name(), at: n, role: f.role(n)})
	if id.Outcome == External && len(id.Members) == 0 && u.imports[id.Module] != nil {
		return true
	}
	return !ok || id.Outcome == Unknown && id.Binding == Binding{}
}
