// Package lower turns a test into facts. No other package builds facts from
// source. It walks the common tree once and keeps every path through the test,
// with the values that the paths share.
package lower

import (
	"fmt"
	"maps"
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
	Path(at syntax.Node, text string) resolve.Identity
	Touches(syntax.Node) resolve.Touch
	Member(of resolve.Identity, member syntax.Node) resolve.Identity
	Named(of resolve.Identity, name string) resolve.Identity
	Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base)
	Read(runners []string, known checks.Known, call syntax.Node) (checks.Expression, bool)
	Matcher(runners []string, known checks.Known, value syntax.Node) (checks.Expression, bool)
	Bases(surface, failure string) ([]string, bool)
	Registers(surface string, call resolve.Identity) (row *frameworks.LifecycleRow, argument int)
	Handle(surface, provided string) bool // whether a provided value can fail the test
	Row(syntax.Node) *frameworks.CheckRow // of a type or a name that is not called
	TestCode(syntax.Node) (is, known bool)
}

// Lowerer lowers the tests of one scan. It is safe for concurrent use.
type Lowerer struct {
	meanings
	summaries *sync.Map // summarized to *summary
	scan      *lifecycle.Scan
}

type program struct {
	*resolve.Program
	set  *frameworks.Set
	scan *lifecycle.Scan
}

func (p program) TestCode(n syntax.Node) (is, known bool) { return p.scan.TestCode(n) }

func (p program) Read(runners []string, known checks.Known, call syntax.Node) (checks.Expression, bool) {
	return checks.Read(checks.Context{Program: p.Program, Set: p.set, Runners: runners, Known: known}, call)
}

func (p program) Matcher(runners []string, known checks.Known, value syntax.Node) (checks.Expression, bool) {
	return checks.Matcher(checks.Context{Program: p.Program, Set: p.set, Runners: runners, Known: known}, value)
}

func (p program) Bases(surface, failure string) ([]string, bool) {
	return p.set.Bases(surface, failure)
}

func (p program) Handle(surface, provided string) bool { return p.set.Handle(surface, provided) }

func (p program) Row(n syntax.Node) *frameworks.CheckRow {
	m, _ := p.set.Row(n.Tree().Surface().Name, p.Identity(n))
	row, _ := m.Check(frameworks.Call{})
	return row
}

// New prepares to lower the tests of a program. support holds the files that are
// not source.
func New(p *resolve.Program, set *frameworks.Set, support map[string][]byte) *Lowerer {
	scan := lifecycle.New(p, set, support)
	l := with(program{p, set, scan})
	l.scan = scan
	return l
}

func with(m meanings) *Lowerer { return &Lowerer{meanings: m, summaries: &sync.Map{}} }

// noting is the same with a record of what the answers rely on.
func (l *Lowerer) noting(on *reliance) *Lowerer {
	from := l.meanings
	if r, ok := from.(relying); ok {
		from = r.meanings
	}
	return &Lowerer{relying{from, on}, l.summaries, l.scan}
}

// File lowers the tests of one file. An error names the file and means that it
// was not read. It does not mean that the file has no tests.
func (l *Lowerer) File(t *syntax.Tree) (tests []*graph.Test, open []lifecycle.Unclassified, err error) {
	found, open, err := l.scan.Discover(t)
	if err != nil {
		return nil, nil, err
	}
	tests, err = l.tests(found, t.Path())
	if err != nil {
		return nil, nil, err
	}
	return tests, open, nil
}

func (l *Lowerer) tests(found []*lifecycle.Test, path string) (tests []*graph.Test, err error) {
	defer func() {
		if at := recover(); at != nil {
			tests, err = nil, fmt.Errorf("%s: reading a test failed: %v", path, at)
		}
	}()
	inner, parents := map[syntax.Node]bool{}, map[syntax.Node]bool{}
	lowered := make([][]*graph.Test, len(found))
	for _, nested := range []bool{false, true} {
		for i, t := range found {
			if (t.Parent != nil) != nested || inner[t.Body] {
				continue
			}
			if nested {
				parents[t.Parent.Declaration] = true
			}
			lowered[i] = l.runs(t, inner)
		}
	}
	for i, runs := range lowered {
		for _, r := range runs {
			r.HasSubtests = parents[found[i].Declaration]
		}
		tests = append(tests, runs...)
	}
	return tests, nil
}

// runs lowers one registered test, once for each row of inputs.
func (l *Lowerer) runs(t *lifecycle.Test, inner map[syntax.Node]bool) (out []*graph.Test) {
	one := func(row *lifecycle.Row, index int) {
		w := l.walk(t, row, index)
		maps.Copy(inner, w.inner)
		out = append(out, w.test)
	}
	if len(t.Rows) == 0 {
		one(nil, 0)
	}
	for i := range t.Rows {
		one(&t.Rows[i], i)
	}
	return out
}
