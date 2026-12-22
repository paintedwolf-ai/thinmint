package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// walk finds the registrations in a node and in what it holds.
func (e *engine) walk(n syntax.Node, p place) {
	switch n.Kind() {
	case syntax.Class:
		e.walkClass(n, p)
	case syntax.Function:
		e.walkFunction(n, p)
	case syntax.Branch:
		e.walkBranch(n, p)
	case syntax.Loop:
		p.loops = append(slices.Clip(p.loops), n)
		e.walkAll(n.Children(), p)
	case syntax.Call, syntax.Member:
		if !e.walkCall(n, p) {
			if callee := n.One(syntax.PartCallee); p.direct && callee.Valid() {
				p.scope.gaps = append(p.scope.gaps, Gap{At: n, Missing: e.Identity(callee), Reason: "a call in the body of a suite may add to it"})
			}
			p.direct = false
			e.walkAll(n.Children(), p)
		}
	case syntax.Lambda:
		// Nothing says yet that this code runs.
		p.mark.unsure, p.direct = true, false
		e.walkAll(n.Children(), p)
	default:
		p.direct = p.direct && n.Kind() == syntax.Block
		e.walkAll(n.Children(), p)
	}
}

func (e *engine) walkAll(nodes []syntax.Node, p place) {
	for _, n := range nodes {
		e.walk(n, p)
	}
}

func (e *engine) walkBranch(n syntax.Node, p place) {
	if s := n.One(syntax.PartSubject); s.Valid() {
		e.walk(s, p)
	}
	for _, arm := range e.arms(n, p.mark) {
		inside := p
		inside.mark = arm.mark
		e.walkAll(arm.node.Children(), inside)
	}
}

func (e *engine) walkClass(n syntax.Node, p place) {
	s := e.class(n, p.scope)
	inside := place{scope: s, mark: p.mark, parent: p.parent, direct: true}
	for _, c := range s.family() {
		inside.mark = inside.mark.and(c.mark)
	}
	for _, base := range n.All(syntax.PartBases) {
		// A base can take the code that registers the tests.
		if s.suite.row != nil && s.suite.at == base {
			if body, _, _ := e.bodyOf(s.suite); body.valid() {
				e.walk(body.body(), inside)
				continue
			}
		}
		e.walk(base, p)
	}
	for _, m := range n.All(syntax.PartMembers) {
		if m.Kind() == syntax.Function && m.Name() == "" {
			e.walk(m.One(syntax.PartBody), inside) // an initializer
			continue
		}
		e.walk(m, inside)
	}
}

func (e *engine) walkFunction(n syntax.Node, p place) {
	body := n.One(syntax.PartBody)
	if !body.Valid() {
		return // a signature runs nothing
	}
	roles := e.roles(n, p.scope)
	i := slices.IndexFunc(roles, func(r role) bool { return r.registers("test") || r.registers("factory") })
	if i < 0 {
		e.unexplained(n, roles)
		p.mark.unsure, p.direct = true, false
		p.loops = nil
		e.walk(body, p)
		return
	}
	others := slices.Delete(slices.Clone(roles), i, i+1)
	e.register(&found{role: roles[i], decl: n, body: callableOf(n), others: others, place: p})
}

// unexplained keeps a declaration whose annotations may make it a test. A name
// that the language itself supplies does not.
func (e *engine) unexplained(n syntax.Node, roles []role) {
	if slices.ContainsFunc(roles, func(r role) bool { return r.row != nil }) {
		return
	}
	implicit := n.Tree().Surface().Rules.ImportImplicit.Modules
	for _, r := range roles {
		if r.check != nil || r.id.Outcome == resolve.External && slices.ContainsFunc(implicit, func(m string) bool { _, ok := r.id.In(m); return ok }) {
			continue
		}
		e.unclassified = append(e.unclassified, Unclassified{Declaration: n, At: r.at, Missing: r.id})
	}
}

// register keeps a test and finds the subtests in its body.
func (e *engine) register(f *found) {
	for _, r := range append([]role{f.role}, f.others...) {
		if r.row != nil {
			f.mark = f.mark.and(e.markOf(r))
		}
	}
	e.found = append(e.found, f)
	if !f.body.valid() || f.body.node.Tree() != f.decl.Tree() {
		return
	}
	e.walk(f.body.body(), place{scope: f.scope, mark: f.mark, parent: f})
}
