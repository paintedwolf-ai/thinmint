package engine

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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

func newReport(catalog string) *Report {
	return &Report{
		baseFindingIDs: map[string]bool{},
		unprovenNew:    map[string]bool{},
		Run: Run{
			Catalog:   catalog,
			Unknowns:  UnknownSummary{Extents: map[string]int{}, Causes: map[string]int{}},
			Before:    map[string]int{},
			After:     map[string]int{},
			Languages: map[string]int{},
		},
		Groups: []*Group{},
	}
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
	r := newReport(p.Digest)
	r.Run.Schema = "thinmint.report/v1"
	r.Run.Version = Version
	r.Run.OperatorVersion = "1"
	r.Run.Frameworks = o.Frameworks.Digest()
	r.Run.Base = base
	var current, old *snapshot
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
	r.Run.Files = len(current.files)
	r.Run.Support = current.support
	r.Run.Source = current.digest
	r.Run.Warnings = append(r.Run.Warnings, current.warnings...)
	current.recordSelection(&r.Run, o, old)
	if base == "" {
		if head, err := commitRevision("HEAD"); err == nil && head != "" {
			if headOIDs, headBad, err := baseTreeOIDs(head, o.Frameworks); err == nil {
				for p := range current.files {
					if current.code[p].Tests && (headOIDs[p] != current.oids[p] || headBad[p] != current.bad[p]) {
						r.Run.UncommittedTestChanges = true
						break
					}
				}
			}
		}
	}
	r.analyzeFiles(p, o, current, old)
	current.nothingAnalyzed(&r.Run, old)
	r.Run.recordErrors(current, old)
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
		r.Run.Unresolved == 0 && r.Run.Truncated == 0 && len(current.bad) == 0 && len(r.Run.PossibleTests) == 0 && len(r.Run.Unsupported) == 0 && len(r.Run.Errors) == 0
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

// movedAway reports whether the base file at path was deleted or took part in
// an exact exchange of contents. A surviving edited source is a copy.
func movedAway(path string, left map[string]string, current *snapshot) bool {
	if !current.tracked[path] {
		return true
	}
	source := left[current.files[path]]
	return source != "" && source != path
}

// removedDeclarations lists tests from deleted base files that no renamed
// file accounts for. An added test with the same key may be one of them.
func removedDeclarations(old, current *snapshot, left, right map[string]string) map[string]bool {
	out := map[string]bool{}
	for path, h := range old.files {
		if current.tracked[path] || left[h] == path && right[h] != "" {
			continue
		}
		for _, t := range old.lower(path) {
			out[t.Lang+"\x00"+pairKey(t)] = true
		}
	}
	return out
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

// Combine reports in path order so scheduling never affects output.
func (r *Report) analyzeFiles(p *query.Plan, o Options, current, old *snapshot) {
	paths := slices.Sorted(maps.Keys(current.selected))
	reports := make([]*Report, len(paths))
	companions := make([][]companion, len(paths))
	workers := o.Workers
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	var left, right map[string]string
	var deferredCompanions []int
	if old != nil {
		left, right = uniquePaths(old), uniquePaths(current)
	}
	var work []int
	for i, path := range paths {
		if c := current.code[path]; c.Known && !c.Tests {
			continue
		}
		if old != nil && o.Direct && old.files[path] == current.files[path] && old.bad[path] == current.bad[path] && !snapshotFileChanged(old, current, path) {
			deferredCompanions = append(deferredCompanions, i)
			continue
		}
		work = append(work, i)
	}
	removed := sync.OnceValue(func() map[string]bool { return removedDeclarations(old, current, left, right) })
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
				part := newReport(p.Digest)
				if part.guarded("comparing the tests of the file", func() {
					for _, t := range tests {
						companions[i] = append(companions[i], companionCalls(t)...)
					}
					var paired map[*graph.Test]*graph.Test
					var previous []*graph.Test
					var moved map[string]bool
					ambiguousMove := false
					if old != nil {
						from := path
						if h := current.files[path]; old.files[path] != h {
							candidate, exists := left[h]
							_, continued := old.files[path]
							switch {
							case candidate != "" && right[h] == path && movedAway(candidate, left, current):
								from = candidate
							case continued:
							case exists && !current.tracked[candidate]:
								ambiguousMove = true
							default:
								moved = removed()
							}
						}
						previous = old.lower(from)
						paired = pairTests(previous, tests)
						// Byte-identical files preserve declaration order and spans, even
						// when different test callbacks share the same display name.
						if old.files[from] != "" && old.files[from] == current.files[path] && len(previous) == len(tests) {
							for j, t := range tests {
								prior := previous[j]
								if prior.Name == t.Name && prior.Start == t.Start && prior.End == t.End && !prior.Unread() && !t.Unread() {
									paired[t] = prior
								}
							}
						}
					}
					part.analyze(p, o, current, old, tests, previous, paired, moved, ambiguousMove)
				}, tests[0]) {
					reports[i] = part
				} else {
					reports[i] = &Report{Run: Run{Errors: part.Run.Errors}} // the rest is not known to be right
				}
			}
		}()
	}
	for _, i := range work {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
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
		for limit, c := range b.cuts {
			a.addCut(limit, c.first, slices.Collect(maps.Keys(c.tests))...)
		}
		a.Warnings = append(a.Warnings, b.Warnings...)
		a.Errors = append(a.Errors, b.Errors...)
		for k, v := range b.Unknowns.Extents {
			a.Unknowns.Extents[k] += v
		}
		for k, v := range b.Unknowns.Causes {
			a.Unknowns.Causes[k] += v
		}
		for k, v := range b.Unknowns.Open {
			a.Unknowns.wait(k, v)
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
		for id := range part.unprovenNew {
			r.unprovenNew[id] = true
		}
	}
	if len(deferredCompanions) > 0 && needsCompanions(r.Groups) {
		cjobs := make(chan int)
		calls := make([]Report, len(paths))
		for range workers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range cjobs {
					for _, t := range current.lower(paths[i]) {
						calls[i].guarded("reading the calls", func() { companions[i] = append(companions[i], companionCalls(t)...) }, t)
					}
				}
			}()
		}
		for _, i := range deferredCompanions {
			cjobs <- i
		}
		close(cjobs)
		wg.Wait()
		for i := range calls {
			r.Run.Errors = append(r.Run.Errors, calls[i].Run.Errors...)
		}
	}
	r.compareIterationEvidence(companions)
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

