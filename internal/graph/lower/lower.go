// Package lower turns a test into facts. No other package builds facts from
// source. It walks the common tree once and keeps every path through the test,
// with the values that the paths share.
package lower

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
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
	Functions(syntax.Node) ([]syntax.Node, bool, []resolve.Assumption)
	Constant(syntax.Node) (resolve.Constant, bool)
	Path(at syntax.Node, text string) resolve.Identity
	Touches(syntax.Node) resolve.Touch
	Member(of resolve.Identity, member syntax.Node) resolve.Identity
	Named(of resolve.Identity, name string) resolve.Identity
	Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption)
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
	omitted   *sync.Map // *frameworks.CheckRow to *omitted
	scan      *lifecycle.Scan
}

type program struct {
	*resolve.Program
	set  *frameworks.Set
	scan *lifecycle.Scan
	read *sync.Map // question to *readOnce
}

func (p program) TestCode(n syntax.Node) (is, known bool) { return p.scan.TestCode(n) }

// question is a node that is read for its meaning in the tables.
type question struct {
	node    syntax.Node
	runners string
	matcher bool
}

// readOnce is a reading for which the caller knew nothing of any node that it
// asked about. It holds for every caller that knows as little of them, and all
// share it, so nobody writes to it.
type readOnce struct {
	is    checks.Expression
	ok    bool
	asked []syntax.Node
}

func (p program) Read(runners []string, known checks.Known, call syntax.Node) (checks.Expression, bool) {
	return p.once(question{call, strings.Join(runners, " "), false}, runners, known, checks.Read)
}

func (p program) Matcher(runners []string, known checks.Known, value syntax.Node) (checks.Expression, bool) {
	return p.once(question{value, strings.Join(runners, " "), true}, runners, known, checks.Matcher)
}

func (p program) once(q question, runners []string, known checks.Known, read func(checks.Context, syntax.Node) (checks.Expression, bool)) (checks.Expression, bool) {
	if a, ok := p.read.Load(q); ok {
		a := a.(*readOnce)
		if known == nil || !slices.ContainsFunc(a.asked, func(n syntax.Node) bool { _, ok := known(n); return ok }) {
			return a.is, a.ok
		}
	}
	var asked []syntax.Node
	more := false
	is, ok := read(checks.Context{Program: p.Program, Set: p.set, Runners: runners, Known: func(n syntax.Node) (checks.Held, bool) {
		if !slices.Contains(asked, n) {
			asked = append(asked, n)
		}
		if known == nil {
			return checks.Held{}, false
		}
		held, ok := known(n)
		more = more || ok
		return held, ok
	}}, q.node)
	if !more {
		p.read.Store(q, &readOnce{is, ok, asked})
	}
	return is, ok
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
	l := with(program{p, set, scan, &sync.Map{}})
	l.scan = scan
	return l
}

func with(m meanings) *Lowerer {
	return &Lowerer{meanings: m, summaries: &sync.Map{}, omitted: &sync.Map{}}
}

// noting is the same with a record of what the answers rely on.
func (l *Lowerer) noting(on *reliance) *Lowerer {
	from := l.meanings
	if r, ok := from.(relying); ok {
		from = r.meanings
	}
	return &Lowerer{relying{from, on}, l.summaries, l.omitted, l.scan}
}

// File lowers the tests of one file. An error names the file and what in it was
// not read. A test that could not be read is there and says so.
func (l *Lowerer) File(t *syntax.Tree) (tests []*graph.Test, open []lifecycle.Unclassified, err error) {
	found, open, err := l.scan.Discover(t)
	if err != nil {
		return nil, nil, err
	}
	tests, err = l.tests(found, t.Path())
	return tests, open, err
}

