package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// closing is what is left to say of a test when its code has run: what nothing
// called, used or verified.
type closing struct{ *walker }

// closes ends the facts of a test whose code has run.
func (w closing) closes(body syntax.Node) {
	w.members = append(w.members, w.test)
	if !w.overBudget() {
		w.uncalled(body)
		w.unverified()
		w.unused()
	}
	w.finish()
	w.assumed()
}

// uncalled reads the functions that the body of a test makes and nothing calls.
// Of one that other code has, it is not known whether it runs.
func (w closing) uncalled(body syntax.Node) {
	end := w.now
	passed := w.passedOn()
	for i := 0; i < len(w.closures); i++ {
		c := w.closures[i]
		if c.called || c.read || !within(c.node, body) {
			continue
		}
		c.read = true
		if c.escaped || passed[c.value] && !w.unreadContainer(c, passed) {
			w.mayRun(c, nil)
			continue
		}
		w.aside(c, end, "")
	}
	// Possible calls run on no modeled path. Closures made while reading
	// them, including deferred calls, cannot be declared idle by a parent.
	before := w.closures
	for i := 0; i < len(w.handed); i++ {
		if h := w.handed[i]; !h.called { // else its checks have run already
			w.aside(h, end, "uninvoked")
		}
	}
	w.closures = before
	w.now = end
}

// Storing a function in a fresh local literal cannot hand it to other
// code if the literal is never read or captured. An alias or a hidden
// read defeats this proof even when the function has not been called.
func (w closing) unreadContainer(c *closure, passed map[*graph.Value]bool) bool {
	holders := w.containers[c.value]
	if len(holders) != 1 || passed[holders[0]] {
		return false
	}
	if info := w.about[holders[0]]; info.bound != 1 || info.read {
		return false
	}
	entry := c.node.Parent()
	if !entry.Valid() || entry.Kind() != syntax.Entry || entry.One(syntax.PartValue) != c.node {
		return false
	}
	literal := entry.Parent()
	if !literal.Valid() || literal.Kind() != syntax.Collection {
		return false
	}
	assignment := literal.Parent()
	if !assignment.Valid() || assignment.Kind() != syntax.Binding || !assignment.Has(syntax.IsDeclares) {
		return false
	}
	if len(assignment.All(syntax.PartTargets)) != 1 || len(assignment.All(syntax.PartValues)) != 1 || assignment.One(syntax.PartValues) != literal {
		return false
	}
	name := assignment.One(syntax.PartTargets)
	if name.Kind() != syntax.Name {
		return false
	}
	b := w.Identity(name).Binding
	return b.Scope.Valid() && functionAround(b.Scope).Valid() && !w.seenInside(b)
}

// passedOn lists the values that are a part or an argument of something, and the
// functions that one of those can call.
func (w closing) passedOn() map[*graph.Value]bool {
	out := map[*graph.Value]bool{}
	add := func(all ...*graph.Value) {
		for _, v := range all {
			out[v] = true
		}
	}
	for _, t := range w.members {
		for _, v := range t.Values {
			add(v.Args...)
			add(v.Deps...)
			add(v.Receiver)
			if g := w.about[v].given; g != nil && g.value != nil {
				add(g.value)
			}
		}
		for _, op := range t.Operations {
			add(op.Arguments...)
		}
		for _, u := range t.Unknowns {
			add(u.Reach...)
		}
	}
	for _, all := range w.byObject {
		for _, s := range all {
			add(w.now.env.kept(s))
		}
	}
	for v := range w.stored {
		add(v)
	}
	waits := func(c *closure) bool {
		return slices.ContainsFunc(w.postponed, func(p *postponed) bool { return p.fn == c && !p.ran })
	}
	for again := true; again; {
		again = false
		for _, c := range w.closures {
			if !waits(c) && (c.called || !c.escaped && !out[c.value]) {
				continue
			}
			for _, v := range w.seenBy(c) {
				if v != nil && w.about[v].runs != nil && !out[v] {
					out[v], again = true, true
				}
			}
		}
	}
	return out
}

// unused leaves the test open where the body of a call that checks something
// was not seen to run. A value that nothing takes never runs it.
func (w closing) unused() {
	for _, p := range w.postponed {
		if p.ran || p.test != w.test || p.op.Discarded {
			continue
		}
		s := w.summary(p.fn.node)
		if s.generates && w.about[p.op.Results[0]].iterated {
			// The loop requested elements, but its paths omit the generator body.
			inTest, known := w.TestCode(p.fn.node)
			p.op.HiddenCalls = !known || !inTest || s.calls
		}
		if s.acts != no {
			w.unknown(unknown{reason: "a body that runs when its value is used", at: p.at, extent: graph.CallExtent, call: p.op, reach: slices.Clone(p.op.Arguments), mayCheck: true, mayExit: true})
		}
	}
}

// unverified leaves open the expected calls that a test can end without
// verifying, if something got the double: that may verify it, and the double
// itself may have checked the calls that came.
func (w closing) unverified() {
	end := w.now
	ends := slices.Clone(end.paths)
	for _, l := range w.out {
		if !l.exit.Implicit && l.exit.Check == nil {
			ends = append(ends, l.flow.paths...)
		}
	}
	for _, e := range w.standing.expected {
		if e.kept(&w.state) {
			continue
		}
		for _, p := range ends {
			w.now = flow{paths: []path{p}, env: end.env}
			if w.everywhere(e) == no || slices.ContainsFunc(e.made, func(c *graph.Check) bool { return w.everywhere(c) == yes }) {
				continue
			}
			w.unknown(unknown{reason: "an expected call that nothing is known to verify", at: e.step.At, extent: graph.CallExtent, reach: []*graph.Value{e.double}, mayCheck: true})
			break
		}
	}
	w.now = end
}
