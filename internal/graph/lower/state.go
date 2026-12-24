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
	callGaps map[syntax.Node]*callGap // handle-passing calls discovery left open for this test
	prints   bool                     // the runner checks standard output against the test's expected output
}

// walker reads the source of one test.
type walker struct{ state }