// tests lowers each test with those that it starts. A defect in the reading of
// one leaves the others as they are.
func (l *Lowerer) tests(found []*lifecycle.Test, path string) (tests []*graph.Test, err error) {
	index, parents := map[*lifecycle.Test]int{}, map[*lifecycle.Test]bool{}
	started := map[*lifecycle.Test]map[syntax.Node]*lifecycle.Test{} // by the outermost test and the body
	for i, t := range found {
		index[t], parents[t.Parent] = i, true
		if r := outermost(t); r != t && t.Body.Valid() {
			if started[r] == nil {
				started[r] = map[syntax.Node]*lifecycle.Test{}
			}
			started[r][t.Body] = t
		}
	}
	lowered := make([][]*graph.Test, len(found))
	for _, inner := range []bool{false, true} {
		for i, t := range found {
			if (t.Parent != nil) != inner || len(lowered[i]) > 0 {
				continue
			}
			own, ran, failed := l.guarded(t, started[t])
			if failed != nil {
				err = errors.Join(err, fmt.Errorf("%s: reading the test %s failed: %w", path, fullName(t), failed))
			}
			lowered[i] = own
			for body, all := range ran {
				lowered[index[started[t][body]]] = all
			}
		}
	}
	var losses []syntax.Node
	if len(found) > 0 {
		losses = found[0].Declaration.Tree().Losses()
	}
	for i, t := range found {
		loss := slices.ContainsFunc(losses, func(n syntax.Node) bool { return within(n, t.Declaration) })
		for _, r := range lowered[i] {
			if loss {
				r.Lose()
			}
			r.HasSubtests = parents[t]
		}
		tests = append(tests, lowered[i]...)
	}
	return tests, err
}

// guarded lowers a test. If a defect stops the reading, the test is lost, and a
// test that it would have started is read by itself.
func (l *Lowerer) guarded(t *lifecycle.Test, started map[syntax.Node]*lifecycle.Test) (own []*graph.Test, ran map[syntax.Node][]*graph.Test, err error) {
	defer func() {
		if at := recover(); at != nil {
			own, ran, err = []*graph.Test{lost(t, at)}, nil, fmt.Errorf("%v%s", at, struck())
		}
	}()
	own, ran = l.runs(t, started)
	return own, ran, nil
}

// struck names the line of a defect. It is asked while the program recovers.
func struck() string {
	at := make([]uintptr, 32)
	frames := runtime.CallersFrames(at[:runtime.Callers(2, at)])
	for failed := false; ; {
		f, more := frames.Next()
		inside := strings.HasPrefix(f.Function, "runtime.")
		if failed && !inside {
			return fmt.Sprintf(" (%s:%d)", filepath.Base(f.File), f.Line)
		}
		if failed = failed || f.Function == "runtime.gopanic"; !more {
			return ""
		}
	}
}

// lost is a test that was found and could not be read.
func lost(t *lifecycle.Test, why any) *graph.Test {
	test := &maker{test: &graph.Test{Name: fullName(t), Framework: t.Framework, Lang: t.Declaration.Tree().Surface().Name}}
	w := &state{maker: test, scope: scope{ways: ways{maker: test}}}
	w.describes(t, nil, 0)
	w.test.Lose()
	w.test.Unresolvable(fmt.Sprintf("reading the test failed: %v%s", why, struck()))
	return w.test
}

// fullName is the name of a test after those of the tests that start it.
func fullName(t *lifecycle.Test) string {
	if t.Parent == nil {
		return t.Name
	}
	return fullName(t.Parent) + "/" + t.Name
}

func outermost(t *lifecycle.Test) *lifecycle.Test {
	for t.Parent != nil {
		t = t.Parent
	}
	return t
}

// runs lowers one registered test, once for each row of inputs. It also returns
// the tests that it started, by body.
func (l *Lowerer) runs(t *lifecycle.Test, started map[syntax.Node]*lifecycle.Test) (own []*graph.Test, ran map[syntax.Node][]*graph.Test) {
	ran = map[syntax.Node][]*graph.Test{}
	one := func(row *lifecycle.Row, index int) {
		w := l.walk(t, row, index, started)
		for body, all := range w.ran {
			ran[body] = append(ran[body], all...)
		}
		own = append(own, w.test)
	}
	if len(t.Rows) == 0 {
		one(nil, 0)
	}
	for i := range t.Rows {
		one(&t.Rows[i], i)
	}
	return own, ran
}
