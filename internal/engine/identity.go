package engine

import (
	"fmt"
	"slices"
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

// The kind of key defines a binding. Its value identifies one case.
func keyRole(p graph.Parameter) string {
	if p.MapEntry {
		return "map"
	}
	if p.Key != nil {
		return "index"
	}
	return ""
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
		parts = cellParts(parts, p)
		if parts == nil {
			return "open", false
		}
	}
	return digest(parts...), true
}

func cellParts(parts []string, p graph.Parameter) []string {
	switch role := keyRole(p); role {
	case "map":
		parts = scalarParts(append(parts, role), p.Key)
		if parts == nil {
			return nil
		}
	case "index":
		if !stableInput(p.Key) {
			return nil
		}
		parts = append(parts, role, p.Key.Raw)
	}
	return scalarParts(parts, p.Value)
}

func positional(t *graph.Test) bool {
	return t.RowKind == graph.IndexedRow && len(t.Parameters) >= 2 && t.Parameters[0].Name == ""
}

// Sorting whole cells keeps each key with its value
// and preserves multiplicities without trying permutations of the row.
func unorderedInputs(t *graph.Test, family string) string {
	if !positional(t) {
		return ""
	}
	cells := make([]string, 0, len(t.Parameters)+1)
	var parts [7]string
	for _, p := range t.Parameters {
		cell := cellParts(parts[:0], p)
		if p.Name != "" || cell == nil {
			return ""
		}
		cells = append(cells, digest(cell...))
	}
	slices.Sort(cells)
	return digest(append(cells, family)...)
}

