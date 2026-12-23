package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// state is where the walk of one test is and what holds there. It reads no
// source.
type state struct {
	*Lowerer
	*maker
	relies *reliance
	*family
	*memory
	knowledge
	ways

	runners []string // the framework that runs the test, if it is known
	place
	handling *failure // what the innermost handler caught
	replaced bool     // a double may answer in the place of any function
}

// walker reads the source of one test.
type walker struct{ state }

func (w *state) owner(b resolve.Binding) *frame { return w.activation(functionAround(b.Scope)) }

func (w *state) frameAround(declaration syntax.Node) *frame {
	return w.activation(functionAround(declaration.Parent()))
}

// activation finds the frame of a function among those the current code sees.
func (w *state) activation(function syntax.Node) *frame {
	for f := w.frame; f != nil && function.Valid(); f = f.up {
		if f.function == function {
			return f
		}
	}
	return w.globals
}
