package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Outlasting lists what a file has that can replace code for longer than one
// test. Such a replacement also acts on tests that never ask for it, and which
// ones run after it is not known.
func (s *Scan) Outlasting(t *syntax.Tree) []resolve.Assumption { return s.file(t).outlasting }

// outlasting finds the tests, hooks and providers of a file that ask for a shared
// value whose patches end with it, and the shared providers that patch themselves.
func (e *engine) outlasting(t *syntax.Tree, tests []*Test) []resolve.Assumption {
	lasting := e.EndWithProvider(surface(t.Root()))
	var out []resolve.Assumption
	note := func(name string, at syntax.Node) {
		if a := (resolve.Assumption{Reason: PatchesEnd, Name: name, At: at}); !slices.Contains(out, a) {
			out = append(out, a)
		}
	}
	for _, x := range tests {
		for _, in := range x.Inputs {
			if in.Shared && slices.Contains(lasting, in.Provided) {
				note(in.Name, in.Target)
			}
		}
	}
	seen := map[syntax.Node]bool{}
	for _, s := range e.scopes {
		if s.node.Tree() != t {
			continue
		}
		for _, d := range slices.Concat(s.providers, s.hooks) {
			if d.decl.Tree() != t || seen[d.decl] {
				continue
			}
			seen[d.decl] = true
			if d.row.Matched == "name" {
				in := &inputs{engine: e, scopes: s.chain(), active: []declared{d}}
				for _, p := range d.body.parameters() {
					if from, _ := in.provider(parameterName(p), d.row.Searched); from.row != nil && from.row.Shared && slices.Contains(lasting, from.row.Provides) {
						note(parameterName(p), p)
					}
				}
			}
			if shared := d.row.Shared || d.unknownField("shared"); shared && d.registers("provider") && e.patches(d.body.body(), aroundOf(d.body), lasting) {
				note(declaredName(d.decl), d.decl)
			}
		}
	}
	slices.SortFunc(out, func(a, b resolve.Assumption) int { return a.At.Span().Start - b.At.Span().Start })
	return out
}

// patches reports whether the body of a provider replaces something, or makes a
// value of one of these types. One that a block ends before the tests run does
// not count.
func (e *engine) patches(n, tests syntax.Node, types []string) bool {
	if !n.Valid() {
		return false
	}
	named := func(id resolve.Identity) bool {
		return slices.ContainsFunc(types, func(t string) bool { return is(id, t) })
	}
	switch n.Kind() {
	case syntax.Name, syntax.Member:
		if named(e.Identity(n)) {
			return true
		}
	case syntax.Call:
		if named(e.Type(n)) {
			return true
		}
		if read, ok := checks.Read(e.context(), n); ok && slices.ContainsFunc(read.Steps, func(s checks.Step) bool { return s.Row.Replaces != nil }) {
			return true
		}
	case syntax.Resource:
		if tests.Valid() && !within(tests, n) {
			return e.patches(n.One(syntax.PartBody), tests, types)
		}
	}
	return slices.ContainsFunc(n.Children(), func(c syntax.Node) bool { return e.patches(c, tests, types) })
}
