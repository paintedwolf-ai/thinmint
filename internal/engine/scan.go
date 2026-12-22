package engine

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type Options struct {
	Direct                  bool
	Diagnostics             bool
	RequireExamples         bool
	RequireSurfaces         bool
	OrderByClaim            bool
	Paths                   []string
	Workers, Limit          int
	Base, Severity, Explain string
	Rules                   []string
	// Acknowledgements and BaseAcknowledgements are explicit operator-supplied
	// finding ID -> reason maps decoded by the CLI. Never auto-loaded by Scan.
	Acknowledgements     map[string]string
	BaseAcknowledgements map[string]string
	// Frameworks holds the convention tables. Nil means the builtin tables.
	Frameworks *frameworks.Set
}

func digest(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		fmt.Fprintf(h, "%d:%s", len(part), part)
	}
	return fmt.Sprintf("%x", h.Sum(nil))[:24]
}

var levels = map[string]int{"high": 3, "medium": 2, "low": 1}

func higher(x, y string) string {
	if levels[x] > levels[y] {
		return x
	}
	return y
}

func Scan(p *query.Plan, o Options) (*Report, error) {
	if o.Direct && o.Base == "" {
		return nil, fmt.Errorf("--direct requires --changed")
	}
	if levels[o.Severity] == 0 {
		return nil, fmt.Errorf("invalid severity %q (expected low, medium or high)", o.Severity)
	}
	if o.Workers < 0 || o.Workers > 6 {
		return nil, fmt.Errorf("invalid worker count %d (expected 0 to 6)", o.Workers)
	}
	if o.Limit < 0 {
		return nil, fmt.Errorf("invalid limit %d (expected 0 or greater)", o.Limit)
	}
	for _, id := range o.Rules {
		if !slices.ContainsFunc(p.Rules, func(r query.Rule) bool { return id == r.ID }) {
			return nil, fmt.Errorf("unknown rule %q", id)
		}
	}
	base, e := commitRevision(o.Base)
	if e != nil {
		return nil, e
	}
	r := &Report{baseFindingIDs: map[string]bool{}, Run: Run{Schema: "thinmint.report/v1", Version: Version, OperatorVersion: "1", Catalog: p.Digest, Frameworks: o.Frameworks.Digest(), Base: base, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, After: map[string]int{}, Languages: map[string]int{}}, Groups: []*Group{}}
	var current, old *snapshot
	if base != "" && o.Direct {
		baseOIDs, baseBad, err := baseTreeOIDs(base)
		if err != nil {
			return nil, err
		}
		current, e = buildSnapshot("", o.Paths, o.Workers, o.Frameworks, nil, map[string]bool{})
		if e != nil {
			return nil, e
		}
		curSeeds := map[string]bool{}
		seedOIDs := map[string]bool{}
		for p := range current.files {
			if filepath.Base(p) == "go.mod" {
				curSeeds[p] = true
				continue
			}
			if graph.TestFile(p) && current.selected[p] && (baseOIDs[p] != current.oids[p] || baseBad[p] != current.bad[p]) {
				curSeeds[p] = true
				if oid := current.oids[p]; oid != "" {
					seedOIDs[oid] = true
				}
			}
		}
		current.parseWorking(curSeeds, o.Workers)
		oldSeeds := map[string]bool{}
		for p, oid := range baseOIDs {
			if filepath.Base(p) == "go.mod" || curSeeds[p] || (seedOIDs[oid] && !current.tracked[p]) {
				oldSeeds[p] = true
			}
		}
		old, e = buildSnapshot(base, nil, o.Workers, o.Frameworks, current, oldSeeds)
		if e != nil {
			return nil, e
		}
		if e = old.finish(); e != nil {
			return nil, e
		}
		for _, w := range old.warnings {
			r.Run.Warnings = append(r.Run.Warnings, "base "+w)
		}
		if e = current.finish(); e != nil {
			return nil, e
		}
	} else {
		current, e = snapshotOf("", o.Paths, o.Workers, o.Frameworks, nil)
		if e != nil {
			return nil, e
		}
		if base != "" {
			old, e = snapshotOf(base, nil, o.Workers, o.Frameworks, current)
			if e != nil {
				return nil, e
			}
			if e = old.finish(); e != nil {
				return nil, e
			}
			for _, w := range old.warnings {
				r.Run.Warnings = append(r.Run.Warnings, "base "+w)
			}
		}
		if e = current.finish(); e != nil {
			return nil, e
		}
	}
	r.Run.Files = len(current.files)
	r.Run.Support = current.support
	r.Run.Source = current.digest
	r.Run.Warnings = append(r.Run.Warnings, current.warnings...)
	if base == "" {
		if head, err := commitRevision("HEAD"); err == nil && head != "" {
			if headOIDs, headBad, err := baseTreeOIDs(head); err == nil {
				for p := range current.files {
					if graph.TestFile(p) && (headOIDs[p] != current.oids[p] || headBad[p] != current.bad[p]) {
						r.Run.UncommittedTestChanges = true
						break
					}
				}
			}
		}
	}
	r.analyzeFiles(p, o, current, old)
	r.sortGroups(o)
	slices.SortFunc(r.Resolved, func(a, b ResolvedFinding) int {
		if a.Span.Path != b.Span.Path {
			return strings.Compare(a.Span.Path, b.Span.Path)
		}
		if a.Span.Line != b.Span.Line {
			return a.Span.Line - b.Span.Line
		}
		if a.RuleID != b.RuleID {
			return strings.Compare(a.RuleID, b.RuleID)
		}
		return strings.Compare(a.ID, b.ID)
	})
	slices.SortFunc(r.NewlyUnresolved, func(a, b UnresolvedChange) int {
		if a.Span.Path != b.Span.Path {
			return strings.Compare(a.Span.Path, b.Span.Path)
		}
		if a.Span.Line != b.Span.Line {
			return a.Span.Line - b.Span.Line
		}
		return strings.Compare(a.Test, b.Test)
	})
	// Compute acknowledgements and gate verdict over the full unfiltered
	// selection BEFORE applying presentation filters (--severity, --rule,
	// --explain, --limit) so display filters never suppress gating or fabricate
	// stale acknowledgements.
	completeCoverage := o.Base == "" && o.Explain == "" && current.allTestsSelected() &&
		r.Run.Unresolved == 0 && r.Run.Truncated == 0 && len(current.bad) == 0
	r.ApplyAcknowledgements(o.Acknowledgements, o.BaseAcknowledgements, completeCoverage)
	r.fullGated = r.GateFindings(o.Base != "")
	r.fullGatedSet = true
	r.applyPresentationFilters(o)
	r.sortGroups(o)
	if o.Limit > 0 && len(r.Groups) > o.Limit {
		r.Run.OmittedGroups = len(r.Groups) - o.Limit
		r.Groups = r.Groups[:o.Limit]
	}
	for _, g := range r.Groups {
		r.Run.After[g.Severity]++
	}
	if o.Explain != "" && len(r.Groups) == 0 {
		return nil, fmt.Errorf("unknown or stale finding ID")
	}
	return r, nil
}

