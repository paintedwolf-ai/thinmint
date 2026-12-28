package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// standard is the name that the tree has for an export without a name.
const standard = "default"

const (
	toolsDiffer = "tools differ on what an import without a name gives here"
	unnamed     = "the value has no declaration"
)

// provides is what a file gives to those that import it by its path: what it
// states as exported, or what it puts on the object that they get.
func (q *importing) provides(f *file, name string, r role, at syntax.Node) Identity {
	return solve(q.solver, visit{file: f, name: name, role: r, at: at}, unknown(absent), func() Identity { return q.stating(f, name, r, at) })
}

func (q *importing) stating(f *file, name string, r role, at syntax.Node) Identity {
	if d := f.exports[name]; d != nil {
		return q.imported(f, d, r)
	}
	if !f.exporting() {
		return q.put(f, name, r, at)
	}
	if name == standard {
		if ds := f.top(standard); len(ds) > 0 {
			return q.naming.pick(ds, asking{file: f, name: name, at: at, role: r})
		}
		return unknown(absent) // a wildcard does not pass it on
	}
	got := q.supplied(f, f.passes, name, r, syntax.Node{})
	switch {
	case got.ok:
		return got.id
	case len(got.open) > 0, f.tree.HasLoss():
		return unknown(unsure)
	}
	return unknown(absent)
}

// exporting reports whether a file states what it exports.
func (f *file) exporting() bool {
	return len(f.exports) > 0 || len(f.passes) > 0 || len(f.top(standard)) > 0
}

// top lists what a file declares at its top for a name.
func (f *file) top(name string) []*decl {
	if own := f.scopes[f.root]; own != nil {
		return own.named(name)
	}
	return nil
}

// local is a declaration of the file that it exports under another name or its own.
func (q *importing) local(f *file, d *decl, r role) Identity {
	ds := f.final(f.root, d.name, r).ds
	if len(ds) == 0 {
		return unknown(undeclared)
	}
	return q.naming.pick(ds, asking{file: f, name: d.name, at: d.said().Parent(), role: r})
}

// stands reports whether a node is the object that a file puts its exports on,
// by either of its names.
func (f *file) stands(n syntax.Node) bool {
	rule := f.rules.ImportExports
	switch {
	case rule.Object == "" || !n.Valid():
		return false
	case n.Kind() == syntax.Name:
		up := n.Parent()
		return n.Name() == rule.Object && !(up.Valid() && up.Kind() == syntax.Member && up.One(syntax.PartName) == n) &&
			f.saidAt(n) == nil && len(inSight(f, rule.Object, n)) == 0
	case n.Kind() == syntax.Member:
		of, whole := n.One(syntax.PartObject), f.splitName(rule.Whole)
		return of.Valid() && of.Kind() == syntax.Name && of.Name() == whole[0] && n.One(syntax.PartName).Name() == whole[1] &&
			len(inSight(f, whole[0], of)) == 0
	}
	return false
}

// assigns collects what a file that states no exports puts on the object that
// others get. The names cannot be written in a source, so nothing else has them.
func (f *file) assigns() {
	rule := f.rules.ImportExports
	if rule.Object == "" || f.exporting() {
		return
	}
	add := func(d *decl, name string) *decl {
		one := d.at(f.root)
		one.kind, one.name = constant, name
		f.scope(f.root).insert(one)
		return one
	}
	for name, ds := range f.members {
		for _, d := range ds {
			switch {
			case f.stands(d.said()):
				f.whole = append(f.whole, add(d, rule.Whole))
			case f.stands(d.said().One(syntax.PartObject)):
				add(d, rule.Object+"."+name)
			}
		}
	}
	for _, d := range f.assigned[rule.Object] {
		if len(inSight(f, rule.Object, d.said())) > 0 {
			continue
		}
		if up := d.from.Parent(); f.stands(d.value()) || f.replaces(d.value()) || f.replaces(up) {
			f.joined = true
		} else {
			f.apart = true
		}
	}
}

// replaces reports whether a node gives the exports of a file another value as a whole.
func (f *file) replaces(n syntax.Node) bool {
	return n.Valid() && n.Kind() == syntax.Binding && slices.ContainsFunc(n.All(syntax.PartTargets), f.stands)
}

// gives reports whether an assignment is a part of what a file exports, and
// does not replace it from outside.
func (f *file) gives(d *decl) bool {
	return f.rules.ImportPath.By == language.Relative && d.said().Tree() == f.tree
}

