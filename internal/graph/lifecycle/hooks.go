package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// The order in which hooks run before a test.
const (
	forScope = iota // once for each class, suite or file
	building        // the constructors
	forTest
	stages
)

// planned is a hook that applies to one test.
type planned struct {
	declared
	hook Hook
}

func (p planned) stage() int {
	if p.hook.Shared {
		return forScope
	}
	return forTest
}

// addHooks lists what runs before and after the test. What a scope runs after
// the test comes before what the scopes around it run.
func (e *engine) addHooks(t *Test, f *found, scopes []*scope, in *inputs) {
	var before, after [stages][]Hook
	for _, s := range scopes {
		if s.kind == inClass {
			if h, ok := e.constructor(s, in); ok {
				before[building] = append(before[building], h)
			}
		}
		var last [stages][]Hook
		for _, p := range e.hooksOf(s, f, in, &t.Gaps) {
			at := p.stage()
			if p.row.When != "after" {
				before[at] = append(before[at], p.hook)
			}
			switch {
			case p.row.When == "after" && p.row.Order == "written":
				last[at] = append(last[at], p.hook)
			case p.row.When == "after", p.hook.Around.Valid():
				last[at] = slices.Insert(last[at], 0, p.hook)
			}
		}
		for at := range after {
			after[at] = append(last[at], after[at]...)
		}
	}
	t.Before = slices.Concat(before[:]...)
	t.After = slices.Concat(after[forTest], after[forScope])
}

// hooksOf lists the hooks of one scope and its bases, without those that a
// derived class overrides.
func (e *engine) hooksOf(s *scope, f *found, in *inputs, gaps *[]Gap) []planned {
	var out []planned
	family := s.family()
	for i, c := range family {
		for _, d := range c.hooks {
			if d.mark.never || overridden(d, family[i+1:]) {
				continue
			}
			if reason := doubt(d, f); reason != "" {
				*gaps = append(*gaps, Gap{At: d.decl, Reason: reason})
				continue
			}
			h := Hook{
				Body: d.body.body(), Scope: s.kind, Shared: d.row.Each == "scope" || d.row.Shared,
				Ordered: d.row.Order != "" || alone(c.hooks, d),
				Inputs:  in.within(s).of(d.body, d.role, d.decl, nil),
			}
			if d.row.When == "around" || d.registers("provider") {
				h.Around = aroundOf(d.body)
			}
			out = append(out, planned{d, h})
		}
	}
	return out
}

// doubt says why it is not known whether or when a hook runs for the test.
func doubt(d declared, f *found) string {
	switch {
	case !d.body.valid():
		return "what a hook runs is not known"
	case d.mark.unsure || len(d.mark.when) > 0:
		return "a hook is registered under a condition"
	case d.unknownField("when") || d.unknownField("each") || d.unknownField("shared"):
		return "when a hook runs is not known"
	case d.origin.Framework != f.origin.Framework:
		return "a hook belongs to another framework than the test"
	}
	return ""
}

// alone reports whether no other hook of the scope runs at the same time, so
// that no order is needed.
func alone(all []declared, d declared) bool {
	n := 0
	for _, o := range all {
		if o.row.When == d.row.When && o.row.Each == d.row.Each {
			n++
		}
	}
	return n == 1
}

// overridden reports whether a derived class declares the same method.
func overridden(d declared, derived []*scope) bool {
	if d.decl.Kind() != syntax.Function || d.decl.Has(syntax.IsPrivate) {
		return false
	}
	takes := len(d.decl.All(syntax.PartParameters))
	return slices.ContainsFunc(derived, func(s *scope) bool {
		return slices.ContainsFunc(s.node.All(syntax.PartMembers), func(m syntax.Node) bool {
			return m.Kind() == syntax.Function && m.Name() == d.decl.Name() && !m.Has(syntax.IsPrivate) && len(m.All(syntax.PartParameters)) == takes
		})
	})
}

// aroundOf finds where an around hook runs the test: its yield, or the use of
// its parameter.
func aroundOf(c callable) syntax.Node {
	body, name := c.body(), ""
	if params := c.parameters(); len(params) == 1 {
		name = parameterName(params[0])
	}
	if !body.Valid() {
		return syntax.Node{}
	}
	return findRun(body, name)
}

func findRun(n syntax.Node, name string) syntax.Node {
	switch n.Kind() {
	case syntax.Yield:
		return n
	case syntax.Function, syntax.Class:
		return syntax.Node{}
	case syntax.Call:
		if leadsTo(n.One(syntax.PartCallee), name) {
			return n
		}
	case syntax.Member:
		if leadsTo(n, name) {
			return n
		}
	}
	for _, child := range n.Children() {
		if at := findRun(child, name); at.Valid() {
			return at
		}
	}
	return syntax.Node{}
}

// leadsTo reports whether a callee is a name or a member of it.
func leadsTo(n syntax.Node, name string) bool {
	for n.Valid() && n.Kind() == syntax.Member {
		n = n.One(syntax.PartObject)
	}
	return name != "" && n.Valid() && n.Kind() == syntax.Name && n.Name() == name
}

// constructor is a hook where the framework makes an instance for the test.
func (e *engine) constructor(s *scope, in *inputs) (Hook, bool) {
	name := s.node.Tree().Surface().Rules.Construct.Constructor
	for _, c := range slices.Backward(s.family()) {
		if s.suite.row == nil || s.suite.row.Instance == "" {
			break
		}
		for _, m := range c.node.All(syntax.PartMembers) {
			if m.Kind() != syntax.Function || m.Name() != name || name == "" {
				continue
			}
			body := callableOf(m)
			return Hook{
				Body: body.body(), Scope: inClass, Shared: s.suite.row.Instance == "scope", Ordered: true,
				Inputs: in.within(s).of(body, s.suite, m, nil),
			}, true
		}
	}
	return Hook{}, false
}
