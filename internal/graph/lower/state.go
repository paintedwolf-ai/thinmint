package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// state is where the walk of one test is and what holds there. It reads no
// source.
type state struct {
	*Lowerer
	*maker
	relies *resolve.Assumptions
	*family
	*memory
	knowledge
	scope

	fresh    lengthGuard
	runners  []string                 // the framework that runs the test, if it is known
	handling []*failure               // active caught failures, innermost last
	replaced bool                     // a double may answer in the place of any function
	handed   []*closure               // functions this test gives to code that may run them
	callGaps map[syntax.Node]*callGap // handle-passing calls discovery left open for this test
	streams  []string                 // output that the runner or a fixture can observe
}

// walker reads the source of one test.
type walker struct{ state }
