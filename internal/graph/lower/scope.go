package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// scope is what the code at one place sees: its frame, the frames around that,
// and the variables in them.
type scope struct {
	ways
	place
	names meanings
}

func (w *scope) owner(b resolve.Binding) *frame { return w.activation(functionAround(b.Scope)) }

// liveOwner excludes the locals of unrelated inactive functions.
func (w *scope) liveOwner(b resolve.Binding) *frame {
	return w.ownerFrom(w.frame, b)
}

func (w *scope) ownerFrom(start *frame, b resolve.Binding) *frame {
	fn := functionAround(b.Scope)
	if !fn.Valid() {
		return w.globals
	}
	if active := activationFrom(start, fn); active != nil {
		return active
	}
	// A test may be lowered without its enclosing registration running.
	// Reads and writes then use the global slot of the enclosing binding.
	if start != nil && within(start.function, fn) {
		return w.globals
	}
	return nil
}

func (w *scope) frameAround(declaration syntax.Node) *frame {
	return w.activation(functionAround(declaration.Parent()))
}

// activation finds the frame of a function among those the current code sees.
func (w *scope) activation(function syntax.Node) *frame {
	if f := activationFrom(w.frame, function); f != nil {
		return f
	}
	return w.globals
}

func activationFrom(start *frame, function syntax.Node) *frame {
	for f := start; f != nil && function.Valid(); f = f.up {
		if f.function == function {
			return f
		}
	}
	return nil
}