func uniquePaths(s *snapshot) map[string]string {
	m := map[string]string{}
	if s != nil {
		for path, h := range s.files {
			if _, ok := m[h]; ok {
				m[h] = ""
			} else {
				m[h] = path
			}
		}
	}
	return m
}

// Retain only isolated scalar cases for cross-file comparison on full scans.
// Combine reports in path order so scheduling never affects output.
func (r *Report) analyzeFiles(p *query.Plan, o Options, current, old *snapshot) {
	paths := slices.Sorted(maps.Keys(current.selected))
	reports := make([]*Report, len(paths))
	companions := make([][]companion, len(paths))
	pending := make([][]pendingCase, len(paths))
	workers := o.Workers
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	var left, right map[string]string
	var changed map[string]bool
	var deferredCompanions []int
	if old != nil {
		left, right = uniquePaths(old), uniquePaths(current)
		changed = changedPaths(old, current)
	}
	var work []int
	for i, path := range paths {
		if !graph.TestFile(path) {
			continue
		}
		if old != nil && !changed[path] && !snapshotFileChanged(old, current, path) {
			if o.Direct || (!current.index.MayDependOn(path, changed) && !old.index.MayDependOn(path, changed)) {
				deferredCompanions = append(deferredCompanions, i)
				continue
			}
		}
		work = append(work, i)
	}
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				path := paths[i]
				tests := current.lower(path)
				if len(tests) == 0 {
					continue
				}
				for _, t := range tests {
					companions[i] = append(companions[i], companionCalls(t)...)
				}
				var paired map[*graph.Test]*graph.Test
				var previous []*graph.Test
				ambiguousMove := false
				if old != nil {
					from := path
					if _, ok := old.files[path]; !ok {
						h := current.files[path]
						if candidate, exists := left[h]; exists && !current.tracked[candidate] {
							if candidate != "" && right[h] == path {
								from = candidate
							} else {
								ambiguousMove = true
							}
						}
					}
					previous = old.lower(from)
					paired = pairTests(previous, tests)
					// Byte-identical files preserve declaration order and spans, even
					// when different test callbacks share the same display name.
					if old.files[from] != "" && old.files[from] == current.files[path] && len(previous) == len(tests) {
						for j, t := range tests {
							prior := previous[j]
							if prior.Name == t.Name && prior.Start == t.Start && prior.End == t.End && !prior.ParseLoss() && !t.ParseLoss() {
								paired[t] = prior
							}
						}
					}
				}
				part := &Report{baseFindingIDs: map[string]bool{}, Run: Run{Catalog: p.Digest, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}
				pending[i] = part.analyze(p, o, current, old, tests, previous, paired, ambiguousMove)
				reports[i] = part
			}
		}()
	}
	for _, i := range work {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	r.finishFamilies(p, o, pending)
	for _, part := range reports {
		if part == nil {
			continue
		}
		a, b := &r.Run, part.Run
		a.Tests += b.Tests
		a.Checks += b.Checks
		a.Skipped += b.Skipped
		a.Unrecognized += b.Unrecognized
		a.Unresolved += b.Unresolved
		a.Unknown += b.Unknown
		a.Truncated += b.Truncated
		a.Warnings = append(a.Warnings, b.Warnings...)
		for k, v := range b.Unknowns.Extents {
			a.Unknowns.Extents[k] += v
		}
		for k, v := range b.Unknowns.Causes {
			a.Unknowns.Causes[k] += v
		}
		for k, v := range b.Before {
			a.Before[k] += v
		}
		for k, v := range b.Languages {
			a.Languages[k] += v
		}
		r.Diagnostics = append(r.Diagnostics, part.Diagnostics...)
		r.Groups = append(r.Groups, part.Groups...)
		r.Resolved = append(r.Resolved, part.Resolved...)
		r.NewlyUnresolved = append(r.NewlyUnresolved, part.NewlyUnresolved...)
		for id := range part.baseFindingIDs {
			r.baseFindingIDs[id] = true
		}
	}
	if len(deferredCompanions) > 0 && needsCompanions(r.Groups) {
		if current.parsed != nil {
			rest := map[string]bool{}
			for _, i := range deferredCompanions {
				rest[paths[i]] = true
			}
			current.parseWorking(rest, workers)
			current.lower = current.index.Lowerer(current.tracked)
		}
		cjobs := make(chan int)
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range cjobs {
					for _, t := range current.lower(paths[i]) {
						companions[i] = append(companions[i], companionCalls(t)...)
					}
				}
			}()
		}
		for _, i := range deferredCompanions {
			cjobs <- i
		}
		close(cjobs)
		wg.Wait()
	}
	r.compareIterationEvidence(companions)
}
func changedPaths(old, current *snapshot) map[string]bool {
	out := map[string]bool{}
	for p, h := range current.files {
		if old.files[p] != h || old.bad[p] != current.bad[p] {
			out[p] = true
		}
	}
	for p, h := range old.files {
		if current.files[p] != h || old.bad[p] != current.bad[p] {
			out[p] = true
		}
	}
	for p := range current.tracked {
		if !old.tracked[p] {
			out[p] = true
		}
	}
	for p := range old.tracked {
		if !current.tracked[p] {
			out[p] = true
		}
	}
	return out
}

