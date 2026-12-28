// Package lower turns a test into facts. No other package builds facts from
// source. It walks the common tree once and keeps every path through the test,
// with the values that the paths share.
package lower

import (
	"errors"
	"fmt"
	"io/fs"
	"slices"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/defect"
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
		name, _ = t.functions.LoadOrStore(n, sync.OnceValue(func() string { return lifecycle.SyntaxHash(n) }))
	}
	return name.(func() string)()
}

// binding preserves value equality when merging writes and changes from child summaries.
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
	return l.ReadFile(t, limit, nil)
}

// ReadFile delivers each sealed block to consume, or materializes the file if nil.
// The block slice is valid only during the call. A limit error invalidates
// every result, including earlier blocks.
func (l *Lowerer) ReadFile(t *syntax.Tree, limit uint64, consume Consumer) (tests []*graph.Test, open []lifecycle.Unclassified, err error) {
	found, open, err := l.scan.Discover(t)
	if err != nil {
		return nil, nil, err
	}
	tests, err = l.blocks(found, t.Path(), limit, consume)
	return tests, open, err
}

// DeclarationRows keeps a declaration's discovery position, including when
// its rows run under a test declared earlier.
type DeclarationRows struct {
	Index int
	Tests []*graph.Test
}

type fileWalk struct {
	*Lowerer
	left        fileSpace
	effort      *effort
	started     registrations
	pending     map[*lifecycle.Test]int
	block       []DeclarationRows
	interrupted map[*lifecycle.Test]bool
}

// blocks delivers a declaration and all the tests it started together, in
// discovery order within the block. The block slice is borrowed. A file
// refusal invalidates all earlier results.
func (l *Lowerer) blocks(found []*lifecycle.Test, path string, limit uint64, consume Consumer) ([]*graph.Test, error) {
	f := fileWalk{Lowerer: l.running(found), left: fileSpace(limit), pending: map[*lifecycle.Test]int{}, started: registrations{}}
	var kept [][]*graph.Test
	live := Retention{Path: path, Limit: limit}
	if consume == nil {
		kept = make([][]*graph.Test, len(found))
	} else {
		f.effort = &effort{live: &live, remaining: maxTurnover, work: maxFileWork}
	}
	for i, t := range found {
		if t.Parent != nil {
			f.pending[t] = i
			if t.Body.Valid() {
				f.started.add(t)
			}
		}
	}
	var losses []syntax.Node
	if len(found) > 0 {
		losses = found[0].Declaration.Tree().Losses()
	}
	var err error
	for _, inner := range []bool{false, true} {
		for i, t := range found {
			if t.Provisional || (t.Parent != nil) != inner {
				continue
			}
			if _, pending := f.pending[t]; inner && !pending {
				continue
			}
			bytes, failed := f.readBlock(t, i, &live)
			if errors.Is(failed, graph.ErrFileLimit) {
				return nil, failed
			}
			if failed != nil {
				err = errors.Join(err, failed)
			}
			slices.SortFunc(f.block, func(a, b DeclarationRows) int { return a.Index - b.Index })
			for _, rows := range f.block {
				decl := found[rows.Index]
				delete(f.pending, decl)
				// Discovery registers parents before their children. Only a
				// later, separate read needs to know how this block ended.
				if len(f.pending) != 0 && (f.interrupted[t.Parent] || slices.ContainsFunc(rows.Tests, stoppedWalk)) {
					if f.interrupted == nil {
						f.interrupted = make(map[*lifecycle.Test]bool)
					}
					f.interrupted[decl] = true
				}
				if consume == nil {
					kept[rows.Index] = rows.Tests
				}
				loss := slices.ContainsFunc(losses, func(n syntax.Node) bool { return within(n, decl.Declaration) })
				for _, r := range rows.Tests {
					if loss {
						r.Lose()
					}
					graph.Settle(r.Unknowns)
				}
			}
			if consume == nil {
				clear(f.block)
				continue
			}
			if stop := consume(f.block, &live); stop != nil {
				return nil, stop
			}
			clear(f.block)
			live.used -= bytes
		}
	}
	if err != nil {
		err = &fs.PathError{Op: "lower", Path: path, Err: err}
	}
	return slices.Concat(kept...), err
}

