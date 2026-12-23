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
	for _, w := range id.Writes {
		add(q.functions(q.written(w), seen))
		complete = false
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
	if f.rules.MemberPromotes == language.Embedded {
		if open {
			return nil, false // any type with these methods
		}
		return one, true
	}
	asks := q.fileOf(n)
	object, name := n, id.Decl.Name()
	super, of := false, Identity{}
	switch home := f.homeOf(id.Decl); {
	case asks.private(name):
		return one, true
	case n.Kind() == syntax.Member && n.One(syntax.PartObject).Valid():
		object = n.One(syntax.PartObject)
		class := asks.baseOf(object)
		if super = class.Valid(); super {
			of = Identity{Outcome: Definite, Decl: class, from: current}
		} else {
			of = q.holder(object)
		}
	case home.Kind() == syntax.Class && home.Attr(syntax.AttrForm) != "namespace" && !slices.Contains(asks.rules.MemberSelf.Base, n.Name()):
		of = Identity{Outcome: Definite, Decl: home, from: current, itself: f.static(&decl{node: id.Decl, from: id.Decl})}
	default:
		return one, true
	}
	if of.Outcome != Definite || of.Decl.Kind() != syntax.Class || of.itself && of.from != current || of.from == made {
		return one, !open
	}
	h := q.heirs()
	complete = !h.loose[asks.tree.Surface()] && (of.from == current || f.rules.MemberOpen != language.Yes && !open)
	for _, class := range append([]syntax.Node{of.Decl}, h.of[of.Decl]...) {
		steps := q.sided(class, of.itself)
		if super {
			steps = steps[1+slices.IndexFunc(steps, func(s step) bool { return s.has(of.Decl) }):]
		}
		ds, unknown := q.search(steps, name, functionSpace, asks)
		complete = complete && len(unknown) == 0
		for _, d := range ds {
			switch {
			case d.kind != function:
				complete = false
			case !slices.Contains(fns, d.node):
				fns = append(fns, d.node)
			}
		}
	}
	if !slices.Contains(fns, id.Decl) {
		return append(fns, id.Decl), false
	}
	return fns, complete
}

func (s step) has(class syntax.Node) bool {
	return slices.ContainsFunc(s.parts, func(p part) bool { return p.node == class })
}

// heirs holds the classes that inherit from each class of the tree.
type heirs struct {
	of    map[syntax.Node][]syntax.Node
	loose map[*language.Surface]bool // whether a class has a base that is not known, which could be any class
}

// alone reports whether no class inherits from a class. While the heirs are
// being listed nobody knows, and what follows from that is not remembered.
func (q *query) alone(class syntax.Node) bool {
	if q.listing {
		q.cycle = -1
		return false
	}
	h := q.heirs()
	return !h.loose[q.fileOf(class).tree.Surface()] && len(h.of[class]) == 0
}

func (p *Program) inherit() heirs {
	h := heirs{map[syntax.Node][]syntax.Node{}, map[*language.Surface]bool{}}
	for _, f := range p.order {
		for _, class := range f.classes {
			q := p.query()
			q.listing = true
			for i, s := range q.lineage(class) {
				if len(s.parts) == 0 && s.base.Outcome == Unknown {
					h.loose[f.tree.Surface()] = true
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