// last is the value that replaced the object with the exports, or nil. ok is
// false if that depends on what runs.
func (f *file) last() (d *decl, ok bool) {
	if len(f.whole) == 0 {
		return nil, true
	}
	got := f.reaching(f.whole, syntax.Node{}, f.root, true)
	if got.maybe || len(got.ds) != 1 {
		return nil, false
	}
	one := *got.ds[0]
	for one.value().Valid() && one.value().Kind() == syntax.Binding && len(one.value().All(syntax.PartValues)) == 1 {
		one.valuePos = one.from.Tree().Position(one.value().One(syntax.PartValues))
	}
	return &one, true
}

// object is what one of the names of that object stands for in its own file.
func (q *importing) object(f *file, n syntax.Node) Identity {
	if n.Kind() == syntax.Name && (f.apart || len(f.whole) > 0 && !f.joined) {
		return unknown(reworked)
	}
	return q.handed(Identity{Outcome: Definite, Decl: f.root})
}

// handed is what loading a file gives. The module stands for the object with
// its exports, unless the file gives something else as a whole.
func (q *importing) handed(id Identity) Identity {
	if id.Outcome != Definite || id.Decl.Kind() != syntax.Module {
		return id
	}
	f := q.fileOf(id.Decl)
	d, ok := f.last()
	switch {
	case !ok:
		return unknown(several)
	case d == nil, d.value().Valid() && d.value().Kind() == syntax.Collection:
		return id
	}
	id = solve(q.solver, visit{file: f}, unknown(itsOwn), func() Identity { return q.naming.variable(f, []*decl{d}, syntax.Node{}) })
	return id
}

// put is a member of what a file without stated exports gives.
func (q *importing) put(f *file, name string, r role, at syntax.Node) Identity {
	object := f.rules.ImportExports.Object + "."
	whole, ok := f.last()
	if !ok {
		return unknown(several)
	}
	if name == standard {
		if len(f.top(object+standard)) > 0 {
			return unknown(toolsDiffer)
		}
		return q.handed(Identity{Outcome: Definite, Decl: f.root})
	}
	var ds []*decl
	for _, d := range f.top(object + name) {
		short := d.said().One(syntax.PartObject).Kind() == syntax.Name
		switch {
		case short && f.apart:
			return unknown(reworked)
		case whole != nil && (short && !f.joined || !d.elsewhere() && d.from.Span().Start < whole.from.Span().Start):
			continue // it was put on the object that nobody gets
		}
		ds = append(ds, d)
	}
	rest := func() Identity {
		if whole == nil {
			return unknown(absent)
		}
		return q.entryOf(whole.value(), name, r, at)
	}
	if len(ds) == 0 {
		return rest()
	}
	got := f.reaching(ds, syntax.Node{}, f.root, true)
	id := q.naming.variable(f, got.ds, syntax.Node{})
	if got.maybe {
		if rest().Reason != absent {
			return unknown(several)
		}
		id = id.assuming([]Assumption{{Reason: CodeRan, Name: name, At: got.ds[0].from}})
	}
	for _, w := range q.members[name] {
		if of := q.identity(w.said().One(syntax.PartObject)); !f.gives(w) && of.Outcome == Definite && of.Decl == f.root {
			id = id.rewritten([]syntax.Node{w.said()})
		}
	}
	return id
}

// entryOf is a member of a value: an entry of a collection, where the last one
// holds, or a member of what the value names.
func (q *importing) entryOf(v syntax.Node, name string, r role, at syntax.Node) Identity {
	if !v.Valid() {
		return unknown(noMembers)
	}
	if v.Kind() != syntax.Collection {
		id, ok := q.naming.nameOf(v)
		if !ok || !id.names() {
			return unknown(noMembers)
		}
		id.flags |= flagItself
		return q.memberOf(id, name, r, at)
	}
	for _, e := range slices.Backward(v.All(syntax.PartEntries)) {
		if e.Kind() != syntax.Entry {
			return unknown(unsure)
		}
		key, value := e.One(syntax.PartKey), e.One(syntax.PartValue)
		if e.Attr(syntax.AttrSpread) != "" {
			of, ok := q.naming.nameOf(value)
			if ok && of.Outcome == Definite {
				if id := q.memberOf(of, name, r, at); id.Reason != absent {
					return id
				}
				continue
			}
			if id, ok := q.listed(q.fileOf(v), of, name); ok {
				return id
			}
			return unknown(unsure)
		}
		switch {
		case !key.Valid() || key.Kind() != syntax.Literal:
			return unknown(unsure)
		case textOf(key) != name:
			continue
		case value.Kind() == syntax.Name || value.Kind() == syntax.Member:
			return q.identity(value)
		}
		if id, ok := q.naming.nameOf(value); ok {
			return id
		}
		return unknown(unnamed)
	}
	return unknown(absent)
}
