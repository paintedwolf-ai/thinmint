package lower

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// ways is where the walk of one test is: the paths that come there, the exits
// that leave, and the region around them. It joins values and decides none.
type ways struct {
	*maker
	*memory

	now         flow
	out         []leaving
	region      *graph.Region
	ends        *target // the function that is the test
	controls    []*graph.Value
	conditional bool // the region is not entered on every path
	level       int  // how many arms the code is in
	order       int
	fresh       *graph.Value // local sequence from the immediately preceding binding

	watcher
	bounds
}

// watcher knows whether anything looks at how the code being read is left.
type watcher struct {
	watched  int
	watching syntax.Node // the innermost region that looks
	version  int         // goes up with everything a handler could notice
	raisedAt int
	mixing   *wayOut
}

// bounds counts what has a limit.
type bounds struct {
	nodes, frames int
	most          int         // the most paths at one point
	full          bool        // there were too many, and paths no longer split
	statement     syntax.Node // the one being read
	reached       map[string]bool
}

func (w *ways) nextOrder() int {
	w.order++
	return w.order
}

func (w *ways) newRegion(kind string, at syntax.Node, parent *graph.Region) *graph.Region {
	r := &graph.Region{Kind: kind, Parent: parent, Span: w.span(at), Order: w.nextOrder()}
	w.test.Regions = append(w.test.Regions, r)
	return r
}

// in runs code in a region of its own. sometimes says that not every path of
// the region around it enters.
func (w *ways) in(kind string, at syntax.Node, sometimes bool, run func()) *graph.Region {
	return w.enterRegion(w.newRegion(kind, at, w.region), sometimes, run)
}

func (w *ways) enterRegion(r *graph.Region, sometimes bool, run func()) *graph.Region {
	outer, conditional := w.region, w.conditional
	w.region, w.conditional = r, conditional || sometimes
	w.record(r)
	run()
	w.region, w.conditional = outer, conditional
	return r
}