func (r *Report) analyze(p *query.Plan, o Options, current, old *snapshot, tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, moved map[string]bool, ambiguousMove bool) {
	ids := identify(tests, tests[0].Path)
	selected, groups, families := r.selectTests(o, current, old, tests, previous, paired, moved, ambiguousMove, ids)
	r.evaluateTests(p, o, current, old, tests, previous, paired, selected, groups, families, ids)
	// What was found before a defect stands, but no longer fails a gate.
	for t := range r.failed {
		if g := groups[t]; g != nil {
			g.Incomplete = true
		}
	}
	r.collectGroups(o, selected)
}

func (r *Report) selectTests(o Options, current, old *snapshot, tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, moved map[string]bool, ambiguousMove bool, ids *identities) ([]selectedTest, map[*graph.Test]*Group, map[string][]*graph.Test) {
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
	reasons := map[*graph.Test]string{}
	if old != nil {
		reasons = changeReasons(tests, previous, paired, func(t *graph.Test) string {
			if snapshotExpectationRewritten(old, current, t) {
				return "expectation rewritten"
			}
			pk := pairKey(t)
			return changeReason(old, current, paired[t], t, ambiguousMove || moved[t.Lang+"\x00"+pk] || priorKeys[pk] || keys[pk] > 1)
		})
	}
	for _, t := range tests {
		if key := bucket(t); key != "" {
			families[key] = append(families[key], t)
		}
		prev := paired[t]
		reason := reasons[t]
		key := scopedKey(t, t.Name)
		counts[key]++
		if !current.selected[t.Path] || old != nil && (reason == "" || o.Direct && reason != "added" && reason != "modified") {
			if current.selected[t.Path] && reason == "ambiguous" {
				r.unpaired(t)
			}
			continue
		}
		if reason != sibling {
			r.count(t)
		}
		label := t.Name
		if label == "" {
			label = "anonymous"
		}
		if counts[key] > 1 {
			label += fmt.Sprintf(" #%d", counts[key])
		}
		g := &Group{Change: reason, Incomplete: t.Incomplete(), AmbiguousBase: old != nil && reason == "ambiguous", ID: ids.tests[t], Test: label, Language: t.Lang, Declaration: t.Span, Checks: len(t.Checks), Reasons: t.Reasons}
		groups[t] = g
		selected = append(selected, selectedTest{test: t, prev: prev, group: g})
	}
	return selected, groups, families
}

