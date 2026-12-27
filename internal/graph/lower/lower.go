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
	maxPaths    = 256
	maxDepth    = 16  // helpers inside helpers
	maxFrames   = 512 // helper calls
	maxNodes    = 100_000
	maxWork     = 8_000_000   // with the tests that it starts
	maxDeclWork = 3 * maxWork // cumulative across all rows of one test

	valueCost = 8 // of a value, beside a step on one path
)

// meanings is what the walk asks about the source.
type meanings interface {
	Identity(syntax.Node) resolve.Identity
	Functions(syntax.Node) ([]syntax.Node, bool, []resolve.Assumption)
	Constant(syntax.Node) (resolve.Constant, bool)
	Kept(field syntax.Node) (calls []syntax.Node, kept bool, assumed []resolve.Assumption)
	Path(at syntax.Node, text string) resolve.Identity
	Touches(syntax.Node) resolve.Touch
	Member(of resolve.Identity, member syntax.Node) resolve.Identity
	Named(of resolve.Identity, name string) resolve.Identity
	Rewritten(resolve.Binding) bool
	InstanceField(resolve.Binding) bool
	BoundReceiver(resolve.Binding) (syntax.Node, []resolve.Assumption)
	Lineage(class syntax.Node) ([]syntax.Node, []resolve.Base, []resolve.Assumption)
	Read(runners []string, known checks.Known, call syntax.Node) (checks.Expression, bool)
	Matcher(runners []string, known checks.Known, value syntax.Node) (checks.Expression, bool)
	Bases(surface, failure string) ([]string, bool)
	Registers(surface string, call resolve.Identity) (row *frameworks.LifecycleRow, argument int)
	Handle(surface, provided string) bool               // whether a provided value can fail the test
	SuiteBase(surface string, id resolve.Identity) bool // whether a base class is a registered lifecycle suite base
	Row(syntax.Node) *frameworks.CheckRow               // of a type or a name that is not called
	TestCode(syntax.Node) (is, known bool)
	LibraryMember(syntax.Node) resolve.LibraryRole
}

type summaryTable struct {
	sync.Map           // summarized to *summary
	bindings  sync.Map // resolve.Binding to its unique address in these summaries
	functions sync.Map // syntax.Node to a shared syntax digest
}

// The same callback can be lowered in many paths or setup invocations.
func (t *summaryTable) functionName(n syntax.Node) string {
	name, ok := t.functions.Load(n)
	if !ok {
		name, _ = t.functions.LoadOrStore(n, sync.OnceValue(func() string { return lifecycle.FunctionName(n) }))
	}
	return name.(func() string)()
}

// binding preserves value equality when merging writes from child summaries.
func (t *summaryTable) binding(w resolve.Binding) *resolve.Binding {
	if p, ok := t.bindings.Load(w); ok {
		return p.(*resolve.Binding)
	}
	value := w
	p, _ := t.bindings.LoadOrStore(w, &value)
	return p.(*resolve.Binding)
}

