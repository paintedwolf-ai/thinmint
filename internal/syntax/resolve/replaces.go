package resolve

import (
	"path"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Together lists the files that can run in one program with some files: what the
// build puts together with them, and all that these load in turn. complete is
// false if there may be others.
func (p *Program) Together(paths ...string) (files map[string]bool, complete bool) {
	files, complete = map[string]bool{}, true
	todo := slices.Clone(paths)
	for _, name := range paths {
		if f := p.files[name]; f != nil && f.rules.ImportPath.By == language.Directory {
			for _, s := range p.byDir[path.Dir(name)] {
				for _, one := range s.parts {
					todo = append(todo, one.file.path)
				}
			}
			complete = complete && !slices.ContainsFunc(p.unread, func(other string) bool {
				return path.Dir(other) == path.Dir(name) && path.Ext(other) == path.Ext(name)
			})
		}
	}
	for len(todo) > 0 {
		name := todo[0]
		todo = todo[1:]
		if files[name] {
			continue
		}
		files[name] = true
		f := p.files[name]
		// A runner can load a setup file that no file names.
		complete = complete && f != nil && f.rules.ImportPath.By != language.Relative
		more, all := p.Imports(name)
		complete = complete && all
		todo = append(todo, more...)
	}
	return files, complete
}

// Unread reports whether a source file of the kind of another has no tree.
func (p *Program) Unread(like string) bool {
	return slices.ContainsFunc(p.unread, func(name string) bool { return path.Ext(name) == path.Ext(like) })
}

// Replaces reports whether a node can give something from outside the tree
// another value, by one of its full names: an assignment to it or to a member of
// it, its address, a call of it if it is a function, or its name as text, whole
// or beside the object that holds it.
func (p *Program) Replaces(n syntax.Node, names []string) bool {
	q := p.query()
	in := func(n syntax.Node, exact bool) bool {
		id := q.identity(n)
		return slices.ContainsFunc(names, func(name string) bool {
			rest, ok := id.In(name)
			return ok && (len(rest) == 0 || !exact)
		})
	}
	switch n.Kind() {
	case syntax.Literal:
		return slices.Contains(names, n.Literal().Value)
	case syntax.Name, syntax.Member:
		if n.Kind() == syntax.Name && (q.fileOf(n).said[n] != nil || q.identity(n).Binding.Scope.Valid()) {
			return false // a variable of the tree, whatever it holds
		}
		by, _ := target(n)
		return (by.Valid() || pointed(n)) && in(n, false)
	case syntax.Call:
		if callee := n.One(syntax.PartCallee); callee.Valid() && in(callee, true) {
			return true
		}
		var text []string
		var held []Identity
		for _, a := range n.All(syntax.PartArguments) {
			switch v := a.One(syntax.PartValue); {
			case !v.Valid():
			case v.Kind() == syntax.Literal:
				text = append(text, v.Literal().Value)
			case v.Kind() == syntax.Name || v.Kind() == syntax.Member:
				held = append(held, q.identity(v))
			}
		}
		for _, id := range held {
			if id.Outcome != External {
				continue
			}
			for _, member := range text {
				full := id.FullName()
				if slices.Contains(names, full) || slices.Contains(names, full+"."+member) {
					return true
				}
			}
		}
	}
	return false
}
