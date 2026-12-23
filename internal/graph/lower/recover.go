package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// recover reads a call that gives a value only if the code before it threw, and
// then stops that failure. Which of the two happened is not followed.
func (r *reading) recover(at syntax.Node, v *graph.Value) {
	v.Unknown = true
	r.depends[v] = true
	r.unknown(unknown{reason: "what this gives depends on how the code before it ended", at: at, extent: graph.VariableExtent, reach: []*graph.Value{v}})
	r.now.paths = slices.Clone(r.now.paths)
	for i := range r.now.paths {
		p := &r.now.paths[i]
		for x := p.pending; x != nil; x = x.before {
			p.unknown = p.unknown || x.exit != nil && x.exit.by == byThrow && !x.exit.settled
		}
	}
}

// dependsOnEnd says that a condition asks how the code before it ended.
func (m *memory) dependsOnEnd(guard *graph.Value) bool {
	if len(m.depends) == 0 {
		return false
	}
	seen := map[*graph.Value]bool{nil: true}
	for next := []*graph.Value{guard}; len(next) > 0; {
		v := next[len(next)-1]
		next = next[:len(next)-1]
		if seen[v] {
			continue
		}
		seen[v] = true
		if m.depends[v] {
			return true
		}
		next = append(next, v.Deps...)
	}
	return false
}