// Lowerer lowers the tests of one scan. It is safe for concurrent use.
type Lowerer struct {
	meanings
	summaries  *summaryTable
	scan       *lifecycle.Scan
	framework  map[syntax.Node]bool // the functions of the file that it runs by itself
	budget     int                  // the work for one row of a test
	declBudget int                  // the cumulative work across all rows of one test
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

func (p program) SuiteBase(surface string, id resolve.Identity) bool {
	m, ok := p.set.Row(surface, id)
	if !ok {
		return false
	}
	r, _ := m.Lifecycle(frameworks.Call{})
	return r != nil && r.By == "base" && r.Registers == "suite"
}

func (p program) Row(n syntax.Node) *frameworks.CheckRow {
	m, _ := p.set.Row(n.Tree().Surface().Name, p.Identity(n))
	row, _ := m.Check(frameworks.Call{})
	return row
}

// New prepares to lower the tests of a program using the shared lifecycle scan.
func New(p *resolve.Program, set *frameworks.Set, scan *lifecycle.Scan) *Lowerer {
	if scan == nil {
		scan = lifecycle.New(p, set, nil)
	}
	l := with(program{p, set, scan})
	l.scan = scan
	return l
}

func with(m meanings) *Lowerer {
	return &Lowerer{meanings: m, summaries: &summaryTable{}, budget: maxWork, declBudget: maxDeclWork}
}

// running is the same with the functions that the framework runs for these tests:
// the tests, their hooks, and what provides their inputs.
func (l *Lowerer) running(found []*lifecycle.Test) *Lowerer {
	out := *l
	out.framework = map[syntax.Node]bool{}
	var provides func(inputs []lifecycle.Input)
	provides = func(inputs []lifecycle.Input) {
		for _, in := range inputs {
			out.framework[in.Provider] = true
			provides(in.Inputs)
		}
	}
	for _, t := range found {
		out.framework[t.Declaration], out.framework[functionAround(t.Body)] = true, true
		provides(t.Inputs)
		for _, h := range slices.Concat(t.Before, t.After) {
			out.framework[functionAround(h.Body)] = true
			provides(h.Inputs)
		}
	}
	return &out
}

// noting is the same with a record of what the answers rely on.
func (l *Lowerer) noting(on *resolve.Assumptions) *Lowerer {
	from := l.meanings
	if r, ok := from.(relying); ok {
		from = r.meanings
	}
	return &Lowerer{relying{from, on}, l.summaries, l.scan, l.framework, l.budget, l.declBudget}
}

// File lowers the tests of one file. An error names the file and what in it was
// not read. A test that could not be read is there and says so.
func (l *Lowerer) File(t *syntax.Tree, limit uint64) (tests []*graph.Test, open []lifecycle.Unclassified, err error) {
	found, open, err := l.scan.Discover(t)
	if err != nil {
		return nil, nil, err
	}
	tests, err = l.tests(found, t.Path(), limit)
	return tests, open, err
}

// tests lowers each test with those that it starts. A defect in the reading of
// one leaves the others as they are.
func (l *Lowerer) tests(found []*lifecycle.Test, path string, limit uint64) (tests []*graph.Test, err error) {
	l = l.running(found)
	left := fileSpace(limit)
	index := map[*lifecycle.Test]int{}
	started := registrations{}
	for i, t := range found {
		index[t] = i
		if t.Parent != nil && t.Body.Valid() {
			started.add(t)
		}
	}
	lowered := make([][]*graph.Test, len(found))
	for _, inner := range []bool{false, true} {
		for i, t := range found {
			if t.Provisional || (t.Parent != nil) != inner || len(lowered[i]) > 0 {
				continue
			}
			own, ran, failed := l.guarded(t, started, &left)
			if errors.Is(failed, graph.ErrFileLimit) {
				return nil, fmt.Errorf("%s: %w (limit %d bytes)", path, failed, limit)
			}
			if failed != nil {
				err = errors.Join(err, fmt.Errorf("%s: reading the test %s failed: %w", path, fullName(t), failed))
			}
			lowered[i] = own
			for child, all := range ran {
				lowered[index[child]] = all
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
			graph.Settle(r.Unknowns)
		}
		tests = append(tests, lowered[i]...)
	}
	return tests, err
}

// guarded records a failed reading on the test that started it.
func (l *Lowerer) guarded(t *lifecycle.Test, started registrations, left *fileSpace) (own []*graph.Test, ran map[*lifecycle.Test][]*graph.Test, err error) {
	defer func() {
		if at := recover(); at != nil {
			placeholder := lost(t, at)
			if !left.retain(placeholder) {
				own, ran, err = nil, nil, graph.ErrFileLimit
				return
			}
			own, ran, err = []*graph.Test{placeholder}, nil, fmt.Errorf("%v%s", at, struck())
		}
	}()
	return l.runs(t, started, left)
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
	w.test.Fail()
	w.test.Unresolvable(fmt.Sprintf("reading the test failed: %v%s", why, struck()))
	return w.test
}

// unread is a row that is not read, since the same code reached the bound with
// the rows before it.
func unread(t *lifecycle.Test, row *lifecycle.Row, index int) *graph.Test {
	test := &maker{test: &graph.Test{Name: fullName(t), Framework: t.Framework, Lang: t.Declaration.Tree().Surface().Name, Skipped: t.Runs.Never}}
	w := &state{maker: test, scope: scope{ways: ways{maker: test}}}
	w.describes(t, row, index)
	w.test.Cost.Unread = true
	w.declarationLimit(graph.WorkLimit)
	return w.test
}

// fullName is the name of a test after those of the tests that start it.
func fullName(t *lifecycle.Test) string {
	if t.Parent == nil {
		return t.Name
	}
	return fullName(t.Parent) + "/" + t.Name
}

// runs lowers one registered test, once for each row of inputs. It also returns
// the tests that it started, by registration.
func (l *Lowerer) runs(t *lifecycle.Test, started registrations, left *fileSpace) (own []*graph.Test, ran map[*lifecycle.Test][]*graph.Test, err error) {
	ran = map[*lifecycle.Test][]*graph.Test{}
	spent := 0
	for index := range max(1, len(t.Rows)) {
		var row *lifecycle.Row
		if len(t.Rows) > 0 {
			row = &t.Rows[index]
		}
		if spent >= l.declBudget {
			placeholder := unread(t, row, index)
			if !left.retain(placeholder) {
				return nil, nil, graph.ErrFileLimit
			}
			own = append(own, placeholder)
			continue
		}
		limit := min(l.budget, l.declBudget-spent)
		w := l.walk(t, row, index, started, limit)
		for _, member := range w.members {
			if !left.retain(member) {
				return nil, nil, graph.ErrFileLimit
			}
		}
		spent += w.test.Cost.Work
		for child, all := range w.ran {
			ran[child] = append(ran[child], all...)
		}
		own = append(own, w.test)
	}
	return own, ran, nil
}
