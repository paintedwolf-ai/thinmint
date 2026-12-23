package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const maxFollowed = 8 // calls between a test and what it registers

// ofHandle reports whether a name exists only on a value that a running test
// gets.
func ofHandle(bind []frameworks.Binding) bool {
	return len(bind) > 0 && !slices.ContainsFunc(bind, func(b frameworks.Binding) bool { return b.Provided == "" })
}

// ofInstance reports whether a name exists only on a running test: on its
// handle, or on the object of its class.
func ofInstance(bind []frameworks.Binding) bool {
	return len(bind) > 0 && !slices.ContainsFunc(bind, func(b frameworks.Binding) bool { return b.Provided == "" && b.Base == "" })
}

// follow walks a function that a test calls with its handle, or on the object of
// its class. What that function registers belongs to the test.
func (e *engine) follow(n syntax.Node, p place) {
	if p.parent == nil || n.Kind() != syntax.Call || !n.One(syntax.PartCallee).Valid() {
		return
	}
	id := e.Identity(n.One(syntax.PartCallee))
	if id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Function || slices.Contains(p.calls, id.Decl) || len(p.calls) == maxFollowed {
		return
	}
	given := len(n.All(syntax.PartArguments)) > 0 && slices.ContainsFunc(id.Decl.All(syntax.PartParameters), func(q syntax.Node) bool { return e.isHandle(parameterType(q), p.parent) })
	if !given && !e.ofClass(id.Decl, p.scope) {
		return
	}
	p.calls, p.via, p.direct = append(slices.Clip(p.calls), id.Decl), append(slices.Clip(p.via), n), false
	if body := id.Decl.One(syntax.PartBody); body.Valid() { // a method of an interface has none
		e.walk(body, p)
	}
}

// ofClass reports whether a class around a place, or a base of it, declares a
// method.
func (e *engine) ofClass(method syntax.Node, s *scope) bool {
	return slices.ContainsFunc(s.chain(), func(s *scope) bool {
		return s.kind == inClass && slices.ContainsFunc(s.family(), func(c *scope) bool { return slices.Contains(e.members(c.node), method) })
	})
}

// isHandle reports whether a type is what a test or one around it was given.
func (e *engine) isHandle(t syntax.Node, f *found) bool {
	if !t.Valid() {
		return false
	}
	id := e.Identity(t)
	for ; f != nil; f = f.parent {
		if f.row.Provides != "" && is(id, f.row.Provides) {
			return true
		}
	}
	return false
}

// launched reports whether a suite runs. In most frameworks every suite does. In
// others only one that a call names, or a base of one.
func (e *engine) launched(s *scope) bool {
	needed := slices.ContainsFunc(e.Tables(), func(t *frameworks.Table) bool {
		if !slices.Contains(s.suite.frameworks, t.Framework) || !slices.Contains(t.Surfaces, surface(s.node)) {
			return false
		}
		for _, rows := range t.Lifecycle {
			if slices.ContainsFunc(rows, runsClass) {
				return true
			}
		}
		return false
	})
	if !needed {
		return true
	}
	if e.launches == nil {
		e.launches = map[syntax.Node]bool{}
		t := s.node.Tree()
		e.findLaunches(t.Root())
		for _, name := range e.Dependencies(t.Path()) {
			if other, ok := e.Tree(name); ok {
				e.findLaunches(other.Root())
			}
		}
	}
	return e.launches[s.node]
}

func runsClass(r *frameworks.LifecycleRow) bool {
	return r != nil && r.Registers == "suite" && r.By == "call" && r.Within != nil
}

// findLaunches keeps the classes that the calls in a node run as suites, with
// their bases, whose tests run along.
func (e *engine) findLaunches(n syntax.Node) {
	if n.Kind() == syntax.Call && n.One(syntax.PartCallee).Valid() {
		if m, ok := e.Row(surface(n), e.Identity(n.One(syntax.PartCallee))); ok {
			if r := e.roleOf(m, n, resolve.Identity{}); runsClass(r.row) {
				var id resolve.Identity
				if at, _ := e.first(n, r.row.Takes, r.row.Within); at.Valid() {
					id = e.Type(at)
				}
				if id.Decl.Valid() && id.Decl.Kind() == syntax.Class {
					classes, _ := e.Lineage(id.Decl)
					for _, c := range append(classes, id.Decl) {
						e.launches[c] = true
					}
				}
			}
		}
	}
	for _, c := range n.Children() {
		e.findLaunches(c)
	}
}