// count adds a test to the numbers of the run.
func (r *Report) count(t *graph.Test) {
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
}

func (r *Report) unpaired(t *graph.Test) {
	r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: no unique comparable base", t.Path, t.Line))
}

func (r *Report) evaluateTests(p *query.Plan, o Options, current, old *snapshot, tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, selected []selectedTest, groups map[*graph.Test]*Group, families map[string][]*graph.Test, ids *identities) {
	domains := fileDomains(tests)
	for _, item := range selected {
		t, prev, g := item.test, item.prev, item.group
		r.guarded("evaluating the test", func() {
			if !t.Skipped {
				a := newArena()
				a.domains = domains
				a.fileTests = tests
				a.tracked = current.tracked
				root := a.wrap(t)
				r.collect(g, a, ownRules(p, g, fields{"test": root}, a))
				if o.Diagnostics {
					g.trace = a.operationTrace(t, g)
				}
				if a.observationLimit {
					r.cut(g, query.Cut{Limit: observationLimit})
				}
				if a.sliceLimit {
					r.cut(g, query.Cut{Limit: assertionSliceLimit})
				}
				if a.limited {
					r.cut(g, query.Cut{Limit: checkPairLimit})
				}
			}
		}, t)
		if g.Change == sibling {
			continue
		}
		r.guarded("comparing the revisions", func() {
			if prev != nil && !old.bad[prev.Path] && !current.bad[t.Path] && old.index.Losses(prev.Path) == 0 && current.index.Losses(t.Path) == 0 {
				if !prev.Incomplete() && t.Incomplete() {
					r.NewlyUnresolved = append(r.NewlyUnresolved, UnresolvedChange{
						Test:    g.Test,
						Span:    g.Declaration,
						Reasons: slices.Clone(t.Reasons),
					})
				}
				if snapshotExpectationRewritten(old, current, t) {
					g.Change = "expectation rewritten"
				}
				if change, known := delta(prev, t); !known {
					if slices.ContainsFunc(p.Rules, func(r query.Rule) bool { return r.Scope == "change" }) {
						r.undecided(1, query.Gap{Rule: "change", Name: "what the revision changed"})
					}
				} else if change != nil {
					a := newArena()
					r.collect(g, a, p.Eval("change", a.revision(change), a.fact))
					if a.observationLimit {
						r.cut(g, query.Cut{Limit: observationLimit})
					}
					if a.sliceLimit {
						r.cut(g, query.Cut{Limit: revisionSliceLimit})
					}
				}
			} else if old != nil && g.AmbiguousBase {
				g.Reasons = append(g.Reasons, "unpaired declaration")
				r.unpaired(t)
			}
		}, t)
	}
	r.compareFamilies(p, ids, families, groups)
	r.compareRows(p, ids, tests, groups)
	if old != nil && len(previous) > 0 {
		r.compareBase(p, o, fileAt(r, current, tests, groups), old, previous, paired, selected, ids)
	}
}

func (r *Report) collectGroups(o Options, selected []selectedTest) {
	for _, item := range selected {
		r.guarded("reporting the test", func() {
			r.include(item.group, o)
			if o.Diagnostics {
				r.Diagnostics = append(r.Diagnostics, diagnostic(item.group, item.test))
			}
		}, item.test)
	}
}

