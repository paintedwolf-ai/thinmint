package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// Registers gives the row of a call that hands a function to the framework, and
// which argument that function is.
func (p program) Registers(surface string, id resolve.Identity) (*frameworks.LifecycleRow, int) {
	m, ok := p.set.Row(surface, id)
	if !ok {
		return nil, 0
	}
	row, open := m.Lifecycle(frameworks.Call{})
	if row == nil || len(open) > 0 || row.By != "call" {
		return nil, 0
	}
	for _, at := range row.Body {
		if at.From == "argument" {
			return row, at.Position
		}
	}
	return nil, 0
}

// A fixed method binds to the supplied receiver itself. A type on the
// written expression alone cannot authorize a replacement or a rebound name.
func (w *state) registrationRow(v *graph.Value) (*frameworks.LifecycleRow, int) {
	owner := w.about[v].owner
	if owner == nil || v.Unknown {
		return nil, 0
	}
	row, at := w.Registers(w.test.Lang, *owner)
	if row != nil && row.FixedMethod {
		if v.Kind != "member" || len(v.Args) != 1 || v.Args[0] == nil || v.Args[0].Unknown {
			return nil, 0
		}
		receiver := w.about[v.Args[0]].instance
		if receiver == nil || !receiver.Supplied() {
			return nil, 0
		}
		if names, ok := owner.In(receiver.Module); !ok || len(names) != 1 || names[0] != v.Name {
			return nil, 0
		}
	}
	return row, at
}

// registration is the row of a call and the function that it hands over.
func (c call) registration() (*frameworks.LifecycleRow, *graph.Value, bool) {
	// A saved callable can outlive its slot. Only the value selected
	// before evaluating the arguments can supply a registration.
	if c.source == opaqueSupply {
		return nil, nil, false
	}
	row, at := c.registrationRow(c.callee)
	if row == nil || at >= len(c.arguments) || c.arguments[at].value == nil {
		return nil, nil, false
	}
	return row, c.arguments[at].value, true
}

// afterTest marks what a call registers to run after the hooks of the test.
type afterTest struct{}

// registers reads a call that hands over a function for the end of the test.
func (c call) registers() bool {
	row, body, ok := c.registration()
	if !ok || row.Registers != "hook" || row.When != "after" || row.Each == "scope" {
		return false
	}
	later := call{walker: c.walker, at: c.at, callee: body, arguments: slices.DeleteFunc(slices.Clone(c.arguments), func(a argument) bool { return a.value == body })}
	if fn := c.about[body].runs; fn != nil {
		fn.called = true
	}
	c.operation().Origin.Total = true
	c.hooked = true
	c.later(&cleanupCode{c.nextOrder(), afterTest{}, func() {
		c.in("cleanup", c.at, true, func() { later.runs() })
	}})
	return true
}

// runs calls a function that was handed over earlier.
func (c call) runs() {
	if fn := c.about[c.callee].runs; fn != nil {
		c.apply(fn)
		return
	}
	c.unresolved("a function that runs after the test")
}

// afterwards runs the test and then what its code registered for the end.
func (w *walker) afterwards(run func()) {
	base := w.fork()
	out := w.exits(run)
	if !w.hooked {
		w.out = append(w.out, out...)
		return
	}
	w.cleanup(base, out, func() { w.runDeferred(afterTest{}) })
}
