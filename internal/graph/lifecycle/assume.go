package lifecycle

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// What finding tests takes for granted where nothing in the project says it.
const (
	NoPluginActs     = "no installed plugin acts on this mark"
	NothingSelects   = "nothing chooses the tests to run by this argument"
	ReplacesNoAsync  = "what the double replaces is no async function"
	StartedAtNearest = "the tests are started where the nearest configuration of the runner is"
)

// assuming returns the role with one more thing that it relies on.
func (r role) assuming(a resolve.Assumption) role {
	r.id.Assumed = append(slices.Clone(r.id.Assumed), a)
	return r
}

// assume keeps what the names of some roles rely on.
func (t *Test) assume(roles ...role) {
	for _, r := range roles {
		for _, a := range r.id.Assumed {
			if !slices.Contains(t.Assumed, a) {
				t.Assumed = append(t.Assumed, a)
			}
		}
	}
}
