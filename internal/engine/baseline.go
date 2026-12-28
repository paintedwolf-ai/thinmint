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
	inputs   inputIndex
	report   *Report // of this revision
	calls    map[string]*callSyntax
}

func fileAt(r *Report, s *snapshot, tests []*graph.Test) *revisionFile {
	return &revisionFile{report: r, snapshot: s, tests: tests}
}

func (f *revisionFile) arena() *arena {
	a := newArena()
	a.fileTests = f.tests
	return a
}

// absence checks whether an unmatched claim about t could have been missed.
// The same callback decides whether an unknown candidate is that claim.
func (f *revisionFile) absence(p *query.Plan, rule query.Rule, t *graph.Test, same func(any, *calleeTransfers) bool) baseState {
	if f.report.failed[t] {
		return undecided
	}
	state := undecided
	f.report.guarded("comparing the revisions", func() { state = f.checkAbsence(p, rule, t, same) }, t)
	return state
}

func (f *revisionFile) checkAbsence(p *query.Plan, rule query.Rule, t *graph.Test, same func(any, *calleeTransfers) bool) baseState {
	a := f.arena()
	roots := fields{"test": a.wrap(t)}
	result, err := p.EvalRule(rule.ID, rule.Scope, roots, a.fact)
	if slices.ContainsFunc(result.Cuts, func(c query.Cut) bool { return c.Limit.OmitsAnswers() }) {
		return capped
	}
	if err != nil || a.observationLimit || a.sliceLimit {
		return undecided
	}
	if result.Unknown == 0 {
		return absent
	}
	trace, err := p.TraceRule(rule.ID, rule.Scope, roots, a.fact)
	if err != nil || trace.Incomplete || trace.BudgetExhausted || trace.BindingsTruncated {
		return undecided
	}
	for _, b := range trace.Bindings {
		if b.Truth == query.Unknown && same(b.Subject.Data, f.report.transfers) {
			return undecided
		}
	}
	return absent
}

// comparison pairs one file's current declarations with the base revision.
type comparison struct {
	plan     *query.Plan
	now, was *revisionFile
	prior    map[*graph.Test]*graph.Test
}

func (c *comparison) sameClaim(f Finding, owner, path string) func(any, *calleeTransfers) bool {
	return func(data any, prior *calleeTransfers) bool {
		candidate := Finding{Rule: f.Rule, Evidence: evidence(data)}
		subject := digest(f.Rule.ID, owner, bindingKey(data, candidate, path))
		if f.key.subject == subject {
			return true
		}
		if prior != nil {
			return prior.alias(data, f.Rule.ID, owner, path) == f.key.subject
		}
		return c.was.report.transfers.aliases[f.key.subject] == subject
	}
}

type baseState int

const (
	absent baseState = iota
	undecided
	capped
)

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
	state := c.was.absence(c.plan, f.Rule, prev, c.sameClaim(f, g.ID, prev.Path))
	if state == absent && (hidden[f.subject] || c.was.inputs.uncertain(f.key.subject, f.unkeyed)) {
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
	other := c.was.report.transfers.aliases[f.key.subject]
	if t.Incomplete() || c.now.inputs.uncertain(f.key.subject, f.unkeyed) || c.now.inputs.uncertain(other, f.unkeyed) {
		return false
	}
	return t.Skipped || c.now.absence(c.plan, f.Rule, t, c.sameClaim(f, g.ID, t.Path)) == absent
}

// compareBase evaluates the base declarations behind the selected tests and
// separates new, existing and undecided findings.
func (r *Report) compareBase(p *query.Plan, o Options, now *revisionFile, old *snapshot, prior priorEvidence, selected []selectedTest) {
	scratch := &Report{transfers: &calleeTransfers{files: prior.sites.before.moves}, Run: Run{Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}}}
	defer func() {
		for _, e := range scratch.Run.Errors {
			r.Run.Errors = append(r.Run.Errors, Unanalyzed{Path: e.Path, Reason: inBase + e.Reason})
		}
	}()
	was := fileAt(scratch, old, prior.tests)
	c := &comparison{plan: p, now: now, was: was, prior: prior.paired}
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		scratch.transfers.aliases = nil
		group := &Group{ID: g.ID, Test: g.Test}
		if prev != nil && !prev.Skipped && !c.unreadable(prev, t) {
			group.Language, group.Declaration = prev.Lang, prev.Span
			scratch.guarded("evaluating the test", func() {
				a := was.arena()
				scratch.collect(group, a, p.Eval("test", fields{"test": a.wrap(prev)}, a.fact))
			}, prev)
			assignFindingOrdinals(prev.DeclarationHash, group.Findings)
		}
		numbered := slices.Clone(g.Findings)
		assignFindingOrdinals(t.DeclarationHash, numbered)
		c.pairClaims(group.Findings, numbered)
		var hidden map[any]bool
		for _, f := range numbered {
			if f.key.subject == "" {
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

		for _, f := range group.Findings {
			if f.key.subject == "" || len(o.Rules) != 0 && !slices.Contains(o.Rules, f.Rule.ID) || levels[f.Rule.Severity] < levels[o.Severity] {
				continue
			}
			if c.gone(item.test, item.group, f) {
				r.Resolved = append(r.Resolved, ResolvedFinding{ID: f.ID, RuleID: f.Rule.ID, Title: f.Rule.Title, Claim: f.Rule.Claim, Test: item.group.Test, Span: f.Span})
			}
		}
	}
}
