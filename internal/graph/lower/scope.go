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

func (w *scope) frameAround(declaration syntax.Node) *frame {
	return w.activation(functionAround(declaration.Parent()))
}

// activation finds the frame of a function among those the current code sees.
func (w *scope) activation(function syntax.Node) *frame {
	for f := w.frame; f != nil && function.Valid(); f = f.up {
		if f.function == function {
			return f
		}
	}
	return w.globals
}
