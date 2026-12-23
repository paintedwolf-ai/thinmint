package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// The kinds of scope a hook can belong to.
const (
	inFile  = "file"
	inClass = "class"
	inSuite = "suite"
)

// scope is a file, class or suite with what it declares for its tests.
type scope struct {
	kind      string
	node      syntax.Node
	name      string
	outer     *scope
	body      callable // of a suite that a call registers
	suite     role     // what makes a class or call a suite, if anything
	mark      mark
	rows      []role // annotations that supply rows to each test
	asks      []role // annotations that name providers
	gives     []role // annotations that fill a parameter of each test
	hooks     []declared
	providers []declared
	lineage   []*scope // a class and its bases, the outermost base first
	bases     []resolve.Base
	unread    resolve.Base // the first base that nothing explains
	gaps      []Gap
}

// declared is a hook or provider in its scope.
type declared struct {
	role
	names []string
	body  callable
	decl  syntax.Node
	mark  mark
	scope *scope
}

// chain lists the scopes around a place from the file inward.
func (s *scope) chain() []*scope {
	var out []*scope
	for ; s != nil; s = s.outer {
		out = append(out, s)
	}
	slices.Reverse(out)
	return out
}

// family is the scope with its bases, the outermost base first.
func (s *scope) family() []*scope {
	if s.lineage == nil {
		return []*scope{s}
	}
	return s.lineage
}

// derives reports whether the class inherits from one of these outside bases.
func (s *scope) derives(from []string) bool {
	return slices.ContainsFunc(s.family(), func(c *scope) bool {
		return slices.ContainsFunc(c.bases, func(b resolve.Base) bool {
			return slices.ContainsFunc(from, func(name string) bool { return is(b.Identity, name) })
		})
	})
}

// file returns the scope of a tree with its hooks and providers.
func (e *engine) file(t *syntax.Tree) *scope {
	root := t.Root()
	if s := e.scopes[root]; s != nil {
		return s
	}
	s := &scope{kind: inFile, node: root}
	e.scopes[root] = s
	e.declareAll(root.All(syntax.PartItems), s, mark{})
	return s
}

// class returns the scope of a class with those of its bases.
func (e *engine) class(n syntax.Node, outer *scope) *scope {
	if s := e.scopes[n]; s != nil {
		if s.outer == nil {
			s.outer = outer
		}
		return s
	}
	s := &scope{kind: inClass, node: n, name: n.Name(), outer: outer}
	e.scopes[n] = s
	classes, outside := e.Lineage(n)
	for i := len(classes) - 1; i > 0; i-- {
		s.lineage = append(s.lineage, e.class(classes[i], nil))
	}
	s.lineage, s.bases = append(s.lineage, s), outside
	for _, b := range n.All(syntax.PartBases) {
		// The source of a framework can be in the tree too, and keeps its rows.
		id := e.Identity(b)
		if _, listed := e.Row(surface(n), id); listed && id.Outcome == resolve.Definite {
			s.bases = append(slices.Clip(s.bases), resolve.Base{At: b, Identity: id})
		}
	}
	for _, base := range s.bases {
		e.readBase(s, base)
	}
	roles := e.roles(n, s)
	missing, unsure := openGaps(roles)
	s.gaps, s.mark = append(s.gaps, missing...), s.mark.and(unsure)
	for _, r := range roles {
		if r.registers("suite") && s.suite.row == nil {
			s.suite = r
		}
		s.annotate(e, r)
	}
	if s.suite.registers("suite") && s.suite.row.By == "base" && !e.launched(s) {
		s.mark.unsure = true
		s.gaps = append(s.gaps, Gap{At: n, Reason: "nothing found in the tree runs this suite"})
	}
	e.declareAll(e.members(n), s, mark{})
	return s
}

// readBase applies what a base outside the tree makes of a class.
func (e *engine) readBase(s *scope, base resolve.Base) {
	m, listed := e.Row(surface(s.node), base.Identity)
	var r role
	if listed {
		r = e.roleOf(m, base.At, base.Identity)
	}
	if r.row == nil {
		s.gaps = append(s.gaps, Gap{At: base.At, Missing: base.Identity, Reason: "a base class is outside the tree"})
		if !s.unread.At.Valid() {
			s.unread = base
		}
		return
	}
	switch {
	case r.registers("suite"):
		s.suite = r
	case r.registers("provider"):
		s.providers = append(s.providers, declared{role: r, decl: base.At, scope: s})
	}
}

// members lists what a class declares in its body and elsewhere.
func (e *reader) members(class syntax.Node) []syntax.Node {
	out := class.All(syntax.PartMembers)
	for _, m := range e.Declares(class) {
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	return out
}

// declareAll reads the hooks, providers and marks among the items of a file or
// class. Tests are left to the walk.
func (e *engine) declareAll(items []syntax.Node, s *scope, m mark) {
	for _, n := range items {
		switch n.Kind() {
		case syntax.Branch:
			for _, arm := range e.arms(n, m) {
				e.declareAll(arm.node.One(syntax.PartBody).All(syntax.PartItems), s, arm.mark)
			}
		case syntax.Function, syntax.Field, syntax.Binding:
			e.declare(n, s, m)
		}
	}
}

// declare adds one declaration to its scope if a row gives it a part.
func (e *engine) declare(n syntax.Node, s *scope, m mark) {
	for _, r := range e.roles(n, s) {
		if r.row == nil {
			continue
		}
		if r.unknownField("registers") {
			s.gaps = append(s.gaps, Gap{At: r.at, Reason: "whether a declaration runs around the tests is not known"})
		}
		if c := r.row.Convention; c != nil && c.Kind == "field" {
			listed := e.listed(n)
			missing, unsure := openGaps(listed)
			s.gaps, s.mark = append(s.gaps, missing...), s.mark.and(unsure)
			for _, r := range listed {
				s.annotate(e, r)
			}
			continue
		}
		s.add(declared{role: r, decl: n, body: callableOf(n), names: e.names(r, n), mark: m, scope: s})
	}
}

// add keeps a hook or provider. A provider with a time also runs unasked.
func (s *scope) add(d declared) {
	if d.registers("provider") {
		s.providers = append(s.providers, d)
	}
	if d.registers("hook") || d.registers("provider") && (d.row.When != "" || d.unknownField("when")) {
		s.hooks = append(s.hooks, d)
	}
}

// annotate applies an annotation of a scope to all its tests.
func (s *scope) annotate(e *engine, r role) {
	if r.row == nil {
		return
	}
	m := e.markOf(r)
	s.gaps, s.mark = append(s.gaps, unsureGap(m, r)...), s.mark.and(m)
	s.gaps = append(s.gaps, r.open()...)
	if r.row.Rows != nil || r.unknownField("rows") {
		s.rows = append(s.rows, r)
	}
	if r.row.Asks != nil {
		s.asks = append(s.asks, r)
	}
	if gives(r) {
		s.gives = append(s.gives, r)
	}
}

// listed reads the value of a variable as annotations of its scope.
func (e *engine) listed(n syntax.Node) []role {
	value := valueOf(n)
	if !value.Valid() {
		return nil
	}
	items := []syntax.Node{value}
	if value.Kind() == syntax.Collection {
		items = entryValues(value)
	}
	var out []role
	for _, item := range items {
		out = append(out, e.annotation(item, 0)...)
	}
	return out
}

// outward returns the scopes of the files with this name, from the directory
// of t to the root.
func (e *engine) outward(t *syntax.Tree, name string) []*scope {
	var out []*scope
	for _, other := range e.around(t, name) {
		out = append(out, e.file(other))
	}
	return out
}
