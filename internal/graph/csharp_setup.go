package graph

import (
	"slices"
	"strconv"
	"strings"
	"unicode"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type csharpClassInfo struct {
	node      *node
	name      string
	bases     []string
	isPartial bool
	parent    *node
	fields    map[string]bool
	methods   map[string]bool
	ctors     []*node
	before    []*node
	after     []*node
}

type csharpClassIndex struct {
	byID   map[uintptr]*csharpClassInfo
	byName map[string]*csharpClassInfo
}

func csharpAttributes(n *node) []*node {
	if n == nil {
		return nil
	}
	var out []*node
	for _, c := range children(n) {
		if kind(c) == "attribute_list" {
			for _, a := range children(c) {
				if kind(a) == "attribute" {
					out = append(out, a)
				}
			}
		}
	}
	return out
}

func (s source) csharpHasModifier(n *node, mod string) bool {
	if n == nil {
		return false
	}
	for _, c := range children(n) {
		if kind(c) == "modifier" && s.text(c) == mod {
			return true
		}
	}
	return false
}

func csharpEnclosingClass(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch kind(p) {
		case "class_declaration", "struct_declaration", "record_declaration":
			return p
		}
	}
	return nil
}

func csharpQualifiedMethodName(s source, n *node) string {
	name := s.text(field(n, "name"))
	if name == "" {
		return ""
	}
	var parts []string
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch kind(p) {
		case "class_declaration", "struct_declaration", "record_declaration":
			if cn := s.text(field(p, "name")); cn != "" {
				parts = append(parts, cn)
			}
		}
	}
	if len(parts) == 0 {
		return name
	}
	slices.Reverse(parts)
	parts = append(parts, name)
	return strings.Join(parts, ".")
}

func (s source) csharpIsTestMethod(n *node) bool {
	if kind(n) != "method_declaration" || field(n, "body") == nil {
		return false
	}
	for _, attr := range csharpAttributes(n) {
		t, e, ok := s.csharpImports.resolveAttribute(s, attr)
		if !ok {
			continue
		}
		if e.Registration == "test" {
			return true
		}
		// In NUnit, [TestCase(...)] registers a test method without requiring [Test].
		if e.Registration == "rows" && t != nil && t.Framework == "nunit" {
			return true
		}
	}
	return false
}

func (b *builder) csharpClassSetupIndex(root *node) *csharpClassIndex {
	idx := &csharpClassIndex{
		byID:   map[uintptr]*csharpClassInfo{},
		byName: map[string]*csharpClassInfo{},
	}
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "class_declaration", "struct_declaration", "record_declaration":
		default:
			return true
		}
		info := &csharpClassInfo{
			node:      n,
			name:      b.text(field(n, "name")),
			isPartial: b.csharpHasModifier(n, "partial"),
			parent:    csharpEnclosingClass(n),
			fields:    map[string]bool{},
			methods:   map[string]bool{},
		}
		for _, c := range children(n) {
			if kind(c) == "base_list" {
				for _, bt := range children(c) {
					raw := strings.TrimSpace(b.text(bt))
					if i := strings.Index(raw, "<"); i >= 0 {
						raw = raw[:i]
					}
					if raw != "" {
						info.bases = append(info.bases, raw)
					}
				}
			}
		}
		for _, member := range children(field(n, "body")) {
			switch kind(member) {
			case "field_declaration":
				for _, c := range children(member) {
					if kind(c) == "variable_declaration" {
						for _, vd := range children(c) {
							if kind(vd) == "variable_declarator" {
								if fn := b.text(field(vd, "name")); fn != "" {
									info.fields[fn] = true
								}
							}
						}
					}
				}
			case "property_declaration":
				if pn := b.text(field(member, "name")); pn != "" {
					info.fields[pn] = true
				}
			case "constructor_declaration":
				if field(member, "body") != nil {
					info.ctors = append(info.ctors, member)
				}
			case "method_declaration":
				if mn := b.text(field(member, "name")); mn != "" {
					info.methods[mn] = true
				}
				if field(member, "body") == nil {
					continue
				}
				for _, attr := range csharpAttributes(member) {
					_, e, ok := b.csharpImports.resolveAttribute(b.source, attr)
					if !ok {
						continue
					}
					switch e.Effect {
					case fw.Setup:
						info.before = append(info.before, member)
					case fw.Teardown:
						info.after = append(info.after, member)
					}
				}
			}
		}
		idx.byID[n.Id()] = info
		if info.name != "" {
			if _, exists := idx.byName[info.name]; exists {
				idx.byName[info.name] = nil
			} else {
				idx.byName[info.name] = info
			}
		}
		return true
	})
	return idx
}

