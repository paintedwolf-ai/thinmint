package engine

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
)

// identities holds the stable identity of every declaration in one file,
// computed over the whole file before any path or revision selection.
type identities struct {
	tests  map[*graph.Test]string
	tables map[graph.Span]string
	path   string
}

// of names the given tests.
func (ids *identities) of(tests []*graph.Test) []string {
	out := make([]string, len(tests))
	for i, t := range tests {
		out[i] = ids.tests[t]
	}
	return out
}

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

// identify assigns IDs under path, which differs from the scanned path only
// when a base file is compared with its renamed successor. A unique
// declaration keeps its ID when its body changes. Declarations sharing a key
// are told apart by their source. Only identical declarations fall back to
// source order.
func identify(tests []*graph.Test, path string) *identities {
	ids := &identities{tests: make(map[*graph.Test]string, len(tests)), tables: map[graph.Span]string{}, path: path}
	assign := func(items []*graph.Test, key func(*graph.Test) string, set func(*graph.Test, string)) {
		total := map[string]int{}
		for _, t := range items {
			total[key(t)]++
		}
		seen := map[string]int{}
		for _, t := range items {
			k := key(t)
			if total[k] == 1 {
				set(t, digest(digest(path, k), "1"))
				continue
			}
			anchor := fmt.Sprintf("%x", t.DeclarationHash)
			seen[k+anchor]++
			set(t, digest(digest(path, k), "duplicate", anchor, strconv.Itoa(seen[k+anchor])))
		}
	}
	assign(tests, pairKey, func(t *graph.Test, id string) { ids.tests[t] = id })
	var tables []*graph.Test
	for _, t := range tests {
		if _, seen := ids.tables[t.Span]; len(t.Parameters) > 0 && !seen {
			ids.tables[t.Span] = ""
			tables = append(tables, t)
		}
	}
	assign(tables, func(t *graph.Test) string {
		name, _ := caseName(t)
		return scopedKey(t, name)
	}, func(t *graph.Test, id string) { ids.tables[t.Span] = digest("table", id) })
	return ids
}

// family identifies the shared producer rather than a member, so adding,
// removing or reordering cases leaves the claim about the group in place.
func (ids *identities) family(tests []*graph.Test) string {
	t := tests[0]
	v := producer(t)
	if v == nil {
		return digest("family", ids.path)
	}
	if v.Origin != nil && v.Origin.StableTarget != "" {
		return digest("family", ids.path, "target", relocate(v.Origin.StableTarget, t.Path))
	}
	return digest("family", ids.path, "shape", v.Shape())
}

// claimOwner returns the identity owning a claim over several declarations
// and the declarations it speaks about.
func claimOwner(data any, whole string, cases []*graph.Test, id func(*graph.Test) string) (string, []*graph.Test) {
	switch v := data.(type) {
	case *casePair:
		pair := []string{id(v.a), id(v.b)}
		slices.Sort(pair)
		return digest("pair", pair[0], pair[1]), []*graph.Test{v.a, v.b}
	case *graph.Test:
		return id(v), []*graph.Test{v}
	}
	return whole, cases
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

// pairTests matches declarations whose key is unique in both revisions, then
// unchanged declarations that moved or gained a same-named sibling.
func pairTests(before, after []*graph.Test) map[*graph.Test]*graph.Test {
	out := map[*graph.Test]*graph.Test{}
	paired := map[*graph.Test]bool{}
	match := func(key func(*graph.Test) string) {
		unique := func(tests []*graph.Test) map[string]*graph.Test {
			m := map[string]*graph.Test{}
			for _, t := range tests {
				if t.ParseLoss() || paired[t] {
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
	match(pairKey)
	match(func(t *graph.Test) string { return digest(t.Name, string(t.DeclarationHash[:])) })
	return out
}
