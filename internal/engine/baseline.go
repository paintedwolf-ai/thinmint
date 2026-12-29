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

// comparison pairs one file's current declarations with the base revision.
type comparison struct {
	plan     *query.Plan
	now, was *revisionFile
	prior    map[*graph.Test]*graph.Test
}

type baseState int

const (
	absent baseState = iota
	undecided
	capped
)

// assignFindingOrdinals groups claims by rule. Keep only the requested
// subjects of that rule (at most 32 witnesses and their transferred keys).
type residuals struct {
	rule     string
	shared   baseState
	subjects map[string]baseState
}

func (b *residuals) absence(p *query.Plan, file *revisionFile, t *graph.Test, owner string, remaining []Finding, aliases map[string]string) baseState {
	if file.report.failed[t] {
		return undecided
	}
	rule := remaining[0].Rule
	if b.rule != rule.ID {
		*b = residuals{rule: rule.ID, subjects: make(map[string]baseState)}
		for i := range remaining {
			if remaining[i].Rule.ID != rule.ID {
				break
			}
			if key := remaining[i].key.subject; key != "" {
				b.subjects[key] = absent
				if other := aliases[key]; other != "" {
					b.subjects[other] = absent
				}
			}
		}
		file.report.guarded("comparing the revisions", func() { b.shared = b.evaluate(p, file, t, owner, rule) }, t)
		if file.report.failed[t] {
			return undecided
		}
	}
	key := remaining[0].key.subject
	return max(b.shared, b.subjects[key], b.subjects[aliases[key]])
}

func (b *residuals) note(key string, state baseState) {
	if old, requested := b.subjects[key]; requested && old < state {
		b.subjects[key] = state
	}
}

func (b *residuals) evaluate(p *query.Plan, file *revisionFile, t *graph.Test, owner string, rule query.Rule) baseState {
	a := file.arena()
	result, err := p.EvalRule(rule.ID, rule.Scope, fields{"test": a.wrap(t)}, a.fact, func(n *node, gap query.Omission) bool {
		if n.Data == nil {
			return true
		}
		state := undecided
		if gap&(query.SliceBound|query.ObservationBound) != 0 {
			state = capped
		}
		b.note(digest(rule.ID, owner, bindingKey(n.Data, Finding{Rule: rule}, t.Path)), state)
		if prior := file.report.transfers; prior != nil {
			b.note(prior.alias(n.Data, rule.ID, owner, t.Path), state)
		}
		return false
	})
	if slices.ContainsFunc(result.Cuts, func(c query.Cut) bool { return c.Limit.OmitsAnswers() }) {
		return capped
	}
	if err != nil || result.Unknown != 0 {
		return undecided
	}
	return absent
}

// before decides whether a finding missing from the base identities is new.
func (c *comparison) before(t *graph.Test, g *Group, batch *residuals, findings []Finding, hidden map[any]bool) baseState {
	f := &findings[0]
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
	state := batch.absence(c.plan, c.was, prev, g.ID, findings, nil)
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
func (c *comparison) gone(t *graph.Test, g *Group, batch *residuals, findings []Finding) bool {
	f := &findings[0]
	other := c.was.report.transfers.aliases[f.key.subject]
	if t.Incomplete() || c.now.inputs.uncertain(f.key.subject, f.unkeyed) || c.now.inputs.uncertain(other, f.unkeyed) {
		return false
	}
	return t.Skipped || batch.absence(c.plan, c.now, t, g.ID, findings, c.was.report.transfers.aliases) == absent
}

// compareBase evaluates the base declarations behind the selected tests and
// separates new, existing and undecided findings.
func (r *Report) compareBase(p *query.Plan, o Options, now *revisionFile, old *snapshot, prior priorEvidence, selected []selectedTest) {
	scratch := &Report{transfers: &calleeTransfers{files: prior.sites.before.moves}}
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
				result := p.Eval("test", fields{"test": a.wrap(prev)}, a.fact)
				group.collectMatches(a, result.Matches, scratch.transfers)
			}, prev)
			assignFindingOrdinals(prev.DeclarationHash, group.Findings)
		}
		numbered := slices.Clone(g.Findings)
		assignFindingOrdinals(t.DeclarationHash, numbered)
		var hidden map[any]bool
		if item.prev != nil {
			hidden = c.hiddenSubjects(item.prev, item.test, numbered)
		}
		c.pairClaims(group.Findings, numbered, hidden)
		var earlier residuals
		for i, f := range numbered {
			if f.key.subject == "" {
				r.baseFindingIDs[f.ID] = true
				continue
			}
			switch state := c.before(t, g, &earlier, numbered[i:], hidden); state {
			case undecided, capped:
				r.unprovenNew[f.ID] = true
				if !item.group.acknowledged(o.Acknowledgements, f.ID) && item.group.gates(&f.Rule) && len(f.Assumed) == 0 && (state == capped || item.group.Change == "modified") {
					reason := "base comparison incomplete"
					if state == capped {
						reason = "base comparison capped"
					}
					r.Run.GateCuts = append(r.Run.GateCuts, Notice{f.Span.Path, f.Span.Line, f.Rule.ID, reason})
				} else if f.Rule.Gate {
					r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s: base comparison incomplete", display.Path(f.Span.Path), f.Span.Line, f.Rule.ID))
				}
			}
		}

		var later residuals
		for i, f := range group.Findings {
			if f.key.subject == "" || len(o.Rules) != 0 && !slices.Contains(o.Rules, f.Rule.ID) || levels[f.Rule.Severity] < levels[o.Severity] {
				continue
			}
			if c.gone(t, g, &later, group.Findings[i:]) {
				r.Resolved = append(r.Resolved, ResolvedFinding{ID: f.ID, RuleID: f.Rule.ID, Title: f.Rule.Title, Claim: f.Rule.Claim, Test: item.group.Test, Span: f.Span})
			}
		}
	}
}
