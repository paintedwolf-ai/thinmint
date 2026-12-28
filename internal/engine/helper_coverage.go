package engine

import (
	"slices"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Count sites, not the number of checks, paths or visits through them.
func helperSites(t *graph.Test) map[graph.Span]bool {
	sites := make(map[graph.Span]bool)
	for _, r := range t.Regions {
		if r.Kind == "helper" {
			sites[r.Span] = false
		}
	}
	for _, u := range t.Unknowns {
		if u.MayCheck && u.Call != nil {
			sites[u.Call.Span] = true
		}
	}
	return sites
}

type callSyntax struct {
	sites   map[graph.Span]string
	indexed bool
}

// Share syntax across rows and leave overlapping calls open instead of
// repeatedly hashing nested subtrees. Only index sites observed in tests.
func (f *revisionFile) callSyntax(at graph.Span) string {
	if f.calls == nil {
		f.calls = make(map[string]*callSyntax)
		for _, t := range f.tests {
			for site := range helperSites(t) {
				if f.calls[site.Path] == nil {
					f.calls[site.Path] = &callSyntax{sites: make(map[graph.Span]string)}
				}
				f.calls[site.Path].sites[site] = ""
			}
		}
	}
	entry := f.calls[at.Path]
	if entry == nil {
		return ""
	}
	keys := entry.sites
	if entry.indexed {
		return keys[at]
	}
	entry.indexed = true
	root := f.snapshot.index.Root(at.Path)
	if !root.Valid() {
		return ""
	}
	end := 0
	for _, n := range root.Tree().Preorder() {
		if n.Kind() != syntax.Call {
			continue
		}
		s := n.Span()
		site := graph.Span{Path: at.Path, Line: s.Line, Column: s.Column, Start: s.Start, End: s.End}
		if _, need := keys[site]; !need {
			continue
		}
		if s.Start < end || s.End <= s.Start {
			keys[site] = ""
			continue
		}
		keys[site] = lifecycle.SyntaxHash(n)
		end = s.End
	}
	return keys[at]
}

func (c *comparison) hiddenCalls(prev, t *graph.Test) map[graph.Span]bool {
	type callKey struct {
		path, syntax string
		start, end   int
	}
	key := func(f *revisionFile, site graph.Span) callKey {
		from, to := site.Path, site.Path
		if f == c.was && from == prev.Path || f == c.now && to == t.Path {
			from, to = prev.Path, t.Path
		}
		if hash := c.was.snapshot.files[from]; hash != "" && hash == c.now.snapshot.files[to] && site.End > site.Start {
			return callKey{path: from, start: site.Start, end: site.End}
		}
		if syntax := f.callSyntax(site); syntax != "" {
			return callKey{path: from, syntax: syntax}
		}
		return callKey{}
	}
	before, after := helperSites(prev), helperSites(t)
	// If a gap disappeared, an unmatched call could be its rewritten
	// form. Never pair duplicate calls by their order in the file.
	type count struct {
		before, after int
		hidden        bool
	}
	counts := map[callKey]count{}
	for at, hidden := range before {
		k := key(c.was, at)
		n := counts[k]
		n.before++
		n.hidden = n.hidden || hidden
		counts[k] = n
	}
	for at := range after {
		k := key(c.now, at)
		n := counts[k]
		n.after++
		counts[k] = n
	}
	open := false
	for k, n := range counts {
		if n.hidden && (k.path == "" || n.before > n.after) {
			open = true
		}
	}
	for at := range after {
		k := key(c.now, at)
		n := counts[k]
		after[at] = k.path == "" || n.hidden || open && n.after > n.before
	}
	return after
}

// A call can hide its own work even with no inputs that it may check.
// Inspect each hidden helper's region once, retaining only candidate subjects.
func (c *comparison) hiddenSubjects(prev, t *graph.Test, findings []Finding) map[any]bool {
	hidden := make(map[any]bool)
	if !slices.ContainsFunc(prev.Unknowns, func(u *graph.Unknown) bool { return u.MayCheck && u.Call != nil }) {
		return hidden
	}
	for _, f := range findings {
		hidden[f.subject] = false
		if o, ok := f.subject.(*constraintObservation); ok {
			hidden[o.check], hidden[o.operation] = false, false
		}
	}
	mark := func(v any) {
		if _, ok := hidden[v]; ok {
			hidden[v] = true
		}
	}
	calls := c.hiddenCalls(prev, t)
	inside := make(map[*graph.Region]bool)
	for _, r := range t.Regions {
		if !inside[r.Parent] {
			if r.Kind != "helper" || !calls[r.Span] {
				continue
			}
			// An outer helper's ranges already include all nested bodies.
			for _, v := range t.Values[r.ValuesFrom:r.ValuesTo] {
				mark(v)
			}
			for _, loop := range t.Loops[r.LoopsFrom:r.LoopsTo] {
				mark(loop)
			}
		}
		inside[r] = true
		for _, check := range r.Checks {
			mark(check)
		}
		for _, op := range r.Operations {
			mark(op)
			for _, e := range op.Effects {
				mark(e)
			}
		}
	}
	for _, p := range t.Paths {
		if p.Merged && len(inside) > 0 || slices.ContainsFunc(p.Regions, func(r *graph.Region) bool { return inside[r] }) {
			mark(p)
		}
	}
	for _, f := range findings {
		if o, ok := f.subject.(*constraintObservation); ok {
			hidden[o] = hidden[o.check] || hidden[o.operation]
		}
	}
	return hidden
}
