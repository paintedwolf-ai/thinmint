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
func (q *query) pick(ds []*decl, a asking) Identity {
	f := q.fileOf(ds[0].node)
	values := func(d *decl) bool { return d.holdsValue() && d.home == ds[0].home }
	switch {
	case len(ds) == 1:
		return q.declared(f, ds[0])
	case all(ds, values) && f.rules.ScopeRedeclares == language.New:
		return q.declared(f, ds[len(ds)-1])
	case all(ds, values):
		return q.variable(f, ds)
	case all(ds, func(d *decl) bool { return d.kind == class && f.open(d.node) }):
		return q.declared(f, ds[0])
	}
	if f.rules.ImportConflict.Function == language.Overloads {
		if fits := fitting(ds, a.at); len(fits) == 1 {
			return q.declared(q.fileOf(fits[0].node), fits[0])
		}
	}
	var ids []Identity
	for _, d := range live(ds, f) {
		ids = append(ids, q.declared(q.fileOf(d.node), d))
	}
	return agree(ids, several)
}

func all[T any](list []T, holds func(T) bool) bool {
	return !slices.ContainsFunc(list, func(v T) bool { return !holds(v) })
}

// live drops the declarations that a later one always replaces.
func live(ds []*decl, f *file) []*decl {
	if f.rules.ScopeRedeclares != language.Reuses {
		return ds
	}
	for i := len(ds) - 1; i > 0; i-- {
		if ds[i].home == ds[0].home && !ds[i].conditional() {
			return ds[i:]
		}
	}
	return ds
}

// conditional reports whether a declaration may not take effect in its scope.
func (d *decl) conditional() bool {
	for n := d.from.Parent(); n.Valid() && n != d.home; n = n.Parent() {
		switch n.Kind() {
		case syntax.Arm, syntax.Branch, syntax.Loop, syntax.Try, syntax.Handler:
			return true
		}
	}
	return false
}

func (d *decl) holdsValue() bool {
	return d.kind == variable || d.kind == constant || d.kind == parameter
}

// agree is the identity that all of several share.
func agree(ids []Identity, reason string) Identity {
	out := Identity{Reason: reason, Binding: ids[0].Binding}
	same := true
	for _, id := range ids {
		same = same && id.same(ids[0])
		if id.Binding != ids[0].Binding {
			out.Binding = Binding{}
		}
		if id.Decl.Valid() && !slices.Contains(out.Candidates, id.Decl) {
			out.Candidates = append(out.Candidates, id.Decl)
		}
	}
	if same || len(ids) == 1 {
		return ids[0]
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
func (q *query) declared(f *file, d *decl) Identity {
	own := Identity{Outcome: Definite, Decl: d.node, Binding: d.binding(f.rules)}
	switch d.kind {
	case imported:
		id := q.imported(f, d)
		id.Binding = own.Binding
		return id
	case class:
		if d.node.Attr(syntax.AttrForm) == "alias" {
			if id := q.identity(first(d.node.All(syntax.PartBases))); id.Outcome != Unknown {
				id.Binding = own.Binding
				return id
			}
		}
	case variable, constant, parameter:
		if f.rules.ScopeRedeclares == language.New {
			return q.variable(f, []*decl{d})
		}
		return q.variable(f, f.sameVariable(d))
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
func (q *query) writes(f *file, ds []*decl) []*decl {
	return append(slices.Clone(ds), q.assignments(f, ds[0])...)
}

// variable is the identity of a variable. One that only names something else is that.
func (q *query) variable(f *file, ds []*decl) Identity {
	own := Identity{Outcome: Definite, Decl: ds[0].node, Binding: ds[0].binding(f.rules)}
	writes := q.writes(f, ds)
	var ids []Identity
	for _, w := range writes {
		if id, ok := q.alias(w); ok {
			id.Binding = own.Binding
			ids = append(ids, id)
		}
	}
	switch len(ids) {
	case 0:
		return own
	case len(writes):
		return agree(ids, reworked)
	}
	return Identity{Reason: reworked, Binding: own.Binding, Candidates: []syntax.Node{own.Decl}}
}

// assignments lists the later assignments to a variable, in every file that
// can name it.
func (q *query) assignments(f *file, d *decl) []*decl {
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
		for _, w := range other.assigned[d.name] {
			if finds(other, w.said, d) {
				out = append(out, w)
			}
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

// inSight lists the declarations of a variable that its own file shows at a node.
func inSight(f *file, name string, n syntax.Node) []*decl {
	c := &climb{asking: asking{file: f, name: name, at: n, role: valueSpace}}
	from := n
	for s := n.Parent(); s.Valid(); from, s = s, s.Parent() {
		if s.Kind() == syntax.Class {
			continue
		}
		if ds := c.visible(s, partOf(s, from)); len(ds) > 0 {
			return ds
		}
	}
	return nil
}

// alias gives what a value names, if it does nothing but name a function, a
// type, a module or something outside the tree.
func (q *query) alias(w *decl) (Identity, bool) {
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

func (q *query) nameOf(v syntax.Node) (Identity, bool) {
	if !v.Valid() {
		return Identity{}, false
	}
	switch v.Kind() {
	case syntax.Class, syntax.Function:
		return Identity{Outcome: Definite, Decl: v}, true
	case syntax.Name, syntax.Member:
		id := q.identity(v)
		return id, id.names()
	case syntax.Call:
		return q.loaded(q.fileOf(v), v)
	}
	return Identity{}, false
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
