package engine

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/evaluation"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

type Options struct {
	Direct                      bool
	TypeScript                  string
	Compiler                    bool
	Diagnostics                 bool
	Paths                       []string
	Workers, Limit              int
	Base, At, Severity, Explain string
	Rules                       []string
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
	at, e := commitRevision(o.At)
	if e != nil {
		return nil, e
	}
	r := &Report{Run: Run{TypeScript: o.TypeScript != "", Compiler: o.Compiler, Schema: "thinmint.report/v1", Version: Version, OperatorVersion: "1", Catalog: p.Digest, Frameworks: o.Frameworks.Digest(), Base: base, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, After: map[string]int{}, Languages: map[string]int{}}, Groups: []*Group{}}
	var current, old *snapshot
	if base != "" && at == "" && o.Direct && o.TypeScript == "" {
		baseOIDs, baseBad, err := baseTreeOIDs(base)
		if err != nil {
			return nil, err
		}
		current, e = buildSnapshot("", o.Paths, o.Workers, o.Compiler, o.TypeScript, o.Frameworks, nil, map[string]bool{})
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
		old, e = buildSnapshot(base, nil, o.Workers, o.Compiler, o.TypeScript, o.Frameworks, current, oldSeeds)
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
		current, e = snapshotOf(at, o.Paths, o.Workers, o.Compiler, o.TypeScript, o.Frameworks, nil)
		if e != nil {
			return nil, e
		}
		if base != "" {
			old, e = snapshotOf(base, nil, o.Workers, o.Compiler, o.TypeScript, o.Frameworks, current)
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
	r.analyzeFiles(p, o, current, old)
	slices.SortStableFunc(r.Groups, func(a, b *Group) int {
		if a.Severity != b.Severity {
			return levels[b.Severity] - levels[a.Severity]
		}
		if a.Declaration.Path != b.Declaration.Path {
			return strings.Compare(a.Declaration.Path, b.Declaration.Path)
		}
		return a.Declaration.Start - b.Declaration.Start
	})
	if o.Limit > 0 && len(r.Groups) > o.Limit {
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
	sourcesChanged := false
	if old != nil {
		left, right = uniquePaths(old), uniquePaths(current)
		changed = changedPaths(old, current)
		sourcesChanged = !maps.Equal(old.production, current.production)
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
				part := &Report{Run: Run{Catalog: p.Digest, Unknowns: UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}}, Before: map[string]int{}, Languages: map[string]int{}}}
				pending[i] = part.analyze(p, o, current, old, tests, previous, paired, ambiguousMove, sourcesChanged)
				reports[i] = part
			}
		}()
	}
	for _, i := range work {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	r.finishFamilies(p, o, current, pending)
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
		a.Observations += b.Observations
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
		r.Inventory = append(r.Inventory, part.Inventory...)
		r.Diagnostics = append(r.Diagnostics, part.Diagnostics...)
		r.Groups = append(r.Groups, part.Groups...)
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

func (r *Report) analyze(p *query.Plan, o Options, current, old *snapshot, tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, ambiguousMove, sourcesChanged bool) []pendingCase {
	selected, groups, families := r.selectTests(o, current, old, tests, previous, paired, ambiguousMove)
	r.evaluateTests(p, o, current, old, tests, selected, groups, families, sourcesChanged)
	return r.recordInventory(o, current, old, selected)
}

func (r *Report) selectTests(o Options, current, old *snapshot, tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, ambiguousMove bool) ([]selectedTest, map[*graph.Test]*Group, map[string][]*graph.Test) {
	priorNames := map[string]bool{}
	names := map[string]int{}
	if old != nil {
		for _, t := range previous {
			priorNames[t.Name] = true
		}
		for _, t := range tests {
			names[t.Name]++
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
		reason := ""
		if old != nil {
			reason = changeReason(old, current, prev, t, ambiguousMove || priorNames[t.Name] || names[t.Name] > 1)
			if snapshotExpectationRewritten(old, current, t) {
				reason = "expectation rewritten"
			}
		}

		identity := t.Path
		if prev != nil {
			identity = prev.Path
		}
		key := digest(identity, t.Name)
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
		g := &Group{Change: reason, ID: digest(key, fmt.Sprint(counts[key])), Test: label, Language: t.Lang, Declaration: t.Span, Checks: len(t.Checks), Reasons: t.Reasons}
		groups[t] = g
		selected = append(selected, selectedTest{test: t, prev: prev, group: g})
	}
	return selected, groups, families
}

func (r *Report) evaluateTests(p *query.Plan, o Options, current, old *snapshot, tests []*graph.Test, selected []selectedTest, groups map[*graph.Test]*Group, families map[string][]*graph.Test, sourcesChanged bool) {
	domains := fileDomains(tests)
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		if !t.Skipped {
			a := newArena()
			a.domains = domains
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
			g.strongest, g.completeProd = a.strongestProductionKinds(t)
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
			if snapshotExpectationRewritten(old, current, t) {
				g.Change = "expectation rewritten"
			}
			if !parseLoss(prev) && !parseLoss(t) {
				g.delta = checkDelta(prev, t, sourcesChanged)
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
		} else if old != nil {
			g.Reasons = append(g.Reasons, "unpaired declaration")
			r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: no unique comparable base", t.Path, t.Line))
		}
	}
	r.compareFamilies(p, families, groups, false)
	r.compareRows(p, tests, groups)
}

func (r *Report) recordInventory(o Options, current, old *snapshot, selected []selectedTest) []pendingCase {
	var pending []pendingCase
	for _, item := range selected {
		t, g := item.test, item.group
		if old == nil && len(o.Paths) == 0 && isolated(t) && producer(t).Origin.Production {
			pending = append(pending, r.deferCase(t, g, o))
			continue
		}
		r.include(g, t, current.files[t.Path], o)
	}
	return pending
}
func (r *Report) cut(g *Group, reason string) {
	r.Run.Truncated++
	g.Reasons = append(g.Reasons, reason)
	r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s", g.Declaration.Path, g.Declaration.Line, reason))
}
func (r *Report) include(g *Group, t *graph.Test, hash string, o Options) {
	var before string
	unit := evaluation.Unit{Change: g.Change, Framework: t.Framework, Declaration: g.Test, Path: t.Path, Line: t.Line, SourceHash: hash, Language: t.Lang, Tier: "quiet", Rules: []string{}, Strongest: g.strongest, Delta: g.delta}
	if t.Incomplete() || len(t.Checks) == 0 || len(g.Reasons) > 0 {
		unit.Tier = "unresolved"
	}
	if t.Skipped {
		unit.Tier = "skipped"
	}
	keep := g.Findings[:0]
	for _, f := range g.Findings {
		before = higher(before, f.Rule.Severity)
		if f.Rule.Observation {
			r.Run.Observations++
		}
		if o.Explain != "" {
			if f.ID != o.Explain {
				continue
			}
		} else if len(o.Rules) != 0 {
			if !slices.Contains(o.Rules, f.Rule.ID) {
				continue
			}
		}
		g.Severity = higher(g.Severity, f.Rule.Severity)
		if !slices.Contains(unit.Rules, f.Rule.ID) {
			unit.Rules = append(unit.Rules, f.Rule.ID)
		}
		keep = append(keep, f)
	}
	if before != "" {
		r.Run.Before[before]++
	}
	if g.Severity != "" {
		unit.Tier = g.Severity
	}
	slices.Sort(unit.Rules)
	r.Inventory = append(r.Inventory, unit)
	g.Findings = keep
	hasFindings := len(keep) > 0 && levels[g.Severity] >= levels[o.Severity]
	if o.Diagnostics {
		r.recordDiagnostics(g, t, hasFindings)
	}
	if !hasFindings {
		return
	}
	slices.SortStableFunc(keep, func(a, b Finding) int {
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

func pairTests(a, b []*graph.Test) map[*graph.Test]*graph.Test {
	index := func(tests []*graph.Test) map[string]*graph.Test {
		m := map[string]*graph.Test{}
		for _, t := range tests {
			if t.ParseLoss() {
				continue
			}
			if _, ok := m[t.Name]; ok {
				m[t.Name] = nil
			} else {
				m[t.Name] = t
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