func isCSharpInterfaceName(name string) bool {
	if dot := strings.LastIndex(name, "."); dot >= 0 {
		name = name[dot+1:]
	}
	if len(name) >= 2 && name[0] == 'I' && unicode.IsUpper(rune(name[1])) {
		return true
	}
	return false
}

func isCSharpKnownBase(base string) bool {
	if base == "" || base == "object" || base == "Object" || base == "System.Object" {
		return true
	}
	return isCSharpInterfaceName(base)
}

func (b *builder) csharpSetupScope(_ *unit, n *node) SetupScope {
	clsNode := csharpEnclosingClass(n)
	if clsNode == nil || b.csharpClasses == nil {
		return SetupScope{}
	}
	info := b.csharpClasses.byID[clsNode.Id()]
	if info == nil {
		return SetupScope{}
	}
	scope := SetupScope{Receiver: "this"}

	var nesting []*csharpClassInfo
	for cur := info; cur != nil; {
		nesting = append(nesting, cur)
		if cur.parent == nil {
			break
		}
		cur = b.csharpClasses.byID[cur.parent.Id()]
	}
	slices.Reverse(nesting)

	hasUntrackedBase := false
	hasPartial := false
	fields := map[string]bool{}
	var allBefore []*node
	var allAfter []*node

	for _, cls := range nesting {
		var chain []*csharpClassInfo
		visited := map[uintptr]bool{}
		cur := cls
		for depth := 0; depth < 16 && cur != nil; depth++ {
			if visited[cur.node.Id()] {
				hasUntrackedBase = true
				break
			}
			visited[cur.node.Id()] = true
			if cur.isPartial {
				hasPartial = true
			}
			chain = append(chain, cur)
			var next *csharpClassInfo
			for _, base := range cur.bases {
				if isCSharpKnownBase(base) {
					continue
				}
				if local, ok := b.csharpClasses.byName[base]; ok && local != nil {
					next = local
					break
				}
				hasUntrackedBase = true
			}
			cur = next
		}
		slices.Reverse(chain)
		for _, c := range chain {
			for f := range c.fields {
				fields[f] = true
			}
			allBefore = append(allBefore, c.ctors...)
			allBefore = append(allBefore, c.before...)
		}
		for i := len(chain) - 1; i >= 0; i-- {
			allAfter = append(allAfter, chain[i].after...)
		}
	}

	b.classFields = fields

	if hasPartial {
		scope.Unknowns = append(scope.Unknowns, event{
			op:   "unknown",
			at:   b.span(clsNode),
			name: "partial class",
		})
	}
	if hasUntrackedBase {
		scope.Unknowns = append(scope.Unknowns, event{
			op:   "unknown",
			at:   b.span(clsNode),
			name: "inherited setup",
		})
	}

	for _, fn := range allBefore {
		scope.Before = append(scope.Before, SetupHook{
			At:       b.span(fn),
			Body:     field(fn, "body"),
			Receiver: "this",
		})
	}
	for _, fn := range allAfter {
		scope.After = append(scope.After, SetupHook{
			At:       b.span(fn),
			Body:     field(fn, "body"),
			Receiver: "this",
		})
	}
	return scope
}

func csharpAttrArgs(attr *node) []*node {
	for _, c := range children(attr) {
		if kind(c) == "attribute_argument_list" {
			return children(c)
		}
	}
	return nil
}

