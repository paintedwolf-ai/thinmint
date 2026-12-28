package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// outsideWrites lists the assignments that reach a name of a file or class
// through that file or class, as module.name = value does.
func (q *naming) outsideWrites(home syntax.Node, name string) []*decl {
	if home.Kind() == syntax.Module && q.fileOf(home).rules.ImportPath.By == language.Relative {
		return nil // only what the file exports is replaced
	}
	return slices.DeleteFunc(slices.Clone(q.members[name]), func(w *decl) bool {
		id := q.identity(w.said().One(syntax.PartObject))
		if id.Outcome != Definite || !id.names() {
			return true
		}
		if id.space != nil && home.Kind() == syntax.Module {
			return !slices.ContainsFunc(id.space.parts, func(p part) bool { return p.node == home })
		}
		return id.Decl != home
	})
}

// Rewritten reports whether a function of the project may give a variable that
// lies outside every function another value, including through mutable shared
// storage or a pointer to the variable.
// An object that nothing identifies may be the module of the variable.
func (p *Program) Rewritten(b Binding) bool {
	q := p.query()
	if slices.ContainsFunc(q.declarations(b), func(d *decl) bool {
		return d.from.Has(syntax.IsSharedVar) || d.elsewhere() || q.addressed(d)
	}) {
		return true
	}
	return slices.ContainsFunc(q.members[b.Name], func(w *decl) bool {
		on := w.said().One(syntax.PartObject)
		if !w.elsewhere() || !on.Valid() || b.Scope.Valid() && b.Scope.Kind() != syntax.Module {
			return false
		}
		switch id := q.identity(on); {
		case id.Outcome == External:
			return !b.Scope.Valid() && id.FullName() == b.Module
		case id.names():
			return false // one that names the module is among the declarations
		}
		return q.typ(on).Outcome == Unknown
	})
}

// rewrites lists the places that give a member another value: on the module or
// class it belongs to, or on the variable that a node reads it from.
func (q *naming) rewrites(n syntax.Node, of Identity, name string) []syntax.Node {
	var out []syntax.Node
	for _, w := range q.members[name] {
		on := w.said().One(syntax.PartObject)
		if w.said() == n || !on.Valid() || of.Outcome == Definite && of.Decl.Kind() == syntax.Module && q.fileOf(of.Decl).gives(w) {
			continue
		}
		id, hit := q.identity(on), false
		class, shared := q.sharedBy(on)
		apart := q.fileOf(on).rules.MemberStatic == language.Apart
		switch {
		case shared:
			hit = of.flags&flagItself == 0 && of.Outcome == Definite && of.Decl.Kind() == syntax.Class &&
				slices.ContainsFunc(q.kinship.lineage(of.Decl), func(s step) bool { return s.has(class) })
		case apart && id.names() && of.flags&flagItself == 0 && of.Outcome == Definite && of.Decl.Kind() == syntax.Class:
			// a member of the class itself, which its objects do not have
		case !id.names():
			if n.Valid() && n.Kind() == syntax.Member && id.Binding.Name != "" {
				object := n.One(syntax.PartObject)
				hit = id.Binding == q.identity(object).Binding || q.source(on) == q.source(object)
			}
		case id.Outcome == External || of.Outcome == External:
			f := q.fileOf(on)
			hit = id.writesTo(of, f.rules.MemberSelf.Shares) && !f.capturedBefore(n, w)
		case of.Outcome == Definite && of.Decl.Kind() == syntax.Class:
			hit = slices.ContainsFunc(q.kinship.lineage(of.Decl), func(s step) bool {
				return slices.ContainsFunc(s.parts, func(p part) bool { return p.node == id.Decl })
			})
		case of.Outcome == Definite:
			hit = id.Decl == of.Decl
		}
		if hit {
			out = append(out, w.said())
		}
	}
	return out
}

// A provided value can receive members from its shared holder. Resolve the
// holder itself so assigning through an alias has the same effect.
func (id Identity) writesTo(of Identity, shares string) bool {
	if id.same(of) {
		return true
	}
	if of.flags&flagProvided == 0 || shares == "" || id.Outcome != External {
		return false
	}
	path, ok := id.In(of.Module)
	return ok && len(path) == 1 && path[0] == shares
}

// A module can capture a member before a later assignment replaces it.
// Reads inside functions may run repeatedly, even after a later write.
func (f *file) capturedBefore(read syntax.Node, w *decl) bool {
	return f.ordered() && read.Tree() == f.tree && functionAround(read) == f.root &&
		functionAround(w.from) == f.root && !w.ranBefore(read, f.root) && !shareLoop(w.from, read, f.root)
}

// stays reports whether nothing can give a name another value, because it is the
// declaration of a function or type and no variable. A variable that holds the
// function has a place of its own.
func (p *Program) stays(id Identity) bool {
	if id.Outcome != Definite || id.Decl.Kind() != syntax.Function && id.Decl.Kind() != syntax.Class {
		return false
	}
	f := p.fileOf(id.Decl)
	return f.rules.NameAssigned == language.No && f.homeOf(id.Decl) == id.Binding.Scope && id.Decl.Name() == id.Binding.Name
}

