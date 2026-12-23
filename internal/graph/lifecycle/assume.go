package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// What finding tests takes for granted where nothing in the project says it.
const (
	NoPluginActs      resolve.Assumes = "no installed plugin acts on this mark"
	NothingSelects    resolve.Assumes = "nothing chooses the tests to run by this argument"
	ReplacesNoAsync   resolve.Assumes = "what the double replaces is no async function"
	ImportedByTests   resolve.Assumes = "a file that only tests import is what they are for"
	ImportedByUnknown resolve.Assumes = "a file is what the tests are for, and who imports it is not known"
	StartedAtNearest  resolve.Assumes = "the tests are started where the nearest configuration of the runner is"
)

// Constant also notes what the value relies on, for gather.
func (e *reader) Constant(n syntax.Node) (resolve.Constant, bool) {
	c, ok := e.program.Constant(n)
	if ok {
		e.relied = append(e.relied, c.Assumed...)
	}
	return c, ok
}

// gather lists what the constants rely on that a step reads.
func (e *reader) gather(step func()) []resolve.Assumption {
	before := e.relied
	e.relied = nil
	step()
	out := e.relied
	e.relied = before
	return out
}

// assuming returns the role with more that it relies on.
func (r role) assuming(more ...resolve.Assumption) role {
	r.id.Assumed = slices.Concat(r.id.Assumed, more)
	return r
}

// assume keeps what the names of some roles rely on.
func (t *Test) assume(roles ...role) {
	for _, r := range roles {
		t.rely(r.id.Assumed)
	}
}

func (t *Test) rely(on []resolve.Assumption) {
	for _, a := range on {
		if !slices.Contains(t.Assumed, a) {
			t.Assumed = append(t.Assumed, a)
		}
	}
}
