package resolve

import (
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

// Dependencies lists the files that the meaning of a file can depend on. Until
// it follows imports, that is every other file whose names the file can see.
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