func needsCompanions(groups []*Group) bool {
	for _, g := range groups {
		for _, f := range g.Findings {
			if f.iterationTarget != "" {
				return true
			}
		}
	}
	return false
}

type selectedTest struct {
	test, prev *graph.Test
	group      *Group
}

func (r *Report) analyze(p *query.Plan, o Options, current, old *snapshot, tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, ambiguousMove bool) []pendingCase {
	testIDs := computeFileIdentities(tests, "")
	selected, groups, families := r.selectTests(o, current, old, tests, previous, paired, ambiguousMove, testIDs)
	r.evaluateTests(p, o, current, old, tests, previous, selected, groups, families, testIDs)
	return r.collectGroups(o, old, selected)
}

func (r *Report) selectTests(o Options, current, old *snapshot, tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, ambiguousMove bool, testIDs map[*graph.Test]string) ([]selectedTest, map[*graph.Test]*Group, map[string][]*graph.Test) {
	priorKeys := map[string]bool{}
	keys := map[string]int{}
	if old != nil {
		for _, t := range previous {
			priorKeys[pairKey(t)] = true
		}
		for _, t := range tests {
			keys[pairKey(t)]++
		}
	}
	var selected []selectedTest
	groups := map[*graph.Test]*Group{}
	counts := map[string]int{}
	families := map[string][]*graph.Test{}
	for _, t := range tests {
		if key := bucket(t); key != "" {
			families[key] = append(families[key], t)
		}
		prev := paired[t]
		pk := pairKey(t)
		reason := ""
		if old != nil {
			reason = changeReason(old, current, prev, t, ambiguousMove || priorKeys[pk] || keys[pk] > 1)
			if snapshotExpectationRewritten(old, current, t) {
				reason = "expectation rewritten"
			}
		}

		// Current declaration identity uses t.Path (separate from rename pairing)
		// and structured enclosing container so full and changed scans agree and
		// same-named tests in distinct containers never collide.
		key := declarationKey(t.Path, t.Container, t.Name)
		counts[key]++
		if !current.selected[t.Path] || old != nil && (reason == "" || o.Direct && reason != "added" && reason != "modified") {
			continue
		}
		r.Run.Tests++
		r.Run.Languages[t.Lang]++
		if t.Skipped {
			r.Run.Skipped++
		}
		if t.Incomplete() {
			r.Run.Unresolved++
			r.Run.Unknowns.Extents[t.Widest().String()]++
			for _, cause := range t.Reasons {
				r.Run.Unknowns.Causes[cause]++
			}
		}
		if len(t.Checks) == 0 && !t.Skipped {
			r.Run.Unrecognized++
		}
		r.Run.Checks += len(t.Checks)
		label := t.Name
		if label == "" {
			label = "anonymous"
		}
		if counts[key] > 1 {
			label += fmt.Sprintf(" #%d", counts[key])
		}
		g := &Group{Change: reason, Incomplete: t.Incomplete(), AmbiguousBase: old != nil && reason == "ambiguous", ID: testIDs[t], Test: label, Language: t.Lang, Declaration: t.Span, Checks: len(t.Checks), Reasons: t.Reasons}
		groups[t] = g
		selected = append(selected, selectedTest{test: t, prev: prev, group: g})
	}
	return selected, groups, families
}

