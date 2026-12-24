package resolve

import (
	"path"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Functions lists the functions that can run where an expression is called. A
// method runs as the class of the object has it, which can be below the class
// that is known. complete is false if there may be others.
func (p *Program) Functions(n syntax.Node) (fns []syntax.Node, complete bool, assumed []Assumption) {
	q := p.query()
	fns, complete = q.functions(callTarget{at: n}, map[callTarget]bool{})
	return fns, complete, q.relied.Items()
}

type callTarget struct {
	at      syntax.Node
	through syntax.Node // exact class whose assigned method was read, if known
}

func (q *query) functions(target callTarget, seen map[callTarget]bool) (fns []syntax.Node, complete bool) {
	n := target.at
	if !n.Valid() || seen[target] {
		return nil, false
	}
	seen[target] = true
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
		fns, complete = q.bodies(n, id, target.through)
		if id.assumes(AnnotationKeeps) {
			complete = false
		}
		for _, w := range id.Writes {
			add(q.functions(q.assignedCall(n, w), seen))
			complete = false // the assignment may not have run
		}
		if n.Kind() == syntax.Member && q.fileOf(id.Decl).swaps() {
			others, known := q.replacements(n, id.Binding)
			complete = complete && known && !q.misses(q.fileOf(n))
			for _, d := range others {
				if d.kind != function {
					add(q.functions(callTarget{at: d.value}, seen))
					complete = false
				}
			}
		}
		return fns, complete
	}
	if id.Reason == wrapped {
		return nil, false // it runs what calling the object runs
	}
	writes := q.declarations(id.Binding)
	complete = len(writes) > 0 && id.Outcome != External && !q.addressed(writes[0]) && !q.misses(q.fileOf(n))
	if len(writes) > 0 {
		others, known := q.replacements(n, id.Binding)
		writes, complete = append(slices.Clone(writes), others...), complete && known
	}
	for _, w := range writes {
		add(q.functions(callTarget{at: w.gives()}, seen))
	}
	for _, w := range id.Writes {
		add(q.functions(q.assignedCall(n, w), seen))
		complete = false
	}
	return fns, complete
}

// In a write like self.run = self.work, both members belong to the same
// receiver. An exact class can see writes on its ancestors, not its siblings.
func (q *query) assignedCall(read, write syntax.Node) callTarget {
	t := callTarget{at: q.written(write)}
	if read.Kind() != syntax.Member || !read.One(syntax.PartObject).Valid() || !t.at.Valid() || t.at.Kind() != syntax.Member {
		return t
	}
	left, right := write.One(syntax.PartObject), t.at.One(syntax.PartObject)
	if !left.Valid() || !right.Valid() || left.Kind() != syntax.Name || right.Kind() != syntax.Name {
		return t
	}
	f := q.fileOf(write)
	owner := q.selfClass(f, left)
	if !owner.Valid() {
		return t
	}
	b := q.identity(left).Binding
	if b.Name == "" || b != q.identity(right).Binding {
		return t
	}
	if ds := q.declarations(b); len(ds) != 1 || ds[0].kind != parameter {
		return t
	}
	of := q.holder(read.One(syntax.PartObject))
	if of.Outcome != Definite || of.Decl.Kind() != syntax.Class || of.flags&flagItself == 0 || of.from == current || q.misses(f) {
		return t
	}
	steps := q.lineage(of.Decl)
	for _, s := range steps {
		if len(s.parts) == 0 && s.base.Outcome == Unknown {
			return t
		}
	}
	if slices.ContainsFunc(steps, func(s step) bool { return s.has(owner) }) {
		t.through = of.Decl
		for _, s := range steps {
			q.relied.Add(s.assumed...)
		}
	}
	return t
}

// gives is the function or the expression that a declaration gives its name.
func (d *decl) gives() syntax.Node {
	if d.kind == function {
		return d.node
	}
	return d.value
}

// misses reports whether a file in the language of f was not read. It could
// give any name that other files see another value.
func (p *Program) misses(f *file) bool {
	return slices.ContainsFunc(p.unread, func(name string) bool { return slices.Contains(f.tree.Surface().Extensions, path.Ext(name)) })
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
func (q *query) bodies(n syntax.Node, id Identity, through syntax.Node) (fns []syntax.Node, complete bool) {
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
		var flags identityFlags
		if f.static(&decl{node: id.Decl, from: id.Decl}) {
			flags = flagItself
		}
		of = Identity{Outcome: Definite, Decl: home, from: current, flags: flags}
	default:
		return one, true
	}
	if of.Outcome != Definite || of.Decl.Kind() != syntax.Class || of.flags&flagItself != 0 && of.from != current || of.from == made {
		return one, !open
	}
	h := q.heirs()
	complete = !h.loose[asks.tree.Surface()] && (of.from == current || f.rules.MemberOpen != language.Yes && !open)
	for _, class := range append([]syntax.Node{of.Decl}, h.of[of.Decl]...) {
		if through.Valid() && class != through && !slices.Contains(h.of[class], through) {
			continue
		}
		steps := q.sided(class, of.flags&flagItself != 0)
		for _, s := range steps {
			q.relied.Add(s.assumed...)
		}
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

// swaps reports whether an assignment to a member can put something else in the
// place of a method. It cannot where methods and variables have names of their own.
func (f *file) swaps() bool {
	return f.rules.MemberPromotes != language.Embedded && !slices.Contains(f.rules.ScopeSpaces, language.Function) && !slices.Contains(f.rules.ScopeSpaces, language.Method)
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
func (q *kinship) alone(class syntax.Node) bool {
	if q.listing {
		q.rely(-1)
		return false
	}
	h := q.heirs()
	return !h.loose[q.fileOf(class).tree.Surface()] && len(h.of[class]) == 0
}

func (p *Program) inherit() heirs {
	h := heirs{map[syntax.Node][]syntax.Node{}, map[*language.Surface]bool{}}
	for _, f := range p.order {
		if p.misses(f) {
			h.loose[f.tree.Surface()] = true
		}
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
