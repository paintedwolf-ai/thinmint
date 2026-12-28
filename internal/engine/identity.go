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
	named := t.Parameters[0].Name != ""
	fields := 3 * len(t.Parameters)
	if named {
		fields += len(t.Parameters) + 1
	}
	parts := make([]string, 0, fields)
	if named {
		parts = append(parts, "named")
	}
	for i, p := range t.Parameters {
		if (p.Name != "") != named {
			return "open", false
		}
		if named {
			if i > 0 && p.Name == t.Parameters[i-1].Name {
				return "open", false
			}
			parts = append(parts, p.Name)
		}
		v := p.Value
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

// A complete local entry can distinguish rows, but cannot prove that
// an unmatched row is new. Keep it out of the scalar novelty key.
func literalRow(t *graph.Test) *[32]byte {
	if t.RowKind != graph.IndexedRow || t.Unread() || t.LiteralRowHash == nil || len(t.Parameters) != 1 {
		return nil
	}
	v := t.Parameters[0].Value
	if stableInput(v) && v.Kind == "collection" && v.Path == t.Path && !v.Killed {
		return t.LiteralRowHash
	}
	return nil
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

// An open row needs a display ID, but cannot identify an acknowledgement.
type caseIdentity struct {
	id   string
	open bool
}

// pairKey identifies a declaration within its file. Container segments and
// row values are length-delimited so distinct nestings never collide.
func pairKey(t *graph.Test) caseIdentity {
	if entry := literalRow(t); entry != nil {
		return caseIdentity{id: caseKey(t, digest("literal", string(entry[:])))}
	}
	row, known := rowKey(t)
	return caseIdentity{id: caseKey(t, row), open: !known}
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
func identify(tests []*graph.Test, path string) map[*graph.Test]caseIdentity {
	ids := make(map[*graph.Test]caseIdentity, len(tests))
	total := map[string]int{}
	for _, t := range tests {
		identity := pairKey(t)
		ids[t] = identity
		total[identity.id]++
	}
	seen := map[string]int{}
	for _, t := range tests {
		identity := ids[t]
		k := identity.id
		if total[k] == 1 {
			identity.id = digest(digest(path, k), "1")
		} else {
			anchor := fmt.Sprintf("%x", t.DeclarationHash)
			seen[k+anchor]++
			identity.id = digest(digest(path, k), "duplicate", anchor, strconv.Itoa(seen[k+anchor]))
		}
		ids[t] = identity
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

func declaration(name string, scope []string, site syntax.Span, fixed bool) candidateKey {
	k := candidateKey{name: familyKey(name, scope)}
	if fixed {
		k.start, k.end = site.Start, site.End
	}
	return k
}

func byBody(name string, hash [32]byte) candidateKey {
	return candidateKey{name: digest(name, string(hash[:]))}
}

func candidate(t *graph.Test, fixed bool) candidateKey {
	k := declaration(caseName(t), t.Container, registrationSite(t), fixed)
	if t.RowKind != graph.SingleTest {
		row, known := rowKey(t)
		k.name = digest(k.name, row)
		k.open = !known
	}
	return k
}

// matchDeclarations pairs unique scoped names, then unchanged bodies across
// edits, including moves between containers. Neither pass uses source order.
func matchDeclarations[T any](before, after []*T, fixed bool, key func(*T, bool) candidateKey) map[*T]*T {
	out := map[*T]*T{}
	paired := map[*T]bool{}
	unique := func(tests []*T, body bool) map[candidateKey]*T {
		m := map[candidateKey]*T{}
		for _, t := range tests {
			if paired[t] {
				continue
			}
			k := key(t, body)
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
	for _, body := range []bool{false, true} {
		if len(out) == len(before) || len(out) == len(after) {
			break
		}
		left := unique(before, body)
		for k, t := range unique(after, body) {
			if prev := left[k]; t != nil && prev != nil {
				out[t] = prev
				paired[t], paired[prev] = true, true
			}
		}
		if fixed {
			break
		}
	}
	return out
}

func pairTests(before, after []*graph.Test, fixed bool) map[*graph.Test]*graph.Test {
	return matchDeclarations(before, after, fixed, func(t *graph.Test, body bool) candidateKey {
		if t.Unread() || body && t.RowKind != graph.SingleTest {
			return candidateKey{open: true}
		}
		if body {
			return byBody(t.Name, t.DeclarationHash)
		}
		k := candidate(t, fixed)
		// A literal entry identifies an existing row only if the whole
		// registration matches too. Unmatched collections stay open.
		if entry := literalRow(t); entry != nil {
			k.name = digest(k.name, string(t.DeclarationHash[:]), string(entry[:]))
			k.open = false
		}
		return k
	})
}

func registrationSite(t *graph.Test) syntax.Span {
	return syntax.Span{Line: t.Line, Column: t.Column, Start: t.Start, End: t.End}
}
