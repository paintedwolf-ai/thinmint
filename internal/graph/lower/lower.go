// Package lower turns a test into facts. No other package builds facts from
// source. It walks the common tree once and keeps every path through the test,
// with the values that the paths share.
package lower

import (
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/checks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
	"github.com/paintedwolf-ai/thinmint/internal/syntax/resolve"
)

// The bounds of one test. Reaching one is an unknown that names it.
const (
	maxPaths  = 256
	maxDepth  = 16  // helpers inside helpers
	maxFrames = 512 // helper calls
	maxNodes  = 100_000
)

// meanings is what the walk asks about the source.
type meanings interface {
	Identity(syntax.Node) resolve.Identity
	Functions(syntax.Node) ([]syntax.Node, bool)
	Constant(syntax.Node) (resolve.Constant, bool)
	Touches(syntax.Node) resolve.Touch
	Member(of resolve.Identity, member syntax.Node) resolve.Identity
	Named(of resolve.Identity, name string) resolve.Identity
	Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base)
	Read(known checks.Known, call syntax.Node) (checks.Expression, bool)
	Row(syntax.Node) *frameworks.CheckRow // of a type or a name that is not called
}

// Lowerer lowers the tests of one scan. It is safe for concurrent use.
type Lowerer struct {
	meanings
	summaries sync.Map // syntax.Node to *summary
}

type program struct {
	*resolve.Program
	set *frameworks.Set
}

func (p program) Read(known checks.Known, call syntax.Node) (checks.Expression, bool) {
	return checks.Read(p.Program, p.set, known, call)
}

func (p program) Row(n syntax.Node) *frameworks.CheckRow {
	m, _ := p.set.Row(n.Tree().Surface().Name, p.Identity(n))
	row, _ := m.Check(frameworks.Call{})
	return row
}

// New prepares to lower the tests of a program.
func New(p *resolve.Program, set *frameworks.Set) *Lowerer {
	return &Lowerer{meanings: program{p, set}}
}

// Test lowers one test.
func (l *Lowerer) Test(t *lifecycle.Test) *graph.Test {
	return l.walk(t).test
}

// walker lowers one test.
type walker struct {
	*Lowerer
	test  *graph.Test
	rules *language.Rules

	now    flow
	out    []leaving
	region *graph.Region
	ends   *target // the function that is the test
	place

	controls    []*graph.Value
	conditional bool     // the region is not entered on every path
	handling    *failure // what the innermost handler caught

	watcher
	memory
	bounds
	order int
}

// watcher knows whether anything looks at how the code being read is left.
type watcher struct {
	watched  int
	watching syntax.Node // the innermost region that looks
	version  int         // goes up with everything a handler could notice
	raisedAt int
}

// bounds counts what has a limit.
type bounds struct {
	nodes, frames int
	most          int         // the most paths at one point
	full          bool        // there were too many, and paths no longer split
	reading       syntax.Node // the statement
	reached       map[string]bool
}

func (l *Lowerer) walk(t *lifecycle.Test) *walker {
	surface := t.Declaration.Tree().Surface()
	w := &walker{
		Lowerer: l,
		test:    &graph.Test{Name: t.Name, Framework: t.Framework, Lang: surface.Name},
		rules:   &surface.Rules,
		now:     flow{paths: []path{{}}, env: &env{}},
		memory:  newMemory(),
		bounds:  bounds{reached: map[string]bool{}},
	}
	w.test.Span = w.span(t.Declaration)
	w.region = w.newRegion("body", t.Declaration, nil)
	w.body(t)
	w.uncalled()
	w.finish()
	return w
}

func (w *walker) body(t *lifecycle.Test) {
	if !t.Body.Valid() {
		w.unknown(unknown{reason: "the body is outside the tree", at: t.Declaration, extent: graph.DeclarationExtent, mayCheck: true, mayExit: true})
		return
	}
	w.frame = w.globals
	f := &frame{function: functionAround(t.Body), up: w.globals}
	w.activate(f, func() *graph.Value { return w.run(t.Body) })
}

func (w *walker) span(n syntax.Node) graph.Span {
	s := n.Span()
	return graph.Span{Path: n.Tree().Path(), Line: s.Line, Column: s.Column, Start: s.Start, End: s.End}
}

func (w *walker) nextOrder() int {
	w.order++
	return w.order
}

func (w *walker) newRegion(kind string, at syntax.Node, parent *graph.Region) *graph.Region {
	r := &graph.Region{Kind: kind, Parent: parent, Span: w.span(at), Order: w.nextOrder()}
	w.test.Regions = append(w.test.Regions, r)
	return r
}

// in runs code in a region of its own. sometimes says that not every path of
// the region around it enters.
func (w *walker) in(kind string, at syntax.Node, sometimes bool, run func()) *graph.Region {
	outer, conditional := w.region, w.conditional
	r := w.newRegion(kind, at, outer)
	w.region, w.conditional = r, conditional || sometimes
	w.record(r)
	run()
	w.region, w.conditional = outer, conditional
	return r
}

func (w *walker) keep(v *graph.Value) *graph.Value {
	w.test.Values = append(w.test.Values, v)
	return v
}
