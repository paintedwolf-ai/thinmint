package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// mix is a type whose members a class takes in, and where they join.
type mix struct {
	how  language.Choice
	node syntax.Node
}

// mixes lists the types that the parts of a class take in, the one that is
// asked first in front.
func mixes(parts []part, how language.Choice) []syntax.Node {
	var out []syntax.Node
	for _, p := range parts {
		var call []syntax.Node // the types that one call names stay in order
		var last syntax.Node
		for _, m := range p.file.mixes[p.node] {
			if m.how != how {
				continue
			}
			if up := m.node.Parent().Parent(); up != last {
				out = append(call, out...)
				call, last = nil, up
			}
			call = append(call, m.node)
		}
		out = append(call, out...)
	}
	return out
}

// reshapes reads a call that changes the members of the class around it, by the
// rule member.calls. Any other call in a class body that names a member may
// also change it.
func (w walker) reshapes(n syntax.Node, at place) {
	callee := n.One(syntax.PartCallee)
	if !w.reopens() || !callee.Valid() {
		return
	}
	how := w.rules.MemberCalls[lastName(callee)]
	given := n.All(syntax.PartArguments)
	switch {
	case how == language.Uses:
		w.refines = true
	case how == language.Refines:
		w.late = append(w.late, func() {
			if own := w.scopes[n.One(syntax.PartBlock)]; own != nil {
				for name := range own.names {
					w.refined = append(w.refined, name)
				}
			}
		})
	case callee.Kind() == syntax.Member && !w.isSelf(callee.One(syntax.PartObject)):
		if name := lastName(callee.One(syntax.PartObject)); how == language.Class && name != "" {
			w.singles[name] = true
		}
		return
	}
	home := at.function
	if home.Kind() != syntax.Class && home.Kind() != syntax.Module || how == language.Keeps {
		return
	}
	switch how {
	case language.After, language.Before, language.Class:
		for _, g := range given {
			w.mixes[home] = append(w.mixes[home], mix{how, g.One(syntax.PartValue)})
		}
		return
	case language.Alias:
		if len(given) == 2 {
			w.makes(n, given[0], home, alias)
		}
		return
	case language.Both:
		if len(given) == 0 {
			w.late = append(w.late, func() { w.shared(home, n, nil) })
			return
		}
		w.late = append(w.late, func() { w.shared(home, n, given) })
		return
	}
	kind := map[language.Choice]declKind{
		language.Reader: field, language.Accessor: field, language.Writer: field, language.Removes: removal, language.Hides: reworks,
	}
	for _, g := range given {
		if k, ok := kind[how]; ok {
			w.makes(n, g, home, k)
		} else {
			w.makes(n, g, home, reworks)
		}
	}
}

// makes declares the member that an argument names. The writer of a name is
// another member.
func (w walker) makes(call, given, home syntax.Node, kind declKind) {
	v := given.One(syntax.PartValue)
	if v.Kind() != syntax.Literal || given.Label() != "" {
		return
	}
	name := v.Literal().Value
	if w.rules.MemberCalls[lastName(call.One(syntax.PartCallee))] == language.Writer {
		name += "="
	}
	w.file.add(&decl{kind: kind, name: name, node: v, from: call, home: home})
}

// shared marks the functions that a class also has itself: those with the
// names, or all below the call.
func (w walker) shared(home, call syntax.Node, given []syntax.Node) {
	own := w.scopes[home]
	if own == nil {
		return
	}
	for name, ds := range own.names {
		for _, d := range ds {
			if d.kind != function || given == nil && d.from.Span().Start < call.Span().End {
				continue
			}
			d.both = d.both || given == nil || slices.ContainsFunc(given, func(g syntax.Node) bool {
				v := g.One(syntax.PartValue)
				return v == d.node || v.Kind() == syntax.Literal && v.Literal().Value == name
			})
		}
	}
}

const (
	remade   = "a call in the class body may put something else in its place"
	unlisted = "a word that stands for a function which nothing declares"
)

// renamed is the function that an alias had when it was made.
func (q *reopening) renamed(f *file, d *decl) Identity {
	given := d.from.All(syntax.PartArguments)
	v := given[1].One(syntax.PartValue)
	if v.Kind() != syntax.Literal {
		return unknown(unlisted)
	}
	name := v.Literal().Value
	if d.home.Kind() != syntax.Class {
		return q.fromRoot(f, name, d.from)
	}
	return q.opened(q.kinship.sided(d.home, f.static(d)), name, d.from)
}

// static reports whether a declaration in a class belongs to the class itself
// and not to its objects.
func (f *file) static(d *decl) bool {
	if d.said.Valid() && d.said.Kind() == syntax.Member {
		return f.staticAt(d.said)
	}
	if d.from.Has(syntax.IsStatic) || d.node.Has(syntax.IsStatic) {
		return true
	}
	return f.reopens() && f.inside(d.from)
}

// inside reports whether a node stands in a part that opens a class itself, or
// one object.
func (f *file) inside(n syntax.Node) bool {
	for n = n.Parent(); n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Class {
			return n.Attr(syntax.AttrForm) == "extension" && n.Has(syntax.IsStatic)
		}
	}
	return false
}

// staticAt reports whether the current object at a node is the class itself.
func (f *file) staticAt(n syntax.Node) bool {
	for n = n.Parent(); n.Valid() && n.Kind() != syntax.Module; n = n.Parent() {
		switch n.Kind() {
		case syntax.Function:
			return n.Has(syntax.IsStatic) || f.reopens() && f.inside(n)
		case syntax.Field:
			return n.Has(syntax.IsStatic)
		case syntax.Class:
			return true
		}
	}
	return false
}
