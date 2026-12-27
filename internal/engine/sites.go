package engine

import (
	"github.com/paintedwolf-ai/thinmint/internal/graph/lifecycle"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// Identical source fixes every site. Across edits, two different calls
// cannot stand for each other if both statements survive in both revisions.
type registrationSites struct {
	fixed    bool
	switched map[string]bool
}

func sitesBetween(old, current *snapshot, from, path string) registrationSites {
	if sum := old.files[from]; sum != "" && sum == current.files[path] {
		return registrationSites{fixed: true}
	}
	a, b := old.code[from], current.code[path]
	if !a.Known || !b.Known || len(a.Registrations) == 0 || len(b.Registrations) == 0 || old.sourceLoss(from) || current.sourceLoss(path) {
		return registrationSites{}
	}
	before := uniqueCalls(a.Registrations)
	after := uniqueCalls(b.Registrations)
	var s registrationSites
	var left, right statements
	for name, x := range before {
		y := after[name]
		if !x.Valid() || !y.Valid() || x.Tree().Source(x.Span()) == y.Tree().Source(y.Span()) {
			continue
		}
		one, two := lifecycle.SyntaxHash(x), lifecycle.SyntaxHash(y)
		if one == two {
			continue
		}
		if left == nil {
			left, right = statements{}, statements{}
			s.switched = map[string]bool{}
		}
		l, r := left.calls(x.Parent()), right.calls(y.Parent())
		if l[one] > 0 && l[two] > 0 && r[one] > 0 && r[two] > 0 {
			s.switched[name] = l[one] == 1 && l[two] == 1 && r[one] == 1 && r[two] == 1
		}
	}
	return s
}

func uniqueCalls(tests []*lifecycle.Test) map[string]syntax.Node {
	out := map[string]syntax.Node{}
	for _, t := range tests {
		n := t.Declaration
		name := familyKey(t.FullName(), t.Container())
		if _, duplicate := out[name]; duplicate || !n.Valid() || n.Kind() != syntax.Call || t.Parent != nil || t.Provisional || t.RowsUnknown || len(t.Rows) > 0 {
			n = syntax.Node{}
		}
		out[name] = n
	}
	return out
}

// Count each enclosing block once. Repeated identical statements do
// not establish which occurrence survived.
type statements map[syntax.Node]map[string]int

func (s statements) calls(parent syntax.Node) map[string]int {
	if !parent.Valid() {
		return nil
	}
	counts := s[parent]
	if counts == nil {
		counts = map[string]int{}
		for _, n := range parent.All(syntax.PartItems) {
			if n.Kind() == syntax.Call {
				counts[lifecycle.SyntaxHash(n)]++
			}
		}
		s[parent] = counts
	}
	return counts
}
