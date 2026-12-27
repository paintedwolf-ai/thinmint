package resolve

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const (
	several  = "several declarations could be meant"
	reworked = "it is given more than one value"
)

// pick chooses among declarations that share a name and a scope.
func (q *naming) pick(ds []*decl, a asking) Identity {
	f := q.fileOf(ds[0].node)
	values := func(d *decl) bool { return d.holdsValue() && d.home == ds[0].home }
	ds = withValue(ds)
	if a.role == functionSpace && slices.Contains(f.rules.ScopeSpaces, language.Type) && slices.ContainsFunc(ds, func(d *decl) bool { return d.kind == function }) {
		ds = slices.DeleteFunc(slices.Clone(ds), func(d *decl) bool { return d.kind == class }) // it can not be called as well
	}
	switch {
	case len(ds) == 1 && f.ordered() && a.at.Valid() && ds[0].holdsValue():
		return q.variable(f, ds, a.at) // what was given before or comes later does not count here
	case len(ds) == 1:
		return q.declared(f, ds[0])
	case all(ds, values) && f.rules.ScopeRedeclares == language.New:
		return q.declared(f, ds[len(ds)-1])
	case all(ds, values):
		return q.variable(f, ds, a.at)
	case all(ds, func(d *decl) bool { return d.kind == class && f.open(d.node) }):
		return q.declared(f, ds[0])
	}
	if f.rules.ImportConflict.Function == language.Overloads {
		if fits := fitting(ds, a.at); len(fits) == 1 {
			return q.declared(q.fileOf(fits[0].node), fits[0])
		}
	}
	if !f.ordered() && slices.ContainsFunc(ds, func(d *decl) bool { return d.kind == variable }) && slices.ContainsFunc(ds, func(d *decl) bool { return d.kind == function }) {
		id := unknown(reworked)
		for _, d := range ds {
			id.Candidates = append(id.Candidates, d.node)
		}
		return id
	}
	var ids []Identity
	for _, d := range live(ds, f) {
		ids = append(ids, q.declared(q.fileOf(d.node), d))
	}
	out := agree(ids, several)
	if len(ids) > 1 && out.Outcome == Unknown && len(f.tables) == 0 && len(f.tree.Losses()) == 0 && all(ids, func(id Identity) bool {
		return id.Outcome == External && len(id.Members) == 1 && len(id.Writes) == 0 &&
			slices.Contains(f.rules.MemberSelf.Getters, id.FullName()) && len(q.members[id.Members[0]]) == 0
	}) {
		out.flags |= flagGetters
	}
	return out
}

// withValue drops a variable that is only named beside a function: it keeps the
// function. One with a value replaces it, wherever the function stands, if the
// language has functions before all else.
func withValue(ds []*decl) []*decl {
	if all(ds, func(d *decl) bool { return d.kind != function }) || all(ds, func(d *decl) bool { return d.kind != variable }) {
		return ds
	}
	named := func(d *decl) bool {
		return d.kind == variable && d.from.Kind() == syntax.Binding && len(d.from.All(syntax.PartValues)) == 0
	}
	return slices.DeleteFunc(slices.Clone(ds), named)
}

func all[T any](list []T, holds func(T) bool) bool {
	return !slices.ContainsFunc(list, func(v T) bool { return !holds(v) })
}

// live drops the declarations that a later one always replaces. Where they take
// effect in order, only those that reach the place are left already.
func live(ds []*decl, f *file) []*decl {
	if !ds[0].macro && f.rules.ScopeRedeclares != language.Reuses || f.ordered() {
		return ds
	}
	for i := len(ds) - 1; i > 0; i-- {
		if ds[i].home == ds[0].home && !ds[i].conditional(syntax.Node{}) {
			return ds[i:]
		}
	}
	return ds
}

func (d *decl) holdsValue() bool {
	return d.kind == variable || d.kind == constant || d.kind == parameter
}

// agree is the identity that all of several share.
func agree(ids []Identity, reason string) Identity {
	out := Identity{Reason: reason, Binding: ids[0].Binding}
	same := true
	for _, id := range ids {
		same = same && id.same(ids[0]) && id.LoadedValue() == ids[0].LoadedValue()
		if id.Binding != ids[0].Binding {
			out.Binding = Binding{}
		}
		if id.Decl.Valid() && !slices.Contains(out.Candidates, id.Decl) {
			out.Candidates = append(out.Candidates, id.Decl)
		}
	}
	if !same && len(ids) > 1 {
		return out
	}
	out = ids[0]
	for _, id := range ids[1:] {
		out = out.assuming(id.Assumed)
	}
	return out
}

func (id Identity) same(other Identity) bool {
	return id.Outcome != Unknown && id.Outcome == other.Outcome && id.Decl == other.Decl && (id.Outcome == Definite || id.FullName() == other.FullName())
}