// readBlock debits every graph charge, including rows completed before
// recovery. Only the live charge is released after successful consumption.
func (f *fileWalk) readBlock(t *lifecycle.Test, index int, live *Retention) (uint64, error) {
	remaining := fileSpace(live.Limit - live.used)
	if f.effort != nil {
		f.left = min(remaining, f.effort.remaining)
	}
	before := f.left
	err := f.guarded(t, index, live)
	if err == graph.ErrFileLimit {
		if f.effort != nil && before < remaining {
			return 0, live.Refuse("graph turnover", "bytes", maxTurnover)
		}
		return 0, live.Refuse("graph storage", "bytes", live.Limit)
	}
	bytes := before - f.left
	if f.effort != nil {
		f.effort.remaining -= bytes
		live.used += uint64(bytes)
	}
	return uint64(bytes), err
}

// guarded commits all rows or a single failed declaration. Until the whole
// block is known, its children remain available for separate reading.
func (f *fileWalk) guarded(t *lifecycle.Test, index int, live *Retention) (err error) {
	defer func() {
		if at := recover(); at != nil {
			cause := defect.Describe(at)
			err = fmt.Errorf("reading the test %s failed: %s", t.FullName(), cause)
			live.NoteDefect(err.Error())
			if stop := f.effort.require(0); stop != nil {
				err = stop
				return
			}
			placeholder := lost(t, cause)
			if !f.left.retain(placeholder) {
				err = graph.ErrFileLimit
				return
			}
			clear(f.block)
			f.block = append(f.block[:0], DeclarationRows{index, []*graph.Test{placeholder}})
		}
	}()
	own, ran, err := f.runs(t)
	if err != nil {
		return err
	}
	f.block = append(f.block[:0], DeclarationRows{index, own})
	for child, all := range ran {
		i, ok := f.pending[child]
		if !ok || i == index {
			panic("started a subtest without a pending registration")
		}
		f.block = append(f.block, DeclarationRows{i, all})
	}
	return nil
}

// lost is a test that was found and could not be read.
func lost(t *lifecycle.Test, why string) *graph.Test {
	test := &maker{test: &graph.Test{Name: t.FullName(), Framework: t.Framework, Lang: t.Declaration.Tree().Surface().Name}}
	w := &state{maker: test, scope: scope{ways: ways{maker: test}}}
	w.describes(t, nil, 0)
	w.test.Fail()
	w.test.Unresolvable("reading the test failed: " + why)
	return w.test
}

// unread is a row that is not read, since the same code reached the bound with
// the rows before it.
func unread(t *lifecycle.Test, row *lifecycle.Row, index int) *graph.Test {
	test := &maker{test: &graph.Test{Name: t.FullName(), Framework: t.Framework, Lang: t.Declaration.Tree().Surface().Name, Skipped: t.Runs.Never}}
	w := &state{maker: test, scope: scope{ways: ways{maker: test}}}
	w.describes(t, row, index)
	w.test.Cost.Unread = true
	w.declarationLimit(graph.WorkLimit)
	return w.test
}

func stoppedWalk(t *graph.Test) bool {
	return t.Failed() || t.Cost.Unread || slices.ContainsFunc(t.Cost.Limits, graph.StopsReading)
}

// runs lowers one registered test, once for each row of inputs. It also returns
// the tests that it started, by registration.
func (l *fileWalk) runs(t *lifecycle.Test) (own []*graph.Test, ran map[*lifecycle.Test][]*graph.Test, err error) {
	ran = map[*lifecycle.Test][]*graph.Test{}
	effects := siblingRegistrationEffects(t)
	spent := 0
	for index := range max(1, len(t.Rows)) {
		var row *lifecycle.Row
		if len(t.Rows) > 0 {
			row = &t.Rows[index]
		}
		if spent >= l.declBudget {
			placeholder := unread(t, row, index)
			if !l.left.retain(placeholder) {
				return nil, nil, graph.ErrFileLimit
			}
			own = append(own, placeholder)
			continue
		}
		limit := min(l.budget, l.declBudget-spent)
		if err := l.effort.require(limit); err != nil {
			return nil, nil, err
		}
		w := walkRow(l, t, row, index, limit, effects)
		if err := l.effort.require(0); err != nil {
			return nil, nil, err
		}
		// A separate walk can still read the body, but cannot establish
		// that this registration or any start inside it was reached.
		if l.interrupted[t.Parent] {
			for _, member := range w.members {
				member.Record(&graph.Unknown{
					Reason: "reading the parent test stopped before the subtest start could be confirmed",
					Site:   member.Span, Extent: graph.DeclarationExtent, MayExit: true,
				})
				for _, path := range member.Paths {
					path.Unknown = true
				}
			}
		}
		if !share(w.members, w.perhaps, &l.left) {
			return nil, nil, graph.ErrFileLimit
		}
		spent += w.test.Cost.Work
		for child, all := range w.ran {
			ran[child] = append(ran[child], all...)
		}
		own = append(own, w.test)
	}
	return own, ran, nil
}
