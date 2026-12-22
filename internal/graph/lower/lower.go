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
	Read(runners []string, known checks.Known, call syntax.Node) (checks.Expression, bool)
	Matcher(runners []string, known checks.Known, value syntax.Node) (checks.Expression, bool)
	Row(syntax.Node) *frameworks.CheckRow // of a type or a name that is not called
}

// Lowerer lowers the tests of one scan. It is safe for concurrent use.
type Lowerer struct {
	meanings
	summaries sync.Map // summarized to *summary
}

type program struct {
	*resolve.Program
	set *frameworks.Set
}

func (p program) Read(runners []string, known checks.Known, call syntax.Node) (checks.Expression, bool) {
	return checks.Read(checks.Context{Program: p.Program, Set: p.set, Runners: runners, Known: known}, call)
}

func (p program) Matcher(runners []string, known checks.Known, value syntax.Node) (checks.Expression, bool) {
	return checks.Matcher(checks.Context{Program: p.Program, Set: p.set, Runners: runners, Known: known}, value)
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

func (l *Lowerer) walk(t *lifecycle.Test) *walker {
	surface := t.Declaration.Tree().Surface()
	w := &walker{state{
		Lowerer: l,
		test:    &graph.Test{Name: t.Name, Framework: t.Framework, Lang: surface.Name},
		kinds:   kinds{l.meanings, &surface.Rules},
		now:     flow{paths: []path{{}}, env: &env{}},
		memory:  newMemory(),
		bounds:  bounds{reached: map[string]bool{}},
	}}
	if t.Framework != "" {
		w.runners = []string{t.Framework}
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
