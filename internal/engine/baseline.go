package engine

import (
	"fmt"
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/display"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

// revisionFile is one file at one revision, ready for rule evaluation.
type revisionFile struct {
	snapshot *snapshot
	tests    []*graph.Test
	groups   map[*graph.Test]*Group
	report   *Report // of this revision
	calls    map[string]*callSyntax
}

func fileAt(r *Report, s *snapshot, tests []*graph.Test, groups map[*graph.Test]*Group) *revisionFile {
	return &revisionFile{report: r, snapshot: s, tests: tests, groups: groups}
}

func (f *revisionFile) arena() *arena {
	a := newArena()
	a.fileTests = f.tests
	return a
}

// absence checks whether an unmatched claim about t could have been missed.
// The same callback decides whether an unknown candidate is that claim.
func (f *revisionFile) absence(p *query.Plan, rule query.Rule, t *graph.Test, same func(any) bool) baseState {
	if f.report.failed[t] {
		return undecided
	}
	state := undecided
	f.report.guarded("comparing the revisions", func() { state = f.checkAbsence(p, rule, t, same) }, t)
	return state
}

func (f *revisionFile) checkAbsence(p *query.Plan, rule query.Rule, t *graph.Test, same func(any) bool) baseState {
	a := f.arena()
	roots := fields{"test": a.wrap(t)}
	result, err := p.EvalRule(rule.ID, rule.Scope, roots, a.fact)
	limited := false
	for _, cut := range result.Cuts {
		if cut.Limit.Evidence() {
			limited = true
		} else if cut.Limit.OmitsAnswers() {
			return capped
		}
	}
	if err != nil {
		return undecided
	}
	if result.Unknown == 0 {
		return absent
	}
	trace, err := p.TraceRule(rule.ID, rule.Scope, roots, a.fact)
	if err != nil || trace.BudgetExhausted || trace.BindingsTruncated {
		// A truncated trace cannot exclude this claim from the capped answers.
		if limited {
			return capped
		}
		return undecided
	}
	if trace.SelectorLimited {
		return capped
	}
	state := absent
	if trace.Incomplete {
		state = undecided
	}
	for _, b := range trace.Bindings {
		if b.Truth == query.Unknown && same(b.Subject.Data) {
			if b.Limited {
				return capped
			}
			state = undecided
		}
	}
	return state
}

// comparison pairs one file's current declarations with the base revision.
type comparison struct {
	plan     *query.Plan
	now, was *revisionFile
	prior    map[*graph.Test]*graph.Test
}

func sameClaim(f Finding, owner, path string) func(any) bool {
	return func(data any) bool {
		return f.key == digest(f.Rule.ID, owner, bindingKey(data, Finding{Rule: f.Rule, Evidence: evidence(data)}, path))
	}
}

type baseState int

const (
	absent baseState = iota
	undecided
	capped
)

// An unpaired finding cannot establish a change if the opposite
// revision has the same binding but either input lacks a stable identity.
func uncertainInputs(f Finding, other *Group) bool {
	if other == nil {
		return false
	}
	for i := range other.Findings {
		candidate := &other.Findings[i]
		if f.key == candidate.key && (f.unkeyed || candidate.unkeyed) {
			return true
		}
	}
	return false
}

// before decides whether a finding missing from the base identities is new.
func (c *comparison) before(t *graph.Test, g *Group, f Finding, hidden map[any]bool) baseState {
	if f.Rule.Scope == "change" || g.AmbiguousBase {
		return absent
	}
	prev := c.prior[t]
	if prev == nil || prev.Skipped {
		return absent
	}
	if c.unreadable(prev, t) {
		return undecided
	}
	state := c.was.absence(c.plan, f.Rule, prev, sameClaim(f, g.ID, prev.Path))
	if state == absent && hidden[f.subject] {
		return undecided
	}
	if state == absent && uncertainInputs(f, c.was.groups[prev]) {
		return undecided
	}
	return state
}

func (c *comparison) unreadable(prev, t *graph.Test) bool {
	return c.was.snapshot.bad[prev.Path] || c.now.snapshot.bad[t.Path]
}

// gone reports whether a base finding was removed rather than hidden by an
// unresolved, ambiguous or partially evaluated current declaration.
func (c *comparison) gone(t *graph.Test, g *Group, f Finding) bool {
	if t.Incomplete() || uncertainInputs(f, g) {
		return false
	}
	return t.Skipped || c.now.absence(c.plan, f.Rule, t, sameClaim(f, g.ID, t.Path)) == absent
}

// compareBase evaluates the base declarations behind the selected tests and
// separates new, existing and undecided findings.
func (r *Report) compareBase(p *query.Plan, o Options, now *revisionFile, old *snapshot, previous []*graph.Test, paired map[*graph.Test]*graph.Test, selected []selectedTest) {
	scratch := &Report{Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
	defer func() {
		for _, e := range scratch.Run.Errors {
			r.Run.Errors = append(r.Run.Errors, Unanalyzed{Path: e.Path, Reason: inBase + e.Reason})
		}
	}()
	was := fileAt(scratch, old, previous, map[*graph.Test]*Group{})
	c := &comparison{plan: p, now: now, was: was, prior: paired}
	var evaluated []selectedTest
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		if prev == nil || prev.Skipped || c.unreadable(prev, t) {
			continue
		}
		group := &Group{ID: g.ID, Test: g.Test, Language: prev.Lang, Declaration: prev.Span}
		scratch.guarded("evaluating the test", func() {
			a := was.arena()
			scratch.collect(group, a, p.Eval("test", fields{"test": a.wrap(prev)}, a.fact))
		}, prev)
		was.groups[prev] = group
		evaluated = append(evaluated, item)
	}
	unmatched := map[string]bool{}
	for t, g := range was.groups {
		assignFindingOrdinals(t.DeclarationHash, g.Findings)
		for _, f := range g.Findings {
			unmatched[f.occurrence] = true

		}
	}

	for _, item := range selected {
		numbered := slices.Clone(item.group.Findings)
		assignFindingOrdinals(item.test.DeclarationHash, numbered)
		var hidden map[any]bool
		for _, f := range numbered {
			if unmatched[f.occurrence] {
				delete(unmatched, f.occurrence)
				r.baseFindingIDs[f.ID] = true
				continue
			}
			if hidden == nil && f.subject != nil && item.prev != nil {
				hidden = c.hiddenSubjects(item.prev, item.test, numbered)
			}
			switch state := c.before(item.test, item.group, f, hidden); state {
			case undecided, capped:
				r.unprovenNew[f.ID] = true
				if _, ack := o.Acknowledgements[f.ID]; state == capped && !ack && item.group.gates(&f.Rule) && len(f.Assumed) == 0 {
					r.Run.GateCuts = append(r.Run.GateCuts, Notice{f.Span.Path, f.Span.Line, f.Rule.ID, "base comparison capped"})
				} else if f.Rule.Gate {
					r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s: base comparison incomplete", display.Path(f.Span.Path), f.Span.Line, f.Rule.ID))
				}
			}
		}

	}
	for _, item := range evaluated {
		for _, f := range was.groups[item.prev].Findings {
			if !unmatched[f.occurrence] || len(o.Rules) != 0 && !slices.Contains(o.Rules, f.Rule.ID) || levels[f.Rule.Severity] < levels[o.Severity] {
				continue
			}
			if c.gone(item.test, item.group, f) {
				r.Resolved = append(r.Resolved, ResolvedFinding{ID: f.ID, RuleID: f.Rule.ID, Title: f.Rule.Title, Claim: f.Rule.Claim, Test: item.group.Test, Span: f.Span})
			}
		}
	}
}