func (b *builder) csharpPrepareTest(u *unit, n *node) {
	checkSkip := func(node *node) {
		for _, attr := range csharpAttributes(node) {
			_, e, ok := b.csharpImports.resolveAttribute(b.source, attr)
			if !ok {
				continue
			}
			if e.Registration == "skip" {
				u.skipped = true
				return
			}
			if e.Registration == "test" {
				for _, arg := range csharpAttrArgs(attr) {
					if kind(arg) == "attribute_argument" && b.text(field(arg, "name")) == "Skip" {
						u.skipped = true
						return
					}
				}
			}
		}
	}
	checkSkip(n)
	for p := csharpEnclosingClass(n); p != nil && !u.skipped; p = csharpEnclosingClass(p) {
		checkSkip(p)
	}
}

func (b *builder) csharpDeclaredRows(u *unit, n *node) (DeclaredRows, bool) {
	var (
		found   bool
		isParam bool
		rows    [][]term
	)
	for _, attr := range csharpAttributes(n) {
		_, e, ok := b.csharpImports.resolveAttribute(b.source, attr)
		if !ok {
			continue
		}
		if e.Registration == "test" && e.Variant == "parameterized" {
			isParam = true
		}
		if e.Registration != "rows" {
			continue
		}
		found = true
		switch e.Variant {
		case "inline":
			row, ok := b.csharpInlineRow(attr, len(u.params))
			if !ok {
				return DeclaredRows{Unknown: true}, true
			}
			rows = append(rows, row)
		default:
			return DeclaredRows{Unknown: true}, true
		}
	}
	if !found && isParam {
		return DeclaredRows{Unknown: true}, true
	}
	if !found {
		return DeclaredRows{}, false
	}
	if len(rows) == 0 || len(rows) > maxDeclaredRows {
		return DeclaredRows{Unknown: true}, true
	}
	return DeclaredRows{Rows: rows}, true
}

func (s source) csharpLiteralTerm(n *node) (term, bool) {
	if n == nil {
		return term{}, false
	}
	switch kind(n) {
	case "integer_literal", "real_literal", "string_literal", "verbatim_string_literal", "raw_string_literal", "character_literal", "boolean_literal", "null_literal":
		return s.term(n, 0), true
	case "prefix_unary_expression":
		raw := strings.TrimSpace(s.text(n))
		if (strings.HasPrefix(raw, "-") || strings.HasPrefix(raw, "+")) && n.NamedChildCount() == 1 {
			sub := n.NamedChild(0)
			if kind(sub) == "integer_literal" || kind(sub) == "real_literal" {
				t := term{raw: raw, at: s.span(n)}
				cleaned := strings.ReplaceAll(strings.TrimRight(raw, "uUlLmMfFdD"), "_", "")
				if _, err := strconv.ParseInt(cleaned, 10, 64); err == nil {
					t.kind = "number"
				}
				return t, true
			}
		}
	}
	return term{}, false
}

func (b *builder) csharpInlineRow(attr *node, paramCount int) ([]term, bool) {
	args := csharpAttrArgs(attr)
	var row []term
	for _, arg := range args {
		if kind(arg) != "attribute_argument" {
			return nil, false
		}
		if nameNode := field(arg, "name"); nameNode != nil {
			k := b.text(nameNode)
			// Skip metadata properties like DisplayName/TestName/Skip;
			// ExpectedResult changes return-value semantics so keep unknown.
			if k == "ExpectedResult" {
				return nil, false
			}
			continue
		}
		if arg.NamedChildCount() == 0 {
			return nil, false
		}
		val := arg.NamedChild(arg.NamedChildCount() - 1)
		t, ok := b.csharpLiteralTerm(val)
		if !ok {
			return nil, false
		}
		row = append(row, t)
	}
	if len(row) == 0 {
		return nil, false
	}
	if paramCount > 0 && len(row) != paramCount {
		return nil, false
	}
	return row, true
}