// source is the first of the variables that hold one object because each got it
// from the one before, and nothing else ever.
func (q *naming) source(n syntax.Node) Binding {
	var out Binding
	for range deepest {
		id := q.identity(n)
		if id.names() || id.Binding.Name == "" {
			break
		}
		out = id.Binding
		ds := q.declarations(out)
		if len(ds) != 1 || !ds[0].value().Valid() || ds[0].value().Kind() != syntax.Name && ds[0].value().Kind() != syntax.Member {
			break
		}
		n = ds[0].value()
	}
	return out
}

// sharedBy is the class whose objects share the members of an expression, as
// they do those of Item.prototype.
func (q *naming) sharedBy(n syntax.Node) (syntax.Node, bool) {
	name := q.fileOf(n).rules.MemberSelf.Shares
	if name == "" || n.Kind() != syntax.Member || n.One(syntax.PartName).Name() != name || !n.One(syntax.PartObject).Valid() {
		return syntax.Node{}, false
	}
	of := q.identity(n.One(syntax.PartObject))
	return of.Decl, of.Outcome == Definite && of.Decl.Kind() == syntax.Class
}

// gave reports whether an assignment is the one that gives a member the value
// that an identity stands for.
func (q *naming) gave(at syntax.Node, id Identity) bool {
	if id.Outcome == Definite && q.fileOf(id.Decl).homeOf(id.Decl) == id.Binding.Scope {
		return false
	}
	return id.Binding.Name != "" && id.Binding.Scope.Valid() && id.Binding.Scope.Kind() == syntax.Class && len(q.members[id.Binding.Name]) == 1 && q.members[id.Binding.Name][0].said() == at
}

// replaced lists the assignments to a name that every file sees, through the
// module that supplies it, as globalThis.fetch = fake does.
func (q *naming) replaced(f *file, id Identity) []syntax.Node {
	modules := f.rules.ImportImplicit.Modules
	if len(modules) != 1 || len(id.Members) != 1 {
		return nil
	}
	var out []syntax.Node
	for _, w := range q.members[id.Members[0]] {
		if on := w.said().One(syntax.PartObject); on.Valid() && on.Kind() == syntax.Name && on.Name() == modules[0] && !q.identity(on).Decl.Valid() {
			out = append(out, w.said())
		}
	}
	return out
}

func (id Identity) rewritten(at []syntax.Node) Identity {
	for _, n := range at {
		if !slices.Contains(id.Writes, n) {
			id.Writes = append(slices.Clone(id.Writes), n)
		}
	}
	return id
}

func saidBy(ds []*decl) []syntax.Node {
	var out []syntax.Node
	for _, d := range ds {
		out = append(out, d.said())
	}
	return out
}

// addressed reports whether a pointer to a variable is taken, through which
// anything could give it another value.
func (q *naming) addressed(d *decl) bool {
	index := q.words()
	return slices.ContainsFunc(index.taken(d.name), func(o occurrence) bool {
		n := index.node(o)
		if member := n.Parent(); member.Kind() == syntax.Member && member.One(syntax.PartName) == n {
			return d.home.Kind() == syntax.Module || d.home.Kind() == syntax.Class
		}
		f, own := q.fileOf(n), q.fileOf(d.node())
		return (f == own || d.home.Kind() == syntax.Module && f.sees(own)) && finds(f, n, d)
	})
}

// pointed reports whether the address of a name or of a part of it is taken.
func pointed(n syntax.Node) bool {
	up := n.Parent()
	for up.Valid() && (up.Kind() == syntax.Member || up.Kind() == syntax.Index) {
		up = up.Parent()
	}
	return up.Valid() && up.Kind() == syntax.OperatorNode && slices.Contains(up.Ops(), syntax.OpAddress)
}

// BoundReceiver recovers the object or type a method was selected on outside the
// walk. Reading its name now is safe only if neither name can be rebound.
func (p *Program) BoundReceiver(b Binding) (syntax.Node, []Assumption) {
	q := p.query()
	stable := func(name Binding) *decl {
		if !name.Scope.Valid() || name.Scope.Kind() != syntax.Module {
			return nil
		}
		ds := q.declarations(name)
		if len(ds) != 1 || q.addressed(ds[0]) {
			return nil
		}
		return ds[0]
	}
	if d := stable(b); d != nil && d.value().Valid() && d.value().Kind() == syntax.Member {
		n := d.value().One(syntax.PartObject)
		if n.Valid() && n.Kind() == syntax.Name {
			id := q.identity(n)
			if id.Outcome == Definite && (id.Decl.Kind() == syntax.Class || stable(id.Binding) != nil) {
				return n, q.relied.Items()
			}
		}
	}
	return syntax.Node{}, q.relied.Items()
}
