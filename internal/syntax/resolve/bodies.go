package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Functions lists the functions that can run where an expression is called. A
// method runs as the class of the object has it, which can be below the class
// that is known. complete is false if there may be others.
func (p *Program) Functions(n syntax.Node) (fns []syntax.Node, complete bool) {
	return p.query().functions(n, map[syntax.Node]bool{})
}

func (q *query) functions(n syntax.Node, seen map[syntax.Node]bool) (fns []syntax.Node, complete bool) {
	if !n.Valid() || seen[n] {
		return nil, false
	}
	seen[n] = true
	switch n.Kind() {
	case syntax.Function, syntax.Lambda:
		return []syntax.Node{n}, true
	case syntax.Name, syntax.Member:
	default:
		return nil, false
	}
	add := func(more []syntax.Node, all bool) {
		complete = complete && all
		for _, fn := range more {
			if !slices.Contains(fns, fn) {
				fns = append(fns, fn)
			}
		}
	}
	id := q.identity(n)
	if id.Outcome == Definite && id.Decl.Kind() == syntax.Function {
		fns, complete = q.bodies(n, id)
		if slices.ContainsFunc(id.Assumed, func(a Assumption) bool { return a.Reason == keeps }) {
			complete = false
		}
		for _, w := range id.Writes {
			add(q.functions(q.written(w), seen))
			complete = false // the assignment may not have run
		}
		return fns, complete
	}
	writes := q.declarations(id.Binding)
	complete = len(writes) > 0 && id.Outcome != External
	for _, w := range writes {
		add(q.functions(w.value, seen))
	}
	return fns, complete
}

// written is the value that an assignment gives to a member.
func (p *Program) written(member syntax.Node) syntax.Node {
	for _, w := range p.members[member.One(syntax.PartName).Name()] {
		if w.said == member {
			return w.value
		}
	}
	return syntax.Node{}
}

// bodies lists what runs where a node names a function.
func (q *query) bodies(n syntax.Node, id Identity) (fns []syntax.Node, complete bool) {
	f := q.fileOf(id.Decl)
	open := f.homeOf(id.Decl).Attr(syntax.AttrForm) == "interface"
	one := []syntax.Node{id.Decl}
	if f.textual() && !id.Decl.One(syntax.PartBody).Valid() && !id.Decl.Has(syntax.IsAbstract) {
		return one, false // its definition is not in the tree, or there are several
	}
	if f.rules.MemberPromotes == language.Embedded {
		if open {
			return nil, false // any type with these methods
		}
		return one, true
	}
	asks := q.fileOf(n)
	if n.Kind() != syntax.Member || !n.One(syntax.PartObject).Valid() || asks.private(id.Decl.Name()) {
		return one, true
	}
	object, name := n.One(syntax.PartObject), n.One(syntax.PartName).Name()
	class := asks.baseOf(object)
	super, of := class.Valid(), Identity{}
	if super {
		of = Identity{Outcome: Definite, Decl: class, from: current}
	} else {
		of = q.holder(object)
	}
	if of.Outcome != Definite || of.Decl.Kind() != syntax.Class || of.itself || of.from == made {
		return one, true
	}
	h := q.heirs()
	complete = !h.loose[of.Decl.Name()] && (of.from == current || f.rules.MemberOpen != language.Yes && !open)
	for _, class := range append([]syntax.Node{of.Decl}, h.of[of.Decl]...) {
		steps := q.lineage(class)
		if super {
			steps = steps[1+slices.IndexFunc(steps, func(s step) bool { return s.has(of.Decl) }):]
		}
		ds, unknown := q.search(steps, name, functionSpace, asks)
		complete = complete && len(unknown) == 0
		if asks.textual() {
			ds = slices.DeleteFunc(ds, func(d *decl) bool {
				return d.kind == function && !d.node.One(syntax.PartBody).Valid() &&
					slices.ContainsFunc(ds, func(o *decl) bool { return o != d && o.kind == function && q.sameEntity(o, d) })
			})
		}
		for _, d := range ds {
			switch {
			case d.kind != function:
				complete = false
			case !slices.Contains(fns, d.node):
				fns = append(fns, d.node)
			}
		}
	}
	return fns, complete
}

func (s step) has(class syntax.Node) bool {
	return slices.ContainsFunc(s.parts, func(p part) bool { return p.node == class })
}

// heirs holds the classes that inherit from each class of the tree.
type heirs struct {
	of    map[syntax.Node][]syntax.Node
	loose map[string]bool // the last names of the bases that are not known
}

func (p *Program) inherit() heirs {
	h := heirs{map[syntax.Node][]syntax.Node{}, map[string]bool{}}
	for _, f := range p.order {
		for _, class := range f.classes {
			for i, s := range p.query().lineage(class) {
				if len(s.parts) == 0 && s.base.Outcome == Unknown {
					h.loose[lastName(s.at)] = true
				}
				for _, one := range s.parts {
					if i > 0 {
						h.of[one.node] = append(h.of[one.node], class)
					}
				}
			}
		}
	}
	return h
}
