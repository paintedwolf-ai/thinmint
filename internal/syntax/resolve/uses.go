package resolve

import (
	"maps"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Uses lists the nodes that read or write a binding. complete is false if there
// may be others, as through a name that does not resolve.
func (p *Program) Uses(b Binding) (nodes []syntax.Node, complete bool) {
	q := p.query()
	for _, n := range p.words()[b.Name] {
		if q.identity(n).Binding == b {
			nodes = append(nodes, n)
		}
	}
	return nodes, false
}

// Leaves gives the function or lambda that a return ends. It is false if no
// function around it has the label.
func (p *Program) Leaves(exit syntax.Node) (syntax.Node, bool) {
	label := exit.Label()
	for n := exit.Parent(); n.Valid(); n = n.Parent() {
		if n.Kind() != syntax.Lambda && n.Kind() != syntax.Function {
			continue
		}
		switch {
		case label != "" && !labeled(n, label):
		case label == "" && n.Kind() == syntax.Lambda && exit.Attr(syntax.AttrLeaves) != "lambda" &&
			(exit.Attr(syntax.AttrLeaves) == "function" || n.Attr(syntax.AttrReturns) == "enclosing"):
		default:
			return n, true
		}
	}
	return syntax.Node{}, false
}

// labeled reports whether a function has a name, or a lambda a label or a call
// that takes it and has the name.
func labeled(n syntax.Node, label string) bool {
	if n.Kind() == syntax.Function {
		return n.Name() == label
	}
	if body := n.One(syntax.PartBody); body.Kind() == syntax.Block && body.Label() == label {
		return true
	}
	up := n.Parent()
	if up.Kind() == syntax.Argument {
		up = up.Parent()
	}
	switch up.Kind() {
	case syntax.Block:
		return up.Label() == label
	case syntax.Call:
		callee := up.One(syntax.PartCallee)
		return callee.Valid() && (callee.Kind() == syntax.Name || callee.Kind() == syntax.Member) && textOf(callee) == label
	}
	return false
}

// Dependencies lists every other file whose names a file can see.
func (p *Program) Dependencies(path string) []string {
	f := p.files[path]
	if f == nil {
		return nil
	}
	var out []string
	for _, other := range p.order {
		if other != f && f.sees(other) {
			out = append(out, other.path)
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
	complete = len(f.tree.Losses()) == 0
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
			if said := f.said[e.One(syntax.PartValue)]; said != nil {
				if one := q.imported(f, said); one.Outcome == Definite && one.Decl.Kind() == syntax.Module {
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
