package engine

import (
	"fmt"

	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// caseName splits a declared row from its declaration. A row is known by its
// values because its index moves whenever another row is inserted.
func caseName(t *graph.Test) (name, row string) {
	if len(t.Parameters) == 0 {
		return t.Name, ""
	}
	name = t.Name
	if i := strings.LastIndexByte(name, '['); i >= 0 {
		name = name[:i]
	}
	return name, digest("row", strconv.Itoa(len(t.Parameters)), valuesKey(t.Parameters, false))
}

func scopedKey(t *graph.Test, name string) string {
	parts := make([]string, 0, len(t.Container)+2)
	parts = append(parts, strconv.Itoa(len(t.Container)))
	parts = append(parts, t.Container...)
	return digest(append(parts, name)...)
}

// pairKey identifies a declaration within its file. Container segments and
// row values are length-delimited so distinct nestings never collide.
func pairKey(t *graph.Test) string {
	name, row := caseName(t)
	if len(t.Container) == 0 && row == "" {
		return name
	}
	return digest(scopedKey(t, name), row)
}

// identify assigns stable IDs before selection. Duplicate names need the
// declaration hash, and identical declarations also need their source order.
func identify(tests []*graph.Test, path string) map[*graph.Test]string {
	ids := make(map[*graph.Test]string, len(tests))
	total := map[string]int{}
	for _, t := range tests {
		total[pairKey(t)]++
	}
	seen := map[string]int{}
	for _, t := range tests {
		k := pairKey(t)
		if total[k] == 1 {
			ids[t] = digest(digest(path, k), "1")
			continue
		}
		anchor := fmt.Sprintf("%x", t.DeclarationHash)
		seen[k+anchor]++
		ids[t] = digest(digest(path, k), "duplicate", anchor, strconv.Itoa(seen[k+anchor]))
	}
	return ids
}

// relocate removes a declaration's own path from a resolved target. Renaming
// a test file must not change what a call to its local helper is.
func relocate(target, path string) string {
	parts := strings.Split(target, "#")
	for i, part := range parts {
		if rest, ok := strings.CutPrefix(part, path); ok && (rest == "" || strings.HasPrefix(rest, "::")) {
			parts[i] = "." + rest
		}
	}
	return strings.Join(parts, "#")
}

// Identical source can change which of two same-named calls registers a
// test. Preserve its declaration site as well as the values of a table row.
type candidateKey struct {
	name       string
	start, end int
}

func candidate(t *graph.Test, fixed bool) candidateKey {
	k := candidateKey{name: pairKey(t)}
	if fixed {
		k.start, k.end = t.Start, t.End
	}
	return k
}

// pairTests matches declarations whose key is unique in both revisions, then
// unchanged declarations that moved or gained a same-named sibling.
func pairTests(before, after []*graph.Test, fixed bool) map[*graph.Test]*graph.Test {
	out := map[*graph.Test]*graph.Test{}
	paired := map[*graph.Test]bool{}
	match := func(key func(*graph.Test) candidateKey) {
		unique := func(tests []*graph.Test) map[candidateKey]*graph.Test {
			m := map[candidateKey]*graph.Test{}
			for _, t := range tests {
				if t.Unread() || paired[t] {
					continue
				}
				k := key(t)
				if _, repeated := m[k]; repeated {
					m[k] = nil
				} else {
					m[k] = t
				}
			}
			return m
		}
		left := unique(before)
		for k, t := range unique(after) {
			if t != nil && left[k] != nil {
				out[t] = left[k]
			}
		}
		for t, prev := range out {
			paired[t], paired[prev] = true, true
		}
	}
	match(func(t *graph.Test) candidateKey { return candidate(t, fixed) })
	if !fixed {
		match(func(t *graph.Test) candidateKey {
			return candidateKey{name: digest(t.Name, string(t.DeclarationHash[:]))}
		})
	}
	return out
}

func registrationSite(t *graph.Test) syntax.Span {
	return syntax.Span{Line: t.Line, Column: t.Column, Start: t.Start, End: t.End}
}

func unknownParameters(t *graph.Test) bool {
	for _, v := range t.Parameters {
		if v == nil || v.Unknown || v.Origin != nil && v.Origin.Unknown {
			return true
		}
	}
	return false
}
