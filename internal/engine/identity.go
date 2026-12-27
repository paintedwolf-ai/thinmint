package engine

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

// A row index labels the display, not the declaration.
func caseName(t *graph.Test) string {
	if t.RowKind == graph.IndexedRow {
		if i := strings.LastIndexByte(t.Name, '['); i >= 0 {
			return t.Name[:i]
		}
	}
	return t.Name
}

func stableInput(v *graph.Value) bool {
	return v != nil && !v.Unknown && !v.Mutated && !v.Representative && v.Origin == nil && v.Was == nil && v.PossibleWriter == nil
}

// Only complete scalar values identify a case. The adapter supplies the
// normalized literal and numeric category. Digest frames each field by length.
func rowKey(t *graph.Test) (string, bool) {
	if t.RowKind == graph.SingleTest {
		return "", true
	}
	if t.RowKind != graph.IndexedRow || len(t.Parameters) == 0 {
		return "open", false
	}
	parts := make([]string, 0, 3*len(t.Parameters))
	for _, v := range t.Parameters {
		if !stableInput(v) {
			return "open", false
		}
		raw := v.Raw
		switch v.Kind {
		case "number":
			if v.NumberKind == graph.UnknownNumber {
				return "open", false
			}
		case "text":
			text, ok := v.StringValue()
			if !ok {
				return "open", false
			}
			raw = text
		case "bool", "null":
		default:
			return "open", false
		}
		parts = append(parts, v.Kind, strconv.Itoa(int(v.NumberKind)), raw)
	}
	return digest(parts...), true
}

func scopedKey(t *graph.Test, name string) string {
	return familyKey(name, t.Container)
}

func familyKey(name string, container []string) string {
	parts := make([]string, 0, len(container)+2)
	parts = append(parts, strconv.Itoa(len(container)))
	parts = append(parts, container...)
	return digest(append(parts, name)...)
}

// pairKey identifies a declaration within its file. Container segments and
// row values are length-delimited so distinct nestings never collide.
func pairKey(t *graph.Test) string {
	row, _ := rowKey(t)
	return caseKey(t, row)
}
func caseKey(t *graph.Test, row string) string {
	name := caseName(t)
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
	open       bool
}

func candidate(t *graph.Test, fixed bool) candidateKey {
	row, known := rowKey(t)
	k := candidateKey{name: caseKey(t, row), open: !known}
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
	match := func(key func(*graph.Test) candidateKey, plainOnly bool) {
		unique := func(tests []*graph.Test) map[candidateKey]*graph.Test {
			m := map[candidateKey]*graph.Test{}
			for _, t := range tests {
				if t.Unread() || paired[t] || plainOnly && t.RowKind != graph.SingleTest {
					continue
				}
				k := key(t)
				if k.open {
					continue
				}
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
	match(func(t *graph.Test) candidateKey {
		k := candidate(t, fixed)
		// A literal entry identifies an existing row only if the whole
		// registration matches too. Unmatched collections stay open.
		if t.LiteralRowHash != nil && len(t.Parameters) == 1 {
			v := t.Parameters[0]
			if stableInput(v) && v.Kind == "collection" && v.Path == t.Path && !v.Killed {
				k.name = digest(k.name, string(t.DeclarationHash[:]), string(t.LiteralRowHash[:]))
				k.open = false
			}
		}
		return k
	}, false)
	if !fixed {
		match(func(t *graph.Test) candidateKey {
			return candidateKey{name: digest(t.Name, string(t.DeclarationHash[:]))}
		}, true)
	}
	return out
}

func registrationSite(t *graph.Test) syntax.Span {
	return syntax.Span{Line: t.Line, Column: t.Column, Start: t.Start, End: t.End}
}
