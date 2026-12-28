package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// origin says how a type is known, and so which class an object can have.
type origin uint8

const (
	stated  origin = iota // some source says it: any class below it, or anything where nothing checks
	current               // the object that a method runs on: its class or one below it
	made                  // the object was made here: exactly this class
)

func (id Identity) as(from origin) Identity {
	id.Binding, id.from = Binding{}, from
	return id
}

// instance is the type of the object that calling a class gives.
func (q typing) instance(f *file, class Identity) Identity {
	if class.Outcome != Definite || class.Decl.Kind() != syntax.Class {
		return class.as(made)
	}
	by := f.rules.Construct
	if by.Meta != "" {
		for _, option := range options(q.lineage(class.Decl), by.Meta) {
			meta := q.identity(option)
			switch {
			case meta.Outcome == Unknown, meta.Outcome == Definite && meta.Decl.Kind() != syntax.Class:
				return unknown("the type of the class is not known")
			case meta.Outcome == Definite:
				if fn, ok := q.method(meta.Decl, by.Maker); ok {
					return q.gives(fn, class)
				}
			}
		}
	}
	if by.Allocator != "" {
		if fn, ok := q.method(class.Decl, by.Allocator); ok {
			return q.gives(fn, class.as(made))
		}
	}
	return class.as(made)
}

// options lists the values that the classes of a lineage give to an option.
func options(steps []step, label string) []syntax.Node {
	var out []syntax.Node
	for _, s := range steps {
		for _, p := range s.parts {
			for _, a := range p.node.All(syntax.PartAnnotations) {
				for _, given := range a.All(syntax.PartInside) {
					if given.Label() == label {
						out = append(out, given.One(syntax.PartValue))
					}
				}
			}
		}
	}
	return out
}

// method is the one function that a class or a base in the tree declares under
// a name.
func (q *kinship) method(class syntax.Node, name string) (syntax.Node, bool) {
	ds, _ := q.search(q.lineage(class), name, functionSpace, class)
	if len(ds) != 1 || ds[0].kind != function {
		return syntax.Node{}, false
	}
	return ds[0].node, true
}

// gives is the type of what a method returns for an object: what it states, or
// what all of its returns give.
func (q typing) gives(fn syntax.Node, object Identity) Identity {
	if t := q.result(fn, 0); t.Outcome == Definite && t.Decl.Kind() == syntax.Class {
		return t.as(stated)
	}
	values, ok := returns(fn)
	if !ok || len(values) == 0 {
		return unknown(untyped)
	}
	var ids []Identity
	for _, v := range values {
		t := q.typ(v)
		if t.from == current && t.Outcome == Definite {
			t = object
		}
		ids = append(ids, t)
	}
	id := agree(ids, "it returns several types")
	id.Binding = Binding{}
	return id
}

// returns lists what the returns of a function give. It is false if one gives
// nothing, or if a call gives something else than what is returned.
func returns(fn syntax.Node) (values []syntax.Node, ok bool) {
	ok = !fn.Has(syntax.IsAsync) && !fn.Has(syntax.IsGenerator)
	var walk func(syntax.Node)
	walk = func(n syntax.Node) {
		switch n.Kind() {
		case syntax.Function, syntax.Lambda, syntax.Class:
			return
		case syntax.Yield:
			ok = false
		case syntax.Exit:
			if n.Attr(syntax.AttrForm) == "return" {
				v := n.One(syntax.PartValue)
				ok = ok && v.Valid()
				values = append(values, v)
			}
		}
		for _, c := range n.Children() {
			walk(c)
		}
	}
	if body := fn.One(syntax.PartBody); body.Valid() {
		walk(body)
	}
	return values, ok
}

const wrapped = "an object of a class of the project takes its place"

// marked is what the name of a function or class means where its annotations
// can put something else in its place. One in the tree is read, and calling a
// class gives an object of it, never what it was given. One outside the tree is
// assumed to give back what it marks, unless a table or the language has it.
func (q *naming) marked(f *file, d *decl, own Identity) Identity {
	if f.rules.NameReplaces != language.Yes {
		return own
	}
	annotations := d.node.All(syntax.PartAnnotations)
	kept := 0
	for _, a := range slices.Backward(annotations) {
		if a.Kind() != syntax.Annotation {
			continue
		}
		v := a.One(syntax.PartValue)
		if v.Kind() == syntax.Member && textOf(v.One(syntax.PartObject)) == d.name {
			continue // a part of the same property, as in @price.setter
		}
		id := q.identity(a)
		if id.Outcome == External && q.known(f, id) {
			continue
		}
		if id.Outcome == Definite && id.Decl.Kind() == syntax.Function && v.Kind() != syntax.Call {
			if other, ok := q.replaces(id.Decl); ok {
				if other.names() {
					other.Binding, own = own.Binding, other
				} else if id.runs() {
					kept++
				}
				continue
			}
		}
		if id.Outcome == Definite && id.Decl.Kind() == syntax.Class && v.Kind() != syntax.Call {
			own = Identity{Reason: wrapped, Binding: own.Binding, Candidates: []syntax.Node{d.node}}
			continue
		}
		own = own.assuming([]Assumption{{Reason: AnnotationKeeps, Name: d.name, At: a}})
	}
	if d.node.Kind() == syntax.Class && kept > 0 && kept == len(annotations) {
		own.flags |= flagKeptClass
	}
	return own
}

// known reports whether the language or a table describes something outside
// the tree.
func (p *Program) known(f *file, id Identity) bool {
	if slices.Contains(f.rules.ImportImplicit.Modules, id.Module) {
		return true
	}
	if p.names == nil || len(id.Members) == 0 {
		return false
	}
	of := id
	of.Members = id.Members[:len(id.Members)-1]
	found, _ := p.names.Supplies(f.tree.Surface().Name, of.FullName(), id.Members[len(id.Members)-1])
	return found
}

// replaces reads what a function that marks another gives in its place. The
// identity names nothing if it gives back its first parameter. ok is false if
// it gives something that no declaration outside of it states.
func (q *naming) replaces(fn syntax.Node) (id Identity, ok bool) {
	values, ok := returns(fn)
	if !ok || len(values) == 0 {
		return Identity{}, false
	}
	param := first(fn.All(syntax.PartParameters))
	var ids []Identity
	back := 0
	for _, v := range values {
		if v.Kind() != syntax.Name {
			return Identity{}, false
		}
		id := q.identity(v)
		if param.Valid() && id.Outcome == Definite && id.Decl == param {
			back++
			continue
		}
		if !id.names() || id.Outcome == Definite && within(id.Decl, fn) {
			return Identity{}, false
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 || back > 0 {
		return Identity{}, len(ids) == 0
	}
	id = agree(ids, several)
	return id, id.Outcome != Unknown
}