// fitting lists the functions that a call at a name could reach by the number
// and the labels of its arguments.
func fitting(ds []*decl, at syntax.Node) []*decl {
	call := at.Parent()
	if call.Valid() && call.Kind() == syntax.Member {
		call = call.Parent()
	}
	if !call.Valid() || call.Kind() != syntax.Call {
		return ds
	}
	given := call.All(syntax.PartArguments)
	if block := call.One(syntax.PartBlock); block.Valid() {
		given = append(slices.Clone(given), block)
	}
	var out []*decl
	for _, d := range ds {
		if d.kind == function && accepts(d.node.All(syntax.PartParameters), given) {
			out = append(out, d)
		}
	}
	return out
}

func accepts(params, given []syntax.Node) bool {
	required, most := 0, len(params)
	for _, p := range params {
		if p.Attr(syntax.AttrVariadic) != "" {
			most = max(most, len(given))
		} else if !p.One(syntax.PartDefault).Valid() {
			required++
		}
	}
	for _, g := range given {
		if g.Kind() != syntax.Argument {
			continue
		}
		if g.Attr(syntax.AttrSpread) != "" {
			return true
		}
		if label := g.Label(); label != "" && all(params, func(p syntax.Node) bool {
			target := p.One(syntax.PartTarget)
			return p.Label() != label && (!target.Valid() || target.Name() != label)
		}) {
			return false
		}
	}
	return required <= len(given) && len(given) <= most
}

// declared is the identity that one declaration gives its name.
func (q *naming) declared(f *file, d *decl) Identity {
	own := Identity{Outcome: Definite, Decl: d.node, Binding: d.binding(f.rules)}
	switch d.kind {
	case imported:
		id := q.importing.imported(f, d)
		if len(f.tables) != 0 {
			id.flags &^= flagGetters
		}
		id.Binding = own.Binding
		return id
	case removal:
		return Identity{Reason: removed, Binding: own.Binding}
	case alias:
		return q.reopening.renamed(f, d)
	case reworks:
		return Identity{Reason: remade, Binding: own.Binding}
	case function:
		if len(q.assignments(f, d)) > 0 {
			return Identity{Reason: reworked, Binding: own.Binding, Candidates: []syntax.Node{d.node}}
		}
		if d.home.Kind() == syntax.Module && !q.stays(own) {
			own = own.rewritten(saidBy(q.outsideWrites(d.home, d.name)))
		}
		return q.marked(f, d, own)
	case class:
		if d.node.Attr(syntax.AttrForm) == "namespace" && f.rules.ImportPath.By == language.Module {
			id := q.module(d.node)
			id.Binding = own.Binding
			return id
		}
		if d.node.Attr(syntax.AttrForm) == "alias" {
			if id := q.identity(first(d.node.All(syntax.PartBases))); id.Outcome != Unknown {
				id.Binding = own.Binding
				return id
			}
		}
		return q.marked(f, d, own)
	case variable, constant, parameter:
		if f.rules.ScopeRedeclares == language.New {
			return q.variable(f, []*decl{d}, syntax.Node{})
		}
		return q.variable(f, f.sameVariable(d), syntax.Node{})
	}
	return own
}

// sameVariable lists the declarations of one variable.
func (f *file) sameVariable(d *decl) []*decl {
	var out []*decl
	if s := f.scopes[d.home]; s != nil {
		for _, other := range s.names[d.name] {
			if other.holdsValue() {
				out = append(out, other)
			}
		}
	}
	if len(out) == 0 {
		return []*decl{d}
	}
	return out
}

// writes lists every declaration of a variable and every assignment to it.
func (q *naming) writes(f *file, ds []*decl) []*decl {
	out := append(slices.Clone(ds), q.assignments(f, ds[0])...)
	if ds[0].home.Kind() == syntax.Module && ds[0].kind != constant {
		out = append(out, q.outsideWrites(ds[0].home, ds[0].name)...)
	}
	return out
}

// variable is the identity of a variable. One that only names something else is
// that. The declarations are those that a place sees, if one is given.
func (q *naming) variable(f *file, ds []*decl, at syntax.Node) Identity {
	first := ds[0]
	if at.Valid() && f.ordered() {
		first = f.sameVariable(first)[0]
	}
	own := Identity{Outcome: Definite, Decl: first.node, Binding: first.binding(f.rules)}
	writes := q.writes(f, ds)
	var ids []Identity
	for _, w := range writes {
		if id, ok := q.alias(w); ok {
			id.Binding = own.Binding
			ids = append(ids, id)
		}
	}
	switch {
	case len(ids) == 0:
		return own
	case len(ids) == len(writes) && (first.kind == constant || !q.addressed(first)):
		return agree(ids, reworked)
	}
	return Identity{Reason: reworked, Binding: own.Binding, Candidates: []syntax.Node{own.Decl}}
}

