package resolve

import (
	"path"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

const (
	byBuild  = "the build decides whether it is a macro"
	byOthers = "a file that includes this one decides whether it is a macro"
	byCopy   = "the copy in the tree behaves as the version that the table describes"
)

// event is a place that defines a macro or ends it.
type event struct {
	sighted
	outside *way // to the header outside the tree that defines it
}

// expansion says what a name is to the preprocessor. An empty one is no macro.
type expansion struct {
	id    Identity
	d     *decl // the one definition, if it is in the tree
	hit   bool
	maybe bool // the build may leave the definition out
}

// events lists what defines or ends a macro before a place, in order.
func (q *query) events(v view, name string) []event {
	var out []event
	for _, s := range q.texts.macros[name] {
		if within(v.at, s.d.from) {
			continue // a macro is not replaced in its own text
		}
		for _, one := range q.see(v, s) {
			out = append(out, event{sighted: one})
		}
	}
	if surface := v.file.tree.Surface().Name; q.bound(surface, name) {
		for _, w := range q.beyond(v) {
			if found, macro := q.names.Supplies(surface, w.last().path, name); found && macro && w.last().open == "" {
				maybe, _ := q.stands(v.file, w.steps[0].d.from, v.at)
				out = append(out, event{sighted{key: w.key(), maybe: maybe || w.maybe}, w})
			}
		}
	}
	slices.SortStableFunc(out, func(a, b event) int { return slices.Compare(a.key, b.key) })
	return out
}

// bound reports whether a table lists a macro for a header that is not in the tree.
func (q *query) bound(surface, name string) bool {
	return q.names != nil && slices.ContainsFunc(q.texts.open, func(path string) bool {
		found, macro := q.names.Supplies(surface, path, name)
		return found && macro
	})
}

// expanded finds the macro that a name is at a place. called says that a list of
// arguments follows it, without which a macro with parameters is not used.
func (q *query) expanded(v view, name string, called bool) expansion {
	if len(q.texts.macros[name]) == 0 && !q.bound(v.file.tree.Surface().Name, name) {
		return expansion{}
	}
	var ids []Identity
	var only *decl
	for _, e := range slices.Backward(q.events(v, name)) {
		ends := e.outside == nil && (e.d.kind == removal || e.d.kind == function && !called)
		if !ends {
			id := q.defined(v, e, name)
			if e.outside == nil && e.maybe && q.givable(e.spot) {
				id = unknown("the build can give the macro another text")
			}
			if len(ids) == 0 || !id.same(ids[0]) {
				ids = append(ids, id)
			}
			only = e.d0()
		}
		if e.maybe {
			continue
		}
		switch {
		case len(ids) == 0:
			return expansion{}
		case ends:
			return expansion{id: unknown(byBuild), hit: true}
		case len(ids) > 1:
			return expansion{id: agree(ids, byBuild), hit: true}
		}
		return expansion{id: ids[0], d: only, hit: true}
	}
	around := q.expandedAround(v.file, name, called)
	switch {
	case len(ids) == 0:
		return around
	case around.hit || len(ids) > 1:
		return expansion{id: unknown(byBuild), hit: true}
	}
	return expansion{id: ids[0], hit: true, maybe: true}
}

func (e event) d0() *decl {
	if e.spot == nil {
		return nil
	}
	return e.d
}

// givable reports whether a macro is only defined where nothing else defined it.
func (q *query) givable(s *spot) bool {
	for n := s.d.from; n.Valid(); n = n.Parent() {
		if n.Kind() == syntax.Arm && n != q.texts.of[s.file].guard && absentMacro(n.One(syntax.PartTest)) == s.d.name {
			return true
		}
	}
	return false
}

// expandedAround asks the files that include a file, whose macros hold in it too.
func (q *query) expandedAround(f *file, name string, called bool) expansion {
	key := visit{f, name}
	if _, busy := q.visits[key]; busy {
		return expansion{}
	}
	q.visits[key] = len(q.active)
	defer delete(q.visits, key)
	var first expansion
	for i, in := range q.texts.of[f].by {
		got := q.expanded(view{file: in.in, at: in.d.from}, name, called)
		switch {
		case i == 0:
			first = got
		case got.hit != first.hit || got.hit && !got.id.same(first.id):
			return expansion{id: unknown(byOthers), hit: true}
		}
	}
	return first
}

// defined is the identity of a macro. One in a header that a table binds is that
// of the framework, whether the header is in the tree or not.
func (q *query) defined(v view, e event, name string) Identity {
	surface := v.file.tree.Surface().Name
	if e.outside != nil {
		return Identity{Outcome: External, Module: e.outside.last().path, Members: []string{name}, style: v.file.style()}
	}
	id := Identity{Outcome: Definite, Decl: e.d.node, Binding: e.d.binding(e.file.rules)}
	if e.d.kind == constant {
		if other, ok := q.nameOf(e.d.value); ok {
			other.Binding = id.Binding
			return other
		}
	}
	if q.names == nil {
		return id
	}
	for i, in := range e.steps {
		found, macro := q.names.Supplies(surface, in.path, name)
		if !found || !macro {
			continue
		}
		dir := path.Dir(in.to.path)
		if all(e.steps[i:], func(later *inclusion) bool { return dir == "." || strings.HasPrefix(later.to.path, dir+"/") }) {
			id.Module, id.Members, id.style = in.path, []string{name}, v.file.style()
			id.Placed = []Assumption{{Reason: byCopy, Name: in.path, At: in.d.from}}
			return id
		}
	}
	return id
}

// isCalled reports whether a list of arguments follows a name.
func isCalled(n syntax.Node) bool {
	up := n.Parent()
	if up.Valid() && up.Kind() == syntax.Member && up.One(syntax.PartName) == n {
		n, up = up, up.Parent()
	}
	return up.Valid() && up.Kind() == syntax.Call && up.One(syntax.PartCallee) == n && up.Attr(syntax.AttrForm) != "construct"
}

// word gives a name that is a part of something else its meaning. It is false
// for a name that stands for itself.
func (q *query) word(f *file, n syntax.Node) (Identity, bool) {
	if !f.textual() {
		return Identity{}, false
	}
	up := n.Parent()
	if path := up.Parent(); up.Kind() == syntax.Type && path.Valid() && path.Kind() == syntax.Member && endOf(path) == n {
		return q.identity(path), true // the last part of a::b<int>
	}
	if f.said[n] != nil && !isMacro(n) {
		if _, ok := q.macro(f, n); ok {
			return unknown("a macro stands where a name is declared"), true
		}
	}
	return Identity{}, false
}

// taken holds for a name that a macro with a block takes as it stands. Such a
// macro makes a declaration of it, so only a class is what the name says.
func (f *file) taken(n syntax.Node, id Identity) bool {
	given := n.Parent()
	if !f.textual() || id.Outcome != Definite || id.Decl.Kind() == syntax.Class || given.Kind() != syntax.Argument || given.One(syntax.PartValue) != n {
		return false
	}
	call := given.Parent()
	return call.Kind() == syntax.Call && call.Attr(syntax.AttrForm) == "macro" && call.One(syntax.PartBlock).Valid()
}

// macro is the meaning of a name to the preprocessor, which goes before every
// other. It is false if the name is no macro.
func (q *query) macro(f *file, n syntax.Node) (Identity, bool) {
	if !f.textual() {
		return Identity{}, false
	}
	got := q.expanded(view{file: f, at: n}, n.Name(), isCalled(n))
	if !got.hit {
		return Identity{}, false
	}
	if !got.maybe {
		return got.id, true
	}
	// The arm that defines it may be left out, and then the name has its other meaning.
	if _, ok := q.lookup(asking{file: f, name: n.Name(), at: n, role: f.role(n)}); ok {
		return unknown(byBuild), true
	}
	return got.id.assuming([]Assumption{{Reason: notRun, Name: n.Name(), At: n}}), true
}

// Spelling is the text of a name once macros are replaced. It is false if that
// depends on the build, or if a macro stands for something else than a name.
func (p *Program) Spelling(n syntax.Node) (string, bool) {
	f := p.fileOf(n)
	if f == nil || n.Kind() != syntax.Name || f.tree.Surface().Unresolved != "" {
		return "", false
	}
	if !f.textual() {
		return n.Name(), true
	}
	q, name := p.query(), n.Name()
	for range deepest {
		got := q.expanded(view{file: f, at: n}, name, isCalled(n))
		switch {
		case !got.hit:
			return name, true
		case got.maybe || got.d == nil || !got.d.value.Valid() || got.d.value.Kind() != syntax.Name || got.id.Outcome == Unknown && got.id.Reason == byBuild:
			return "", false
		case got.d.value.Name() == name:
			return name, true
		}
		name = got.d.value.Name()
	}
	return "", false
}

// Macro gives the macro that a function is really a use of. TEST(a, b) { } reads
// as a function without a result until the preprocessor runs. The outcome is
// Unknown if it could be either. It is false for an ordinary function.
func (p *Program) Macro(function syntax.Node) (Identity, bool) {
	f := p.fileOf(function)
	if f == nil || !f.textual() || f.tree.Surface().Unresolved != "" || isMacro(function) || function.One(syntax.PartResult).Valid() {
		return Identity{}, false
	}
	got := p.query().expanded(view{file: f, at: function}, function.Name(), true)
	if got.maybe {
		return unknown(byBuild), true
	}
	return got.id, got.hit
}
