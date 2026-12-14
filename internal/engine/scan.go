package engine

import (
	"crypto/sha256"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thin/internal/evaluation"
	"github.com/paintedwolf-ai/thin/internal/graph"
	"github.com/paintedwolf-ai/thin/internal/query"
)

type Options struct {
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
	paired := pairTests(old, current)
	groups := map[*graph.Test]*Group{}
	selected := map[*graph.Test]bool{}
	counts := map[string]int{}
	families := map[string][]*graph.Test{}
	for _, t := range current.tests {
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
		key := digest(t.Path, t.Name)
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
			root := a.wrap(t)
			r.collect(g, a, p.Eval("test", fields{"test": root}, a.fact))
			for _, c := range t.Checks {
				check := a.wrap(c)
				roots := fields{"test": root, "assertion": check, "actual": check.Fields["subject"], "expected": check.Fields["expected"]}
				r.collect(g, a, p.Eval("assertion", roots, a.fact))
			}
			if a.limited {
				r.cut(g, "check pair limit")
			}
		}
		if prev != nil && !old.bad[prev.Path] && !current.bad[t.Path] {
			if change := delta(prev, t); change != nil {
				a := newArena()
				r.collect(g, a, p.Eval("change", a.revision(change), a.fact))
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
		result := p.Eval("family", fields{"family": family}, a.fact)
		seen := map[string]bool{}
		result.Matches = slices.DeleteFunc(result.Matches, func(m query.Match) bool {
			if seen[m.Rule.ID] {
				return true
			}
			for _, s := range m.Proof {
				if s.Op == "accepts_pair" && s.Truth == query.True && len(s.Args) > 1 && s.Args[1] == "constant" {
					ans, ok := common(tests)
					if !ok {
						return true
					}
					a.answers[m.Subject.ID+"constant"] = ans
				}
			}
			seen[m.Rule.ID] = true
			return false
		})
		r.collect(g, a, result)
	}
	for _, t := range current.tests {
		if g := groups[t]; g != nil {
			r.include(g, t, current.files[t.Path], o)
		}
	}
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
func (r *Report) cut(g *Group, reason string) {
	r.Run.Truncated++
	g.Reasons = append(g.Reasons, reason)
	r.Run.Warnings = append(r.Run.Warnings, fmt.Sprintf("%s:%d: %s", g.Declaration.Path, g.Declaration.Line, reason))
}
func (r *Report) include(g *Group, t *graph.Test, hash string, o Options) {
	var before string
	unit := evaluation.Unit{Declaration: g.Test, Path: t.Path, Line: t.Line, SourceHash: hash, Language: t.Lang, Tier: "quiet", Rules: []string{}}
	if t.Incomplete {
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
		return strings.Compare(a.Rule.ID, b.Rule.ID)
	})
	r.Groups = append(r.Groups, g)
}
func changed(a, b *snapshot, old, t *graph.Test) bool {
	if old == nil || old.Path != t.Path || a.files[t.Path] != b.files[t.Path] {
		return true
	}
	for _, p := range slices.Concat(t.Dependencies, old.Dependencies) {
		if a.files[p] != b.files[p] {
			return true
		}
	}
	return false
}
func pairTests(a, b *snapshot) map[*graph.Test]*graph.Test {
	out := map[*graph.Test]*graph.Test{}
	if a == nil {
		return out
	}
	index := func(s *snapshot) map[string]*graph.Test {
		m := map[string]*graph.Test{}
		for _, t := range s.tests {
			for _, k := range []string{digest(t.Path, t.Name), digest(s.files[t.Path], t.Name)} {
				if _, ok := m[k]; ok {
					m[k] = nil
				} else {
					m[k] = t
				}
			}
		}
		return m
	}
	left, right := index(a), index(b)
	for _, t := range b.tests {
		for _, k := range []string{digest(t.Path, t.Name), digest(b.files[t.Path], t.Name)} {
			if right[k] == t && left[k] != nil {
				out[t] = left[k]
				break
			}
		}
	}
	return out
}
