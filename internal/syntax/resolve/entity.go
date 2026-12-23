package resolve

import (
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A function can be declared many times and defined once, in another file. All
// of these are one function.

// joined chooses among the declarations of a name in a language with textual
// includes. The answer is the definition if the tree has exactly one.
func (q *query) joined(ds []*decl, a asking) Identity {
	ds = q.spread(ds, a)
	isType := func(d *decl) bool { return d.kind == class || d.kind == typeParameter }
	if all(ds, func(d *decl) bool { return isNamespace(d.node) }) {
		return q.declared(q.fileOf(ds[0].node), ds[0])
	}
	// A class can share its name with a function, which then hides it. A type can
	// only mean the class.
	if others := slices.DeleteFunc(slices.Clone(ds), func(d *decl) bool { return isType(d) != (a.role == typeSpace) }); len(others) > 0 {
		ds = others
	}
	groups := q.entities(ds)
	if len(groups) > 1 && all(ds, func(d *decl) bool { return d.kind == function }) {
		groups = slices.DeleteFunc(groups, func(g []*decl) bool { return len(fitting(g, a.at)) == 0 })
	}
	var ids []Identity
	for _, g := range groups {
		d, ok := q.definition(g, a)
		if !ok {
			return unknown(several, nodesOf(ds)...)
		}
		ids = append(ids, q.declared(q.fileOf(d.node), d))
	}
	if len(ids) == 0 {
		return unknown("no declaration takes these arguments", nodesOf(ds)...)
	}
	return agree(ids, several)
}

func nodesOf(ds []*decl) []syntax.Node {
	var out []syntax.Node
	for _, d := range ds {
		out = append(out, d.node)
	}
	return out
}

// spread puts what a using declaration names in the place of it.
func (q *query) spread(ds []*decl, a asking) []*decl {
	var out []*decl
	for _, d := range ds {
		if d.kind == imported {
			f, path := q.fileOf(d.from), d.from.One(syntax.PartPath)
			if path.Kind() == syntax.Member && !within(a.at, d.from) {
				var parts []string
				in, ok := true, true
				if object := path.One(syntax.PartObject); object.Valid() {
					parts, in, ok = q.spaceOf(f, object)
				}
				if ok && in {
					if more, _ := q.shows(view{file: f, at: d.from}, []string{f.join(parts)}, d.name, a.role); len(more) > 0 {
						out = append(out, q.spread(more, a)...)
						continue
					}
				}
			}
		}
		out = append(out, d)
	}
	return out
}

// entities groups the declarations that declare the same thing.
func (q *query) entities(ds []*decl) [][]*decl {
	var out [][]*decl
	for _, d := range ds {
		i := slices.IndexFunc(out, func(g []*decl) bool { return q.sameEntity(g[0], d) })
		if i < 0 {
			out = append(out, []*decl{d})
		} else {
			out[i] = append(out[i], d)
		}
	}
	return out
}

func (q *query) sameEntity(a, b *decl) bool {
	switch {
	case a.kind == function && b.kind == function:
		return q.spaceName(a) == q.spaceName(b) && q.sameParameters(a.node, b.node)
	case a.holdsValue() && b.holdsValue():
		return q.spaceName(a) == q.spaceName(b) && a.kind != parameter && b.kind != parameter
	}
	return a == b
}

// spaceName is the full name of what a declaration belongs to.
func (q *query) spaceName(d *decl) string {
	f := q.fileOf(d.node)
	if d.node.Kind() == syntax.Function && d.node.One(syntax.PartReceiver).Valid() {
		class, space, known := q.receiver(f, d.node)
		switch {
		case !known:
			return "?"
		case class.Valid():
			of := q.fileOf(class)
			return of.join(of.fullOf(class))
		}
		return f.join(space)
	}
	n := d.from.Parent()
	for n.Valid() && n.Kind() != syntax.Module && n.Kind() != syntax.Class {
		n = n.Parent()
	}
	return f.join(f.fullOf(n))
}

// signature lists the words of the parameter types of a function, without the
// names of the parameters and their defaults.
func (q *query) signature(fn syntax.Node) []string {
	var out []string
	if fn.Has(syntax.IsConst) {
		out = append(out, "const")
	}
	for range fn.All(syntax.PartTypeParameters) {
		out = append(out, "<>")
	}
	for _, p := range fn.All(syntax.PartParameters) {
		out = append(out, "(")
		if p.Kind() != syntax.Parameter {
			continue
		}
		tree, span := p.Tree(), p.Span()
		start, end := span.Start, span.End
		if v := p.One(syntax.PartDefault); v.Valid() {
			end = v.Span().Start
		}
		text := tree.Source(syntax.Span{Start: start, End: end})
		if name := p.One(syntax.PartTarget); name.Valid() && name.Kind() == syntax.Name && within(name, p) && name.Span().End <= end {
			text = tree.Source(syntax.Span{Start: start, End: name.Span().Start}) + " " + tree.Source(syntax.Span{Start: name.Span().End, End: end})
		}
		out = append(out, typeWords.FindAllString(strings.TrimRight(text, "= "), -1)...)
	}
	return out
}

// A name with what qualifies it is one word, and so is each sign.
var typeWords = regexp.MustCompile(`(::)?\w+(::\w+)*|\S`)

// sameParameters reports whether two functions take the same types. One can write
// a type in full and the other in short, unless the short name could mean another.
func (q *query) sameParameters(a, b syntax.Node) bool {
	return slices.EqualFunc(q.signature(a), q.signature(b), func(x, y string) bool {
		x, y = strings.TrimPrefix(x, "::"), strings.TrimPrefix(y, "::")
		if x == y {
			return true
		}
		if !strings.HasSuffix(x, "::"+y) && !strings.HasSuffix(y, "::"+x) {
			return false
		}
		spots := q.texts.names[x[strings.LastIndex(x, ":")+1:]]
		return !slices.ContainsFunc(spots, func(s *spot) bool { return s.space != spots[0].space })
	})
}

// definition is the declaration that stands for a function or variable. ok is
// false if one place sees several definitions. A program has only one, so one
// that the place always sees leaves no room for those of other builds.
func (q *query) definition(g []*decl, a asking) (*decl, bool) {
	defines := func(d *decl) bool {
		return d.node.One(syntax.PartBody).Valid() || d.kind != function && d.value.Valid()
	}
	var bodies []*decl
	for _, d := range g {
		if defines(d) {
			bodies = append(bodies, d)
		}
	}
	if len(bodies) > 1 {
		bodies = slices.DeleteFunc(bodies, func(d *decl) bool {
			maybe, _ := q.stands(q.fileOf(d.from), d.from, a.at)
			return maybe
		})
		if len(bodies) != 1 {
			return nil, false
		}
	}
	switch {
	case len(bodies) == 1:
		return bodies[0], true
	case g[0].kind != function:
		return q.given(g), true
	case g[0].node.Has(syntax.IsAbstract):
		return g[0], true
	}
	space := q.spaceName(g[0])
	for _, s := range append(slices.Clone(q.texts.names[g[0].name]), q.texts.extra[g[0].name]...) {
		if s.d.kind == function && defines(s.d) && !slices.Contains(bodies, s.d) && (!s.local || s.file == q.fileOf(g[0].node)) &&
			q.sameParameters(s.d.node, g[0].node) && q.spaceName(s.d) == space {
			bodies = append(bodies, s.d)
		}
	}
	if len(bodies) == 1 {
		return bodies[0], true
	}
	return g[0], true
}

// otherBuild holds for a second definition of a variable. No build has both.
func (f *file) otherBuild(other, d *decl) bool {
	return f.textual() && other != d && other.value.Valid() && d.value.Valid()
}

// given is the declaration in another file that gives a variable its value.
func (q *query) given(g []*decl) *decl {
	f := q.fileOf(g[0].node)
	if _, outer := f.spaceAround(g[0].home); !outer || !g[0].holdsValue() {
		return g[0]
	}
	space := q.spaceName(g[0])
	var out []*decl
	for _, s := range q.texts.names[g[0].name] {
		if s.space == space && s.d.holdsValue() && s.d.value.Valid() && !s.local && !slices.Contains(out, s.d) {
			out = append(out, s.d)
		}
	}
	if len(out) == 1 {
		return out[0]
	}
	return g[0]
}

// assignedAnywhere lists the assignments in other files to a variable outside every
// function. What does not name it for certain counts too.
func (q *query) assignedAnywhere(f *file, d *decl) []*decl {
	if _, outer := f.spaceAround(d.home); !outer {
		return nil
	}
	var out []*decl
	for _, other := range q.order {
		if other != f && other.textual() {
			for _, w := range other.assigned[d.name] {
				if finds(other, w.said, d) {
					out = append(out, w)
				}
			}
		}
	}
	for _, w := range q.members[d.name] {
		if w.said.Has(syntax.IsStatic) {
			out = append(out, w)
		}
	}
	return out
}

// unbound lists the lineage of a class without the bases that depend on a
// parameter of its template. A bare name does not look in those.
func (q *query) unbound(class syntax.Node) []step {
	params := class.All(syntax.PartTypeParameters)
	if len(params) == 0 {
		return q.lineage(class)
	}
	var names []string
	for _, p := range params {
		if target := p.One(syntax.PartTarget); target.Valid() {
			names = append(names, target.Name())
		}
	}
	var depends func(syntax.Node) bool
	depends = func(n syntax.Node) bool {
		return n.Kind() == syntax.Name && slices.Contains(names, n.Name()) || slices.ContainsFunc(n.Children(), depends)
	}
	parts := q.partsOf(class)
	steps := []step{{parts: parts, at: class}}
	for _, b := range q.bases(parts) {
		if depends(b) {
			continue
		}
		if id := q.identity(b); id.Outcome == Definite && id.Decl.Kind() == syntax.Class {
			steps = append(steps, q.lineage(id.Decl)...)
		} else {
			steps = append(steps, step{at: b, base: id, depth: 1})
		}
	}
	return lastOnly(steps)
}

// pointed is the type of what a pointer leads to. A value that no source says to
// be a pointer can be an object whose class gives another one instead.
func (q typing) pointed(v syntax.Node) Identity {
	if !q.isPointer(v) {
		return unknown("it may be an object that stands for another one")
	}
	return q.typ(v)
}

func (q typing) isPointer(v syntax.Node) bool {
	stated := func(t syntax.Node) bool { return t.Valid() && t.Attr(syntax.AttrForm) == "pointer" }
	switch v.Kind() {
	case syntax.Name, syntax.Member:
		ds := q.declarations(q.identity(v).Binding)
		return len(ds) > 0 && all(ds, func(d *decl) bool { return stated(d.typ) || !d.typ.Valid() && d.value.Valid() && q.isPointer(d.value) })
	case syntax.OperatorNode:
		return slices.Equal(v.Ops(), []syntax.Operator{syntax.OpAddress})
	case syntax.Call:
		if v.Attr(syntax.AttrForm) == "construct" {
			return v.One(syntax.PartCallee).Valid()
		}
		fn := q.identity(v)
		return fn.Outcome == Definite && fn.Decl.Kind() == syntax.Function && stated(fn.Decl.One(syntax.PartResult))
	}
	return false
}
