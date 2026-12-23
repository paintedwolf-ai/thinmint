package lower

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// walk visits values and those that they lead to, each of them once, however many
// ways lead there, and in the order in which they are written. It ends early if a
// visit wants no more.
func walk(visit func(*graph.Value) (leadsTo []*graph.Value, more bool), from ...*graph.Value) {
	seen := map[*graph.Value]bool{nil: true}
	todo := slices.Clone(from)
	slices.Reverse(todo)
	for len(todo) > 0 {
		v := todo[len(todo)-1]
		todo = todo[:len(todo)-1]
		if seen[v] {
			continue
		}
		seen[v] = true
		next, more := visit(v)
		if !more {
			return
		}
		for _, x := range slices.Backward(next) {
			if !seen[x] {
				todo = append(todo, x)
			}
		}
	}
}

// leads says that a value, or one that it leads to, is what is looked for.
func leads(v *graph.Value, is func(*graph.Value) bool, next func(*graph.Value) []*graph.Value) (found bool) {
	walk(func(v *graph.Value) ([]*graph.Value, bool) {
		if found = is(v); found {
			return nil, false
		}
		return next(v), true
	}, v)
	return found
}
