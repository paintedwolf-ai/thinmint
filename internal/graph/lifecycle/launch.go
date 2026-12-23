package lifecycle

import (
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

const (
	maxFollowed = 8    // calls between a test and what it registers
	maxHelpers  = 5000 // calls that one test and its subtests are followed into
)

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
// its class. What that function registers belongs to the test. If the test gives
// its handle to code that is not known, it says so.
func (e *engine) follow(n syntax.Node, p place) {
	if p.parent == nil || n.Kind() != syntax.Call || !n.One(syntax.PartCallee).Valid() {
		return
	}
	id := e.Identity(n.One(syntax.PartCallee))
	switch {
	case id.Outcome == resolve.External || id.Decl.Valid() && id.Decl.Kind() == syntax.Class || slices.Contains(p.calls, id.Decl):
		return
	case id.Outcome != resolve.Definite || id.Decl.Kind() != syntax.Function || !id.Decl.One(syntax.PartBody).Valid() || len(p.calls) == maxFollowed:
		if slices.ContainsFunc(n.All(syntax.PartArguments), func(a syntax.Node) bool { return e.givesHandle(argumentValue(a), p.parent) }) {
			p.parent.gaps = append(p.parent.gaps, Gap{At: n, Missing: id, Reason: "what a call does with the handle of the test is not known", Call: true})
		}
		return
	}
	given := len(n.All(syntax.PartArguments)) > 0 && slices.ContainsFunc(id.Decl.All(syntax.PartParameters), func(q syntax.Node) bool { return e.isHandle(parameterType(q), p.parent) })
	if !given && !e.ofClass(id.Decl, p.scope) {
		return
	}
	outermost := p.parent
	for outermost.parent != nil {
		outermost = outermost.parent
	}
	if outermost.helpers++; outermost.helpers > maxHelpers {
		for f := p.parent; f != nil && !f.cut; f = f.parent { // the ones around it are cut short too
			f.cut = true
			f.gaps = append(f.gaps, Gap{At: n, Missing: id, Reason: "the test calls more functions than are followed", Call: true})
		}
		return
	}
	p.calls, p.via, p.direct = append(slices.Clip(p.calls), id.Decl), append(slices.Clip(p.via), n), false
	e.walk(id.Decl.One(syntax.PartBody), p)
}

// ofClass reports whether a class around a place, or a base of it, declares a
// method.
func (e *engine) ofClass(method syntax.Node, s *scope) bool {
	return slices.ContainsFunc(s.chain(), func(s *scope) bool {
		return s.kind == inClass && slices.ContainsFunc(s.family(), func(c *scope) bool { return slices.Contains(e.members(c.node), method) })
	})
}

// isHandle reports whether a type is one of a handle.
func (e *engine) isHandle(t syntax.Node, f *found) bool {
	return t.Valid() && e.handles(e.Identity(t), surface(t), f)
}

// givesHandle reports whether a value is a handle.
func (e *engine) givesHandle(value syntax.Node, f *found) bool {
	return value.Valid() && e.handles(e.Type(value), surface(value), f)
}

// handles reports whether a type is what a test or one around it was given, or
// one through whose members any test registers something. A test can get the
// second from its suite.
func (e *engine) handles(id resolve.Identity, surface string, f *found) bool {
	return provided(id, f) || id.Outcome == resolve.External && slices.ContainsFunc(e.Tables(), func(t *frameworks.Table) bool {
		return len(t.Lifecycle) > 0 && slices.Contains(t.Surfaces, surface) &&
			slices.ContainsFunc(t.Bind, func(b frameworks.Binding) bool { return b.Provided != "" && is(id, b.Provided) })
	})
}

func provided(id resolve.Identity, f *found) bool {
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
		e.launches = map[syntax.Node][]resolve.Assumption{}
		t := s.node.Tree()
		e.addLaunches(t)
		for _, name := range e.Dependencies(t.Path()) {
			if other, ok := e.Tree(name); ok {
				e.addLaunches(other)
			}
		}
	}
	on, ok := e.launches[s.node]
	s.assumed = slices.Concat(s.assumed, on)
	return ok
}

func runsClass(r *frameworks.LifecycleRow) bool {
	return r != nil && r.Registers == "suite" && r.By == "call" && r.Within != nil
}

// launching holds the classes that the calls in one file run as suites, with
// what finding that relies on. Every file that sees this one asks for them.
type launching struct {
	once    sync.Once
	classes map[syntax.Node][]resolve.Assumption
	failed  any
}

// addLaunches adds the classes that the calls in a file run as suites.
func (e *engine) addLaunches(t *syntax.Tree) {
	e.scan.mu.Lock()
	l := e.scan.calls[t]
	if l == nil {
		l = &launching{classes: map[syntax.Node][]resolve.Assumption{}}
		e.scan.calls[t] = l
	}
	e.scan.mu.Unlock()
	l.once.Do(func() {
		defer func() { l.failed = recover() }()
		e.findLaunches(t.Root(), e.starters(t.Surface().Name), l.classes)
	})
	if l.failed != nil {
		panic(l.failed) // no file may take the suites that were not found for ones that do not run
	}
	for c, assumed := range l.classes {
		keepFewest(e.launches, c, assumed)
	}
}

func keepFewest(in map[syntax.Node][]resolve.Assumption, class syntax.Node, assumed []resolve.Assumption) {
	if on, ok := in[class]; !ok || len(assumed) < len(on) {
		in[class] = assumed
	}
}

// starters lists what the calls that run a suite are named in the tables.
func (e *reader) starters(surface string) []string {
	var out []string
	for _, t := range e.Tables() {
		if !slices.Contains(t.Surfaces, surface) {
			continue
		}
		for name, rows := range t.Lifecycle {
			if slices.ContainsFunc(rows, runsClass) {
				out = append(out, name[strings.LastIndex(name, ".")+1:])
			}
		}
	}
	return out
}

// findLaunches finds the classes that the calls in a node run as suites, with
// their bases, whose tests run along. What a member of another name is, it does
// not ask: it reads every file that the suite can see.
func (e *reader) findLaunches(n syntax.Node, starters []string, out map[syntax.Node][]resolve.Assumption) {
	if at := n.One(syntax.PartCallee); n.Kind() == syntax.Call && at.Valid() && (at.Kind() != syntax.Member || slices.Contains(starters, at.One(syntax.PartName).Name())) {
		callee := e.Identity(n.One(syntax.PartCallee))
		if m, ok := e.Row(surface(n), callee); ok {
			if r := e.roleOf(m, n, callee); runsClass(r.row) {
				var id resolve.Identity
				relied := e.gather(func() {
					if at, _ := e.first(n, r.row.Takes, r.row.Within); at.Valid() {
						id = e.Type(at)
					}
				})
				if id.Decl.Valid() && id.Decl.Kind() == syntax.Class {
					classes, _, assumed := e.Lineage(id.Decl)
					assumed = slices.Concat(r.id.Assumed, relied, id.Assumed, assumed)
					for _, c := range append(classes, id.Decl) {
						keepFewest(out, c, assumed)
					}
				}
			}
		}
	}
	for _, c := range n.Children() {
		e.findLaunches(c, starters, out)
	}
}
