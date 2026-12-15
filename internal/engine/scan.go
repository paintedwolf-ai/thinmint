package engine

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"runtime"
	"slices"
	"strings"
	"sync"

	"github.com/paintedwolf-ai/thin/internal/evaluation"
	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

type Options struct {
	Diagnostics             bool
	Paths                   []string
	Workers, Limit          int
	Base, Severity, Explain string
	All                     bool
	Rules                   []string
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
	if levels[o.Severity] == 0 || o.Workers < 0 || o.Workers > 6 || o.Limit < 0 {
		return nil, fmt.Errorf("invalid severity, worker count or limit")
	}
	for _, id := range o.Rules {
		if !slices.ContainsFunc(p.Rules, func(r query.Rule) bool { return id == r.ID }) {
			return nil, fmt.Errorf("unknown rule %q", id)
		}
	}
	base, e := baseRevision(o.Base)
	if e != nil {
		return nil, e
	}
	r := &Report{Run: Run{Schema: "thin.report/v1", Version: Version, OperatorVersion: "1", Catalog: p.Digest, Base: base, Before: map[string]int{}, After: map[string]int{}, Languages: map[string]int{}}, Groups: []*Group{}}
	var old *snapshot
	if base != "" {
		old, e = snapshotOf(base, nil, o.Workers)
		if e != nil {
			return nil, e
		}
		for _, w := range old.warnings {
			r.Run.Warnings = append(r.Run.Warnings, "base "+w)
		}
	}
	current, e := snapshotOf("", o.Paths, o.Workers)
	if e != nil {
		return nil, e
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
	r.Run.Complete = len(r.Run.Warnings) == 0 && r.Run.Truncated == 0 && r.Run.Unresolved == 0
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

// Retain only one file's graphs per worker, including for revision comparisons.
// Combine reports in path order so scheduling never affects output.
func (r *Report) analyzeFiles(p *query.Plan, o Options, current, old *snapshot) {
	paths := slices.Sorted(maps.Keys(current.selected))
	reports := make([]*Report, len(paths))
	workers := o.Workers
	if workers == 0 {
		workers = min(6, runtime.GOMAXPROCS(0))
	}
	var left, right map[string]string
	if old != nil {
		left, right = uniquePaths(old), uniquePaths(current)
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
				var paired map[*graph.Test]*graph.Test
				if old != nil {
					from := path
					if _, ok := old.files[path]; !ok && right[current.files[path]] == path {
						from = left[current.files[path]]
					}
					previous := old.lower(from)
					paired = pairTests(previous, tests)
					// Byte-identical files preserve declaration order and spans, even
					// when different test callbacks share the same display name.
					if old.files[from] != "" && old.files[from] == current.files[path] && len(previous) == len(tests) {
						for j, t := range tests {
							prior := previous[j]
							if prior.Name == t.Name && prior.Start == t.Start && prior.End == t.End {
								paired[t] = prior
							}
						}
					}
				}
				part := &Report{Run: Run{Catalog: p.Digest, Before: map[string]int{}, Languages: map[string]int{}}}
				part.analyze(p, o, current, old, tests, paired)
				reports[i] = part
			}
		}()
	}
	for i := range paths {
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
		a.Observations += b.Observations
		a.Warnings = append(a.Warnings, b.Warnings...)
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
}
func (r *Report) analyze(p *query.Plan, o Options, current, old *snapshot, tests []*graph.Test, paired map[*graph.Test]*graph.Test) {

	domains := fileDomains(tests)
	groups := map[*graph.Test]*Group{}
	selected := map[*graph.Test]bool{}
	counts := map[string]int{}
	families := map[string][]*graph.Test{}
	for _, t := range tests {
		if key := bucket(t); key != "" {
			families[key] = append(families[key], t)
		}
		prev := paired[t]
		if !current.selected[t.Path] || old != nil && !changed(old, current, prev, t) {
			continue
		}
		selected[t] = true
		if current.bad[t.Path] {
			t.Incomplete = true
			t.Reasons = append(t.Reasons, "incomplete source")
		}
		r.Run.Tests++
		r.Run.Languages[t.Lang]++
		if t.Skipped {
			r.Run.Skipped++
		}
		if t.Incomplete {
			r.Run.Unresolved++
		}
		if len(t.Checks) == 0 && !t.Skipped {
			r.Run.Unrecognized++
		}
		r.Run.Checks += len(t.Checks)
		identity := t.Path
		if prev != nil {
			identity = prev.Path
		}
		key := digest(identity, t.Name)
		counts[key]++
		label := t.Name
		if label == "" {
			label = "anonymous"
		}
		if counts[key] > 1 {
			label += fmt.Sprintf(" #%d", counts[key])
		}
		g := &Group{ID: digest(key, fmt.Sprint(counts[key])), Test: label, Language: t.Lang, Declaration: t.Span, Checks: len(t.Checks), Reasons: t.Reasons}
		groups[t] = g
		if !t.Skipped {
			a := newArena()
			a.domains = domains
			root := a.wrap(t)
			r.collect(g, a, p.Eval("test", fields{"test": root}, a.fact))
			for _, c := range t.Checks {
				check := a.wrap(c)
				roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
				r.collect(g, a, p.Eval("assertion", roots, a.fact))
			}
			if a.sliceLimit {
				r.cut(g, "assertion slice limit")
			}
			if a.limited {
				r.cut(g, "check pair limit")
			}
		}
		if prev != nil && !old.bad[prev.Path] && !current.bad[t.Path] {
			if change := delta(prev, t); change != nil {
				a := newArena()
				r.collect(g, a, p.Eval("change", a.revision(change), a.fact))
				if a.sliceLimit {
					r.cut(g, "revision slice limit")
				}
			}
		} else if old != nil {
			g.Reasons = append(g.Reasons, "unpaired declaration")
			r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: no unique comparable base", t.Path, t.Line))
		}
	}
	for _, key := range slices.Sorted(maps.Keys(families)) {
		tests := families[key]
		if len(tests) < 2 {
			continue
		}
		i := slices.IndexFunc(tests, func(t *graph.Test) bool { return selected[t] })
		if i < 0 {
			continue
		}
		g := groups[tests[i]]
		if len(tests) > 91 {
			r.cut(g, "family exceeds pair limit")
			continue
		}
		a := newArena()
		family := a.family(tests)
		if a.sliceLimit {
			r.cut(g, "family slice limit")
		}
		result := p.Eval("family", fields{"family": family}, a.fact)
		// Never attach evidence to an unrelated first member of the bucket.
		matches := result.Matches
		result.Matches = nil
		r.collect(g, a, result)
		for i, m := range matches {
			if m.Subject == nil {
				continue
			}
			var related []graph.Span
			anchor := g
			if pair, ok := m.Subject.Data.(*casePair); ok {
				anchor = groups[pair.a]
				if anchor == nil {
					anchor = groups[pair.b]
				}
				if anchor == nil {
					continue
				}
				related = foldDuplicates(m, pair, matches[i+1:], groups)
			} else if member, ok := m.Subject.Data.(*graph.Test); ok {
				anchor = groups[member]
				if anchor == nil {
					continue
				}
			}
			r.collectRelated(anchor, a, query.Result{Matches: []query.Match{m}}, related)
		}
	}
	for _, t := range tests {
		if g := groups[t]; g != nil {
			r.include(g, t, current.files[t.Path], o)
		}
	}
}
func (r *Report) cut(g *Group, reason string) {
	r.Run.Truncated++
	g.Reasons = append(g.Reasons, reason)
	r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s", g.Declaration.Path, g.Declaration.Line, reason))
}
func (r *Report) include(g *Group, t *graph.Test, hash string, o Options) {
	var before string
	if o.Diagnostics {
		r.recordDiagnostics(g, t)
	}
	unit := evaluation.Unit{Framework: t.Framework, Declaration: g.Test, Path: t.Path, Line: t.Line, SourceHash: hash, Language: t.Lang, Tier: "quiet", Rules: []string{}}
	if t.Incomplete || len(t.Checks) == 0 || len(g.Reasons) > 0 {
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
		} else if f.Rule.Observation && !o.All {
			continue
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
	if len(keep) == 0 || levels[g.Severity] < levels[o.Severity] {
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
func changed(a, b *snapshot, old, t *graph.Test) bool {
	if old != nil && old.Path != t.Path || a.files[t.Path] != b.files[t.Path] || a.bad[t.Path] != b.bad[t.Path] {
		return true
	}
	deps := t.Dependencies
	if old != nil {
		deps = slices.Concat(deps, old.Dependencies)
	}
	for _, p := range deps {
		if a.files[p] != b.files[p] || a.tracked[p] != b.tracked[p] {
			return true
		}
	}
	return false
}
func pairTests(a, b []*graph.Test) map[*graph.Test]*graph.Test {
	index := func(tests []*graph.Test) map[string]*graph.Test {
		m := map[string]*graph.Test{}
		for _, t := range tests {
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