// cut records that a limit ended work on a test, or on all tests that a claim
// about several of them covers.
func (r *Report) cut(g *Group, c query.Cut, covered ...string) {
	if len(covered) == 0 {
		covered = []string{g.ID}
	}
	r.Run.Truncated++
	r.Run.addCut(c.Limit, g.Declaration, covered...)
	reason := c.String()
	g.because(reason, string(c.Limit))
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
	for i := range g.Findings {
		f := &g.Findings[i]
		f.BaseUnknown = r.BaseUnknown(g, f.ID)
		f.cases = nil // a finished report does not retain the graph
	}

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

// changeReason says how a test differs from the one it is paired with. Without
// a difference in its own text or its facts it is empty.
func changeReason(a, b *snapshot, old, t *graph.Test, ambiguous bool) string {
	fileChanged := a.files[t.Path] != b.files[t.Path] || a.bad[t.Path] != b.bad[t.Path]
	unread := a.bad[t.Path] || b.bad[t.Path]
	switch {
	case old == nil && !fileChanged:
		return ""
	case old == nil && (ambiguous || unread):
		return "ambiguous"
	case old == nil:
		return "added"
	case old.Path != t.Path || !slices.Equal(old.Container, t.Container):
		return "moved"
	case old.DeclarationHash != t.DeclarationHash || old.Skipped != t.Skipped:
		return "modified"
	case !graph.SameFacts(old, t):
		return "dependency"
	case fileChanged && unread:
		return "file-only"
	}
	return ""
}

// sibling is the reason of a test that is the same, while one that it is compared
// with is not. Only the rules that look at other tests are asked about it.
const sibling = "sibling"

// changeReasons gives the reason for each test of a file. Some rules compare
// tests with each other, so when one of them changed, appeared or went away,
// those it is compared with can get another answer too.
func changeReasons(tests, previous []*graph.Test, paired map[*graph.Test]*graph.Test, reason func(*graph.Test) string) map[*graph.Test]string {
	out := map[*graph.Test]string{}
	stay := map[*graph.Test]bool{}
	touched := map[string]bool{}
	touch := func(t *graph.Test) {
		for _, key := range comparedAs(t) {
			touched[key] = true
		}
	}
	for _, t := range tests {
		prev := paired[t]
		out[t], stay[prev] = reason(t), true
		if out[t] != "" {
			touch(t)
			touch(prev)
		}
	}
	for _, t := range previous {
		if !stay[t] {
			touch(t)
		}
	}
	for t, why := range out {
		if why == "" && slices.ContainsFunc(comparedAs(t), func(key string) bool { return touched[key] }) {
			out[t] = sibling
		}
	}
	return out
}

// neighbourFacts are the facts about one test whose answer also depends on the
// other tests of its file.
var neighbourFacts = []string{"file_constant"}

// ownRules evaluates the rules about one test. Of a test that is the same as
// before, only those can answer differently that ask about its neighbours.
func ownRules(p *query.Plan, g *Group, roots fields, a *arena) query.Result {
	if g.Change != sibling {
		return p.Eval("test", roots, a.fact)
	}
	var out query.Result
	for _, id := range p.Asking("test", neighbourFacts...) {
		if one, err := p.EvalRule(id, "test", roots, a.fact); err == nil {
			out.Matches = append(out.Matches, one.Matches...)
			out.Cuts = append(out.Cuts, one.Cuts...)
			out.Unknown += one.Unknown
			out.Open = append(out.Open, one.Open...)
		}
	}
	return out
}

// comparedAs names the family and the table of a test and the functions whose
// results it checks, alike in both revisions.
func comparedAs(t *graph.Test) []string {
	if t == nil {
		return nil
	}
	var out []string
	if key := bucket(t); key != "" {
		if op := producer(t).Origin; op != nil && op.StableTarget != "" {
			key = op.StableTarget // the target holds an offset, which moves
		}
		out = append(out, "family\x00"+key)
	}
	for _, c := range t.Checks {
		if v, _, ok := lower(c); ok && v != nil && v.Origin != nil && v.Origin.Production {
			if key := cmp.Or(v.Origin.StableTarget, v.Origin.Target); key != "" {
				out = append(out, "result\x00"+key)
			}
		}
	}
	if len(t.Parameters) > 0 {
		out = append(out, digest("table", scopedKey(t, ""), string(t.DeclarationHash[:])))
	}
	return out
}