func scalarParts(parts []string, v *graph.Value) []string {
	if !stableInput(v) {
		return nil
	}
	raw := v.Raw
	switch v.Kind {
	case "number":
		if v.NumberKind == graph.UnknownNumber {
			return nil
		}
	case "text":
		text, ok := v.StringValue()
		if !ok {
			return nil
		}
		raw = text
	case "bool", "null":
	default:
		return nil
	}
	return append(parts, v.Kind, strconv.Itoa(int(v.NumberKind)), raw)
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

// A later duplicate can change the ID of the first test. Count all keys
// before assigning source-order ordinals to identical declarations.
type caseOrder struct {
	total, seen map[string]int
}

func newCaseOrder() caseOrder { return caseOrder{map[string]int{}, map[string]int{}} }

func (o caseOrder) add(t *graph.Test) caseIdentity {
	identity := pairKey(t)
	o.total[identity.id]++
	return identity
}

func (o caseOrder) id(path, k string, hash [32]byte) string {
	if o.total[k] == 1 {
		return digest(digest(path, k), "1")
	}
	anchor := fmt.Sprintf("%x", hash)
	o.seen[k+anchor]++
	return digest(digest(path, k), "duplicate", anchor, strconv.Itoa(o.seen[k+anchor]))
}

func identify(tests []*graph.Test, path string) map[*graph.Test]caseIdentity {
	ids := make(map[*graph.Test]caseIdentity, len(tests))
	order := newCaseOrder()
	for _, t := range tests {
		ids[t] = order.add(t)
	}
	for _, t := range tests {
		identity := ids[t]
		identity.id = order.id(path, identity.id, t.DeclarationHash)
		ids[t] = identity
	}
	return ids
}

// Resolve locality in the operation's own revision. An external file
// can move to the old owner path without becoming a local function.
func (moves fileMoves) operationKey(op *graph.Operation, owner string) string {
	name, target := canonicalBinding(op.Name), op.StableTarget
	if target == "" {
		return digest("op", name, op.Target)
	}
	if op.Summary != nil && (op.Summary.Path == owner || len(moves) != 0) {
		// Only the declared path identifies the separator in names containing '#'.
		from := op.Summary.Path
		if rest, known := strings.CutPrefix(target, from+"#"); known && from != "" {
			switch to := moves.at(from).to; {
			case from == owner:
				target = ".#" + rest
			case to == "":
				// An incoming transfer displaced this target.
				return digest("displaced", name, target)
			case to != from:
				target = to + "#" + rest
			}
		}
	}
	return digest("op", name, target)
}

// Identical source can change which of two same-named calls registers a
// test. Preserve its declaration site as well as the values of a table row.
type candidateKey struct {
	name string
	siteKey
	open bool
}

func declaration(name string, scope []string, at siteKey, source func() [32]byte, body bool) candidateKey {
	k := candidateKey{siteKey: at, open: at.repeated}
	if body {
		h := source()
		k.name = digest(name, string(h[:]))
	} else {
		k.name = familyKey(name, scope)
	}
	return k
}

func (f registrationFile) candidate(t *graph.Test, body bool) candidateKey {
	at := f.siteKey(t.Path, registrationSite(t))
	k := declaration(caseName(t), t.Container, at, func() [32]byte { return t.DeclarationHash }, body)
	if t.RowKind != graph.SingleTest {
		row, known := rowKey(t)
		k.name = digest(k.name, row)
		k.open = k.open || !known
	}
	return k
}

// matchDeclarations pairs unique scoped names, then unchanged bodies across
// edits, including moves between containers. Neither pass uses source order.
func matchDeclarations[T any](before, after []*T, leftFile, rightFile registrationFile, key func(registrationFile, *T, bool) candidateKey) map[*T]*T {
	out := map[*T]*T{}
	paired := map[*T]bool{}
	unique := func(tests []*T, file registrationFile, body bool) map[candidateKey]*T {
		m := map[candidateKey]*T{}
		for _, t := range tests {
			if paired[t] {
				continue
			}
			k := key(file, t, body)
			if !body && file.aligned != nil && (k.fixed || k.repeated) {
				// A fixed site still competes with its siblings for a
				// scoped name. Do not pair the remainder by elimination.
				m[candidateKey{name: k.name, siteKey: siteKey{path: k.path}}] = nil
			}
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
		left := unique(before, leftFile, body)
		for k, t := range unique(after, rightFile, body) {
			if prev := left[k]; t != nil && prev != nil {
				out[t] = prev
				paired[t], paired[prev] = true, true
			}
		}
	}
	return out
}

func pairTests(before, after []*graph.Test, sites registrationSites, settled map[registration]enrollment) map[*graph.Test]*graph.Test {
	// Crossed targets can make opposite rows compete even when both ordered
	// keys survive. Require uniqueness without order, then check order too.
	crossed := func(t *graph.Test, at siteKey) bool {
		return positional(t) && settled[registration{at, scopedKey(t, caseName(t))}].crossed
	}
	out := matchDeclarations(before, after, sites.before, sites.after, func(f registrationFile, t *graph.Test, body bool) candidateKey {
		if t.Unread() {
			return candidateKey{open: true}
		}
		k := f.candidate(t, body)
		if !k.open && crossed(t, k.siteKey) {
			k = declaration(caseName(t), t.Container, k.siteKey, func() [32]byte { return t.DeclarationHash }, body)
			k.name = unorderedInputs(t, k.name)
		}
		// A literal entry identifies an existing row only if the whole
		// registration matches too. Unmatched collections stay open.
		if entry := literalRow(t); entry != nil && !body {
			k.name = digest(k.name, string(t.DeclarationHash[:]), string(entry[:]))
			k.open = k.repeated
		}
		return k
	})
	if settled != nil {
		for t, prior := range out {
			if positional(t) && crossed(t, sites.after.siteKey(t.Path, registrationSite(t))) {
				left, _ := rowKey(prior)
				right, _ := rowKey(t)
				if left != right {
					delete(out, t)
				}
			}
		}
	}
	return out
}

func registrationSite(t *graph.Test) syntax.Span {
	return syntax.Span{Line: t.Line, Column: t.Column, Start: t.Start, End: t.End}
}
