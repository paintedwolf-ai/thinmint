package engine

import (
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	graphlower "github.com/paintedwolf-ai/thinmint/internal/graph/lower"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// A later declaration can duplicate a name or fill an earlier discovery
// position. Keep only the evidence and numbering inputs, never the graph.
type pendingRow struct {
	group      *Group
	identity   caseIdentity
	scope      string
	hash       [32]byte
	limits     []string
	keys       []findingKey
	cuts       []query.Limit
	warnings   []string
	gates      []Notice
	errors     []Unanalyzed
	diagnostic *Diagnostic
	reporting  []Unanalyzed
}

const maxFileVisits query.Visits = 8_000_000 // 800 rule allowances

type fullScan struct {
	live   *graphlower.Retention
	visits query.Visits
	*Report
	order caseOrder
	slots [][]pendingRow
}

func (s *snapshot) fullFile(path string, p *query.Plan, o Options) (*Report, bool, error) {
	f := fullScan{visits: maxFileVisits, Report: newReport(p.Digest), order: newCaseOrder()}
	failed, found, readable := false, false, false
	_, err := s.read(path, func(block []graphlower.DeclarationRows, live *graphlower.Retention) error {
		f.live = live
		var tests []*graph.Test
		for _, rows := range block {
			if tests == nil {
				tests = rows.Tests[:len(rows.Tests):len(rows.Tests)]
			} else {
				tests = append(tests, rows.Tests...)
			}
		}
		if len(tests) == 0 {
			return nil
		}
		found = true
		if s.parsing != nil && !readable {
			readable = !s.lostTests(path, tests)
		}
		if failed {
			return nil
		}
		var stop error
		failed = !f.guardedFile(path, func() { stop = f.evaluateBlock(p, o, block, tests) })
		if failed {
			f.noteDefect()
		}
		return stop
	})
	if err != nil {
		f = fullScan{}
		return nil, false, err
	}
	lost := s.parsing != nil && !readable && (found || s.lostTests(path, nil))
	// Evaluation failures precede reporting failures, even for a fallback
	// declaration delivered after the surrounding tests.
	later := f.Run.Errors
	f.Run.Errors = nil
	for _, slot := range f.slots {
		for i := range slot {
			f.Run.Errors = append(f.Run.Errors, slot[i].errors...)
		}
	}
	f.Run.Errors = append(f.Run.Errors, later...)
	if !failed && found {
		failed = !f.guardedFile(path, func() { err = f.finish(path) })
		if err != nil {
			f = fullScan{}
			return nil, false, err
		}
	}
	if failed {
		return &Report{Run: Run{Errors: f.Run.Errors}}, lost, nil
	}
	if !found {
		return nil, lost, nil
	}
	return f.Report, lost, nil
}

func (f *fullScan) noteDefect() {
	if len(f.Run.Errors) > 0 {
		f.live.NoteDefect(f.Run.Errors[0].Reason)
	}
}

// All tests sharing an operation are in the same sealed block. Their order
// within it is discovery order, including for replay of a parent's result.
func (f *fullScan) evaluateBlock(p *query.Plan, o Options, block []graphlower.DeclarationRows, tests []*graph.Test) error {
	for _, decl := range block {
		if n := decl.Index + 1 - len(f.slots); n > 0 {
			before := backing(f.slots)
			f.slots = append(f.slots, make([][]pendingRow, n)...)
			if err := f.live.Keep(backing(f.slots) - before); err != nil {
				return err
			}
		}
		const fixed = unsafe.Sizeof(pendingRow{}) + unsafe.Sizeof(Group{})
		if err := f.live.Keep(uint64(len(decl.Tests)) * uint64(fixed)); err != nil {
			return err
		}
		slot := make([]pendingRow, len(decl.Tests))
		f.slots[decl.Index] = slot
		for i, t := range decl.Tests {
			row := &slot[i]
			row.identity = f.order.add(t)
			row.hash = t.DeclarationHash
			row.scope = scopedKey(t, t.Name)
			row.limits = t.Cost.Limits
			g := testGroup(t, row.identity)
			row.group = g
			f.count(t)
			g.pending = row
			f.evaluateTest(p, o, tests, t, g, &f.visits)
			f.noteDefect()
			if f.visits < 0 {
				return f.live.Refuse("evaluation", "visits", uint64(maxFileVisits))
			}
			g.pending = nil
			if f.failed[t] {
				g.Incomplete = true
				delete(f.failed, t)
			}
			row.errors, f.Run.Errors = f.Run.Errors, nil
			if o.Diagnostics {
				f.step("reporting the test", t.Name, t.Span, func() {
					d := diagnostic(g, t)
					row.diagnostic = &d
				})
			}
			row.warnings, f.Run.Warnings = f.Run.Warnings, nil
			row.gates, f.Run.GateCuts = f.Run.GateCuts, nil
			f.noteDefect()
			row.reporting, f.Run.Errors = f.Run.Errors, nil
			if err := f.live.Keep(row.retained()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (f *fullScan) finish(path string) error {
	prev := uint64(0)
	counts := map[string]int{}
	warned := map[string]bool{}
	for _, slot := range f.slots {
		for i := range slot {
			row := &slot[i]
			g := row.group
			g.ID = f.order.id(path, row.identity.id, row.hash)
			first := len(f.Run.Warnings)
			f.Run.recordStops(g.Declaration, row.limits, g.ID, warned)
			now := f.outputBytes()
			if err := f.live.Keep(now - prev + uint64(len(g.ID)) + textSize(f.Run.Warnings[first:])); err != nil {
				return err
			}
			prev = now
		}
	}
	for _, slot := range f.slots {
		for i := range slot {
			row := &slot[i]
			g := row.group
			for _, c := range row.cuts {
				f.Run.addCut(c, g.Declaration, g.ID)
			}
			f.Run.Warnings = append(f.Run.Warnings, row.warnings...)
			f.Run.GateCuts = append(f.Run.GateCuts, row.gates...)
			f.Run.Errors = append(f.Run.Errors, row.reporting...)
			counts[row.scope]++
			first := len(f.Run.Errors)
			f.step("reporting the test", g.Test, g.Declaration, func() {
				g.Test = testLabel(g.Test, counts[row.scope])
				for j, k := range row.keys {
					k.apply(g.ID, &g.Findings[j])
				}
				f.include(g, row.hash)
				if d := row.diagnostic; d != nil {
					d.Test = g.Test
					if d.Trace != nil {
						for j := range d.Trace.Observations {
							d.Trace.Observations[j].Test = g.Test
						}
					}
					f.Diagnostics = append(f.Diagnostics, *d)
				}
			})
			now := f.outputBytes()
			n := now - prev + g.renderedBytes()
			for _, e := range f.Run.Errors[first:] {
				f.live.NoteDefect(e.Reason)
				n += uint64(len(e.Reason))
			}
			if err := f.live.Keep(n); err != nil {
				return err
			}
			prev = now
		}
	}
	return nil
}
