package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A recovery can handle a pending failure in the function that defers it.
// Its callers need the body only when test code can run under that handler.
type recovery uint8

const (
	noRecovery recovery = iota
	nestedRecovery
	localRecovery
)

// recover reads a call that gives a value only if the code before it threw, and
// then stops that failure. Which of the two happened is not followed.
func (r *reading) recover(at syntax.Node, v *graph.Value) {
	v.Unknown = true
	r.depends[v] = true
	r.unknown(unknown{reason: "what this gives depends on how the code before it ended", at: at, extent: graph.VariableExtent, reach: []*graph.Value{v}})
	var stopped []path
	made := map[*waiting]*waiting{}
	r.now.paths = slices.Clone(r.now.paths)
	for i := range r.now.paths {
		p := &r.now.paths[i]
		x := p.pending.failing()
		if x == nil {
			continue
		}
		p.unknown = true
		on := *p
		on.pending = p.pending.without(x, made)
		r.recordOn(&on, caught{exit: x.exit.exit})
		stopped = append(stopped, on)
	}
	r.now.paths = append(r.now.paths, stopped...)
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

// failing is the nearest exit that waits and that a handler could stop.
func (w *waiting) failing() *waiting {
	for ; w != nil; w = w.before {
		if w.exit != nil && w.exit.thrown() {
			return w
		}
	}
	return nil
}

// without is the same list where one exit has become the end of the region.
func (w *waiting) without(x *waiting, made map[*waiting]*waiting) *waiting {
	if made[w] == nil {
		if w == x {
			made[w] = &waiting{before: w.before, of: w.of}
		} else {
			made[w] = &waiting{w.before.without(x, made), w.exit, w.of}
		}
	}
	return made[w]
}