func (r *Report) evaluateTests(p *query.Plan, o Options, current, old *snapshot, tests, previous []*graph.Test, selected []selectedTest, groups map[*graph.Test]*Group, families map[string][]*graph.Test, testIDs map[*graph.Test]string) {
	domains := fileDomains(tests)
	var prevDomains map[string][]domain
	if old != nil && len(previous) > 0 {
		prevDomains = fileDomains(previous)
	}
	type baseEval struct {
		test      *graph.Test
		prev      *graph.Test
		group     *Group
		prevGroup *Group
	}
	var baseEvals []baseEval
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		if !t.Skipped {
			a := newArena()
			a.domains = domains
			a.fileTests = tests
			a.tracked = current.tracked
			root := a.wrap(t)
			r.collect(g, a, p.Eval("test", fields{"test": root}, a.fact))
			for _, c := range t.Checks {
				check := a.wrap(c)
				roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
				r.collect(g, a, p.Eval("assertion", roots, a.fact))
			}
			if o.Diagnostics {
				g.trace = a.operationTrace(t, g)
			}
			if a.observationLimit {
				r.cut(g, "observation limit")
			}
			if a.sliceLimit {
				r.cut(g, "assertion slice limit")
			}
			if a.limited {
				r.cut(g, "check pair limit")
			}
		}
		if prev != nil && !old.bad[prev.Path] && !current.bad[t.Path] {
			if !prev.Incomplete() && t.Incomplete() {
				r.NewlyUnresolved = append(r.NewlyUnresolved, UnresolvedChange{
					Test:    g.Test,
					Span:    g.Declaration,
					Reasons: slices.Clone(t.Reasons),
				})
			}
			if !prev.Skipped {
				prevGroup := &Group{ID: g.ID, Test: g.Test, Language: prev.Lang, Declaration: prev.Span}
				prevRep := &Report{Run: Run{Catalog: p.Digest, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}
				pa := newArena()
				pa.domains = prevDomains
				pa.fileTests = previous
				pa.tracked = old.tracked
				proot := pa.wrap(prev)
				prevRep.collect(prevGroup, pa, p.Eval("test", fields{"test": proot}, pa.fact))
				for _, c := range prev.Checks {
					check := pa.wrap(c)
					roots := fields{"test": proot, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
					prevRep.collect(prevGroup, pa, p.Eval("assertion", roots, pa.fact))
				}
				baseEvals = append(baseEvals, baseEval{test: t, prev: prev, group: g, prevGroup: prevGroup})
			}
			if snapshotExpectationRewritten(old, current, t) {
				g.Change = "expectation rewritten"
			}
			if change := delta(prev, t); change != nil {
				a := newArena()
				r.collect(g, a, p.Eval("change", a.revision(change), a.fact))
				if a.observationLimit {
					r.cut(g, "observation limit")
				}
				if a.sliceLimit {
					r.cut(g, "revision slice limit")
				}
			}
		} else if old != nil && g.AmbiguousBase {
			g.Reasons = append(g.Reasons, "unpaired declaration")
			r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: no unique comparable base", t.Path, t.Line))
		}
	}
	r.compareFamilies(p, testIDs, families, groups, false)
	r.compareRows(p, tests, groups)

	// Evaluate comparable base families and rows so pre-existing family/row
	// findings enter baseFindingIDs (never falsely marked "new") and fixed ones
	// appear in Resolved.
	if old != nil && len(previous) > 0 && len(baseEvals) > 0 {
		prevFamilies := map[string][]*graph.Test{}
		for _, pt := range previous {
			if key := bucket(pt); key != "" {
				prevFamilies[key] = append(prevFamilies[key], pt)
			}
		}
		prevGroups := map[*graph.Test]*Group{}
		for _, be := range baseEvals {
			prevGroups[be.prev] = be.prevGroup
		}
		pathOverride := ""
		if len(tests) > 0 && tests[0].Path != previous[0].Path {
			pathOverride = tests[0].Path
		}
		prevIDs := computeFileIdentities(previous, pathOverride)
		prevFamRep := &Report{Run: Run{Catalog: p.Digest, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}
		prevFamRep.compareFamilies(p, prevIDs, prevFamilies, prevGroups, false)
		prevFamRep.compareRows(p, previous, prevGroups)
	}

	// Reconcile base findings and resolved findings AFTER family/row evaluation.
	// Never report a finding as Resolved if the declaration became unresolved.
	for _, be := range baseEvals {
		assignFindingOrdinals(be.prevGroup.Findings)
		curIDs := map[string]bool{}
		curCopy := slices.Clone(be.group.Findings)
		assignFindingOrdinals(curCopy)
		for _, f := range curCopy {
			curIDs[f.ID] = true
		}
		for _, pf := range be.prevGroup.Findings {
			r.baseFindingIDs[pf.ID] = true
			if be.test.Incomplete() {
				continue
			}
			if len(o.Rules) != 0 && !slices.Contains(o.Rules, pf.Rule.ID) {
				continue
			}
			if levels[pf.Rule.Severity] < levels[o.Severity] {
				continue
			}
			if !curIDs[pf.ID] {
				r.Resolved = append(r.Resolved, ResolvedFinding{
					ID:     pf.ID,
					RuleID: pf.Rule.ID,
					Title:  pf.Rule.Title,
					Claim:  pf.Rule.Claim,
					Test:   be.group.Test,
					Span:   pf.Span,
				})
			}
		}
	}
}

func (r *Report) collectGroups(o Options, old *snapshot, selected []selectedTest) []pendingCase {
	var pending []pendingCase
	for _, item := range selected {
		t, g := item.test, item.group
		if old == nil && len(o.Paths) == 0 && isolated(t) && producer(t).Origin.Production {
			pending = append(pending, r.deferCase(t, g, o))
			continue
		}
		r.include(g, o)
		if o.Diagnostics {
			r.Diagnostics = append(r.Diagnostics, diagnostic(g, t))
		}
	}
	return pending
}
func (r *Report) cut(g *Group, reason string) {
	r.Run.Truncated++
	g.Reasons = append(g.Reasons, reason)
	r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s", g.Declaration.Path, g.Declaration.Line, reason))
}
func assignFindingOrdinals(findings []Finding) {
	slices.SortStableFunc(findings, func(a, b Finding) int {
		if a.Rule.ID != b.Rule.ID {
			return strings.Compare(a.Rule.ID, b.Rule.ID)
		}
		if a.Span.Path != b.Span.Path {
			return strings.Compare(a.Span.Path, b.Span.Path)
		}
		if a.Span.Start != b.Span.Start {
			return a.Span.Start - b.Span.Start
		}
		if a.Span.End != b.Span.End {
			return a.Span.End - b.Span.End
		}
		return strings.Compare(a.Evidence, b.Evidence)
	})
	seenID := map[string]int{}
	for i := range findings {
		base := findings[i].ID
		ord := seenID[base]
		seenID[base] = ord + 1
		if ord > 0 {
			findings[i].ID = digest(base, fmt.Sprintf("#%d", ord))
		}
	}
}

func (r *Report) include(g *Group, _ Options) {
	// Assign deterministic source-order ordinals when a declaration has multiple
	// findings of the same rule with identical binding keys.
	assignFindingOrdinals(g.Findings)

	var before string
	for i := range g.Findings {
		before = higher(before, g.Findings[i].Rule.Severity)
		g.Severity = higher(g.Severity, g.Findings[i].Rule.Severity)
	}
	if before != "" {
		r.Run.Before[before]++
	}
	if len(g.Findings) == 0 {
		return
	}
	// Withhold generated recommendations for incomplete declarations while
	// keeping independent local findings visible.
	if !g.Incomplete {
		for i := range g.Findings {
			populateRecommendation(&g.Findings[i])
		}
	}
	slices.SortStableFunc(g.Findings, func(a, b Finding) int {
		if a.Rule.Severity != b.Rule.Severity {
			return levels[b.Rule.Severity] - levels[a.Rule.Severity]
		}
		if a.Rule.ID == b.Rule.ID {
			return strings.Compare(a.ID, b.ID)
		}
		return strings.Compare(a.Rule.ID, b.Rule.ID)
	})
	r.Groups = append(r.Groups, g)
}

func (r *Report) sortGroups(o Options) {
	slices.SortStableFunc(r.Groups, func(a, b *Group) int {
		if o.OrderByClaim {
			if o.Base != "" {
				if ta, tb := r.groupChangeTier(a), r.groupChangeTier(b); ta != tb {
					return ta - tb
				}
			}
			if ra, rb := GroupClaimRank(a), GroupClaimRank(b); ra != rb {
				return ra - rb
			}
		}
		if a.Severity != b.Severity {
			return levels[b.Severity] - levels[a.Severity]
		}
		if a.Declaration.Path != b.Declaration.Path {
			return strings.Compare(a.Declaration.Path, b.Declaration.Path)
		}
		return a.Declaration.Start - b.Declaration.Start
	})
}

func (r *Report) applyPresentationFilters(o Options) {
	if o.Explain == "" && len(o.Rules) == 0 && o.Severity == "low" {
		return
	}
	kept := make([]*Group, 0, len(r.Groups))
	for _, g := range r.Groups {
		var sev string
		var filtered []Finding
		for _, f := range g.Findings {
			if o.Explain != "" {
				if f.ID != o.Explain {
					continue
				}
			} else if len(o.Rules) != 0 {
				if !slices.Contains(o.Rules, f.Rule.ID) {
					continue
				}
			}
			sev = higher(sev, f.Rule.Severity)
			filtered = append(filtered, f)
		}
		g.Findings = filtered
		g.Severity = sev
		if g.Severity == "" || levels[g.Severity] < levels[o.Severity] {
			continue
		}
		kept = append(kept, g)
	}
	r.Groups = kept
}
func changeReason(a, b *snapshot, old, t *graph.Test, ambiguous bool) string {
	fileChanged := a.files[t.Path] != b.files[t.Path] || a.bad[t.Path] != b.bad[t.Path]
	if old != nil {
		if old.Path != t.Path {
			return "moved"
		}
		if old.DeclarationHash != t.DeclarationHash || old.Skipped != t.Skipped {
			return "modified"
		}
	} else if fileChanged {
		if ambiguous || a.bad[t.Path] || b.bad[t.Path] {
			return "ambiguous"
		}
		return "added"
	}
	deps := t.Dependencies
	if old != nil {
		deps = slices.Concat(deps, old.Dependencies)
	}
	for _, p := range deps {
		if p == t.Path && old != nil && old.ContextHash == t.ContextHash {
			continue
		}
		if a.files[p] != b.files[p] || a.tracked[p] != b.tracked[p] || a.bad[p] != b.bad[p] {
			return "dependency"
		}
	}
	if fileChanged && (a.bad[t.Path] || b.bad[t.Path] || old.ContextHash != t.ContextHash) {
		return "file-only"
	}
	return ""
}

// pairKey returns a length-delimited structural key for pairing and case-pair
// bindings. Top-level tests (no container) keep their leaf name; containerized
// tests hash the container length, each segment, and leaf name so ["a::b"] and
// ["a","b"] never collide.
func pairKey(t *graph.Test) string {
	if t == nil {
		return ""
	}
	if len(t.Container) == 0 {
		return t.Name
	}
	parts := make([]string, 0, len(t.Container)+3)
	parts = append(parts, "container", strconv.Itoa(len(t.Container)))
	parts = append(parts, t.Container...)
	parts = append(parts, t.Name)
	return digest(parts...)
}

func declarationKey(identityPath string, container []string, name string) string {
	if len(container) == 0 {
		return digest(identityPath, name)
	}
	parts := make([]string, 0, len(container)+3)
	parts = append(parts, identityPath, strconv.Itoa(len(container)))
	parts = append(parts, container...)
	parts = append(parts, name)
	return digest(parts...)
}

// duplicateSemanticAnchor builds a formatting-independent semantic digest for
// disambiguating true same-container duplicate test declarations without
// churning on blank lines, comments, or whitespace edits.
func duplicateSemanticAnchor(t *graph.Test) string {
	var parts []string
	if len(t.Checks) > 0 {
		ck := make([]string, len(t.Checks))
		for i, c := range t.Checks {
			ck[i] = canonicalBinding(checkKey(c, false))
		}
		slices.Sort(ck)
		parts = append(parts, "checks", strconv.Itoa(len(ck)))
		parts = append(parts, ck...)
	}
	if len(t.Operations) > 0 {
		ok := make([]string, len(t.Operations))
		for i, op := range t.Operations {
			target := op.StableTarget
			if target == "" {
				target = op.Target
			}
			ok[i] = canonicalBinding(op.Name) + "\x00" + target + "\x00" + valuesKey(op.Arguments, false)
		}
		slices.Sort(ok)
		parts = append(parts, "ops", strconv.Itoa(len(ok)))
		parts = append(parts, ok...)
	}
	if len(parts) > 0 {
		return digest(parts...)
	}
	return fmt.Sprintf("%x", t.DeclarationHash)
}

// computeFileIdentities precomputes stable declaration group IDs once for every
// test in a file before selection. Unique (path, container, name) declarations
// keep a body-independent ID; true same-container duplicates are disambiguated
// by their formatting-independent semantic anchor so inserting a distinct
// sibling never transfers an acknowledgement.
func computeFileIdentities(tests []*graph.Test, pathOverride string) map[*graph.Test]string {
	ids := make(map[*graph.Test]string, len(tests))
	if len(tests) == 0 {
		return ids
	}
	keys := make([]string, len(tests))
	totals := make(map[string]int, len(tests))
	for i, t := range tests {
		path := t.Path
		if pathOverride != "" {
			path = pathOverride
		}
		k := declarationKey(path, t.Container, t.Name)
		keys[i] = k
		totals[k]++
	}
	type dupKey struct {
		declKey string
		anchor  string
	}
	dupOrd := map[dupKey]int{}
	for i, t := range tests {
		k := keys[i]
		if totals[k] <= 1 {
			ids[t] = digest(k, "1")
			continue
		}
		anchor := duplicateSemanticAnchor(t)
		dk := dupKey{declKey: k, anchor: anchor}
		dupOrd[dk]++
		ids[t] = digest(k, "dup", anchor, strconv.Itoa(dupOrd[dk]))
	}
	return ids
}

func pairTests(a, b []*graph.Test) map[*graph.Test]*graph.Test {
	index := func(tests []*graph.Test) map[string]*graph.Test {
		m := map[string]*graph.Test{}
		for _, t := range tests {
			if t.ParseLoss() {
				continue
			}
			k := pairKey(t)
			if _, ok := m[k]; ok {
				m[k] = nil
			} else {
				m[k] = t
			}
		}
		return m
	}
	out := map[*graph.Test]*graph.Test{}
	left, right := index(a), index(b)
	for k, t := range right {
		if t != nil && left[k] != nil {
			out[t] = left[k]
		}
	}
	return out
}