// assignments lists the later assignments to a variable, in every file that
// can name it.
func (q *naming) assignments(f *file, d *decl) []*decl {
	if f.rules.ScopeAssignment == language.Declares || d.kind == constant {
		return nil
	}
	files := []*file{f}
	if d.home == f.root {
		for _, s := range q.spaces(f) {
			if s == nil {
				continue
			}
			for _, p := range s.parts {
				if p.file != f {
					files = append(files, p.file)
				}
			}
		}
	}
	var out []*decl
	for _, other := range files {
		owned := other.owned()
		if out = append(out, owned[owner{of: d}]...); f.rules.ScopeRedeclares != language.New {
			out = append(out, owned[owner{home: d.home, name: d.name}]...)
		}
		if other.tree != d.node.Tree() {
			out = append(out, owned[owner{name: d.name}]...)
		}
	}
	return out
}

// owner is what an assignment writes: one declaration, any of that name in a
// scope, or without either a variable that its file does not declare.
type owner struct {
	of   *decl
	home syntax.Node
	name string
}

// listOwned lists the assignments of a file by the variable they write, without
// asking what the variable holds.
func (f *file) listOwned() map[owner][]*decl {
	out := map[owner][]*decl{}
	for name, ws := range f.assigned {
		for _, w := range ws {
			to := owner{name: name}
			if ds := inSight(f, name, w.said); len(ds) > 0 && f.rules.ScopeRedeclares == language.New {
				to = owner{of: ds[len(ds)-1]}
			} else if len(ds) > 0 {
				to.home = ds[0].home
			}
			out[to] = append(out[to], w)
		}
	}
	return out
}

// finds reports whether the name at a node is the variable that d declares,
// without asking what the variable holds.
func finds(f *file, n syntax.Node, d *decl) bool {
	ds := inSight(f, d.name, n)
	switch {
	case len(ds) == 0:
		return f.tree != d.node.Tree()
	case f.rules.ScopeRedeclares == language.New:
		return ds[len(ds)-1] == d
	}
	return ds[0].home == d.home
}

// inSight lists the declarations of a variable that its own file shows at a
// node. Where a scope owns its names, one belongs to it before it has a value too.
func inSight(f *file, name string, n syntax.Node) []*decl {
	c := &climb{asking: asking{file: f, name: name, at: n, role: valueSpace}, ran: len(f.rules.ScopeHoists.Owns) > 0}
	from := n
	for s := n.Parent(); s.Valid(); from, s = s, s.Parent() {
		if s.Kind() == syntax.Class {
			continue
		}
		if got := c.visible(s, partOf(s, from)); len(got.ds) > 0 {
			return got.ds
		}
		c.ran = c.ran || s.Kind() == syntax.Function || s.Kind() == syntax.Lambda
	}
	return nil
}

// alias gives what a value names, if it does nothing but name a function, a
// type, a module or something outside the tree.
func (q *naming) alias(w *decl) (Identity, bool) {
	if len(w.keys) == 0 {
		return q.nameOf(w.value)
	}
	id, ok := q.nameOf(w.whole)
	for _, k := range w.keys {
		if ok {
			id = q.memberOf(id, k, anySpace, w.said)
			ok = id.names()
		}
	}
	return id, ok
}

func (q *naming) nameOf(v syntax.Node) (Identity, bool) {
	if !v.Valid() {
		return Identity{}, false
	}
	switch v.Kind() {
	case syntax.Class, syntax.Function:
		return Identity{Outcome: Definite, Decl: v}, true
	case syntax.Name, syntax.Member:
		id := q.identity(v)
		return id, id.names() && !gives(q.fileOf(v), v, id)
	case syntax.Call:
		return q.importing.loaded(q.fileOf(v), v)
	case syntax.Binding:
		return q.nameOf(passedOn(v))
	}
	return Identity{}, false
}

// passedOn is the value that an assignment gives to the one around it, as f in
// a = b = f.
func passedOn(assignment syntax.Node) syntax.Node {
	values := assignment.All(syntax.PartValues)
	if len(values) != 1 || assignment.Attr(syntax.AttrOp) != "" {
		return syntax.Node{}
	}
	return values[0]
}

// names reports whether an identity is a thing with a name of its own, and not
// a variable.
func (id Identity) names() bool {
	switch id.Outcome {
	case External:
		return true
	case Definite:
		switch id.Decl.Kind() {
		case syntax.Function, syntax.Class, syntax.Module:
			return true
		}
	}
	return id.dir != ""
}
