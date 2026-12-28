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
	relies *resolve.Assumptions
	*family
	*memory
	knowledge
	scope

	seenDamage  map[*graph.Value]bool // declarations and joins read by this test
	fresh       lengthGuard
	runners     []string                 // the framework that runs the test, if it is known
	handling    []*failure               // active caught failures, innermost last
	speculative bool                     // reading an unreachable arm for its assertions
	replaced    bool                     // a double may answer in the place of any function
	handed      []*closure               // functions this test gives to code that may run them
	callGaps    map[syntax.Node]*callGap // handle-passing calls discovery left open for this test
}

// walker reads the source of one test.
type walker struct{ state }

// live excludes temporary paths used to inspect an unreachable arm.
func (w *walker) live() bool { return w.now.live() && !w.speculative }
