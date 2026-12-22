package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type javaClassInfo struct {
	node       *node
	name       string
	superclass string
	parent     *node
	fields     map[string]bool
	methods    map[string]bool
	before     []*node
	after      []*node
}

type javaClassIndex struct {
	byID   map[uintptr]*javaClassInfo
	byName map[string]*javaClassInfo
}

func javaAnnotations(n *node) []*node {
	if n == nil {
		return nil
	}
	var out []*node
	for _, c := range children(n) {
		if kind(c) == "modifiers" {
			for _, m := range children(c) {
				if kind(m) == "marker_annotation" || kind(m) == "annotation" {
					out = append(out, m)
				}
			}
			break
		}
	}
	return out
}

func javaEnclosingClass(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class_declaration" {
			return p
		}
	}
	return nil
}

func javaQualifiedMethodName(s source, n *node) string {
	name := s.text(field(n, "name"))
	if name == "" {
		return ""
	}
	var parts []string
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class_declaration" {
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

func (s source) javaIsTestMethod(n *node) bool {
	if kind(n) != "method_declaration" || field(n, "body") == nil {
		return false
	}
	for _, ann := range javaAnnotations(n) {
		if _, e, ok := s.javaImports.resolveAnnotation(s, ann); ok && e.Registration == "test" {
			return true
		}
	}
	return false
}

func (b *builder) javaClassSetupIndex(root *node) *javaClassIndex {
	idx := &javaClassIndex{
		byID:   map[uintptr]*javaClassInfo{},
		byName: map[string]*javaClassInfo{},
	}
	traverse(root, func(n *node) bool {
		if kind(n) != "class_declaration" {
			return true
		}
		info := &javaClassInfo{
			node:    n,
			name:    b.text(field(n, "name")),
			parent:  javaEnclosingClass(n),
			fields:  map[string]bool{},
			methods: map[string]bool{},
		}
		if sc := field(n, "superclass"); sc != nil {
			for _, c := range children(sc) {
				raw := b.text(c)
				if idx := strings.Index(raw, "<"); idx >= 0 {
					raw = raw[:idx]
				}
				info.superclass = strings.TrimSpace(raw)
				break
			}
		}
		for _, member := range children(field(n, "body")) {
			switch kind(member) {
			case "field_declaration":
				for _, c := range children(member) {
					if kind(c) == "variable_declarator" {
						if fn := b.text(field(c, "name")); fn != "" {
							info.fields[fn] = true
						}
					}
				}
			case "method_declaration":
				if mn := b.text(field(member, "name")); mn != "" {
					info.methods[mn] = true
				}
				if field(member, "body") == nil {
					continue
				}
				for _, ann := range javaAnnotations(member) {
					_, e, ok := b.javaImports.resolveAnnotation(b.source, ann)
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

func (b *builder) isJavaKnownBase(super string) bool {
	if super == "" || super == "Object" || super == "java.lang.Object" {
		return true
	}
	if super == "junit.framework.TestCase" {
		return true
	}
	if super == "TestCase" && b.javaImports != nil && b.javaImports.types["TestCase"] == "junit.framework.TestCase" {
		return true
	}
	return false
}

func (b *builder) javaSetupScope(_ *unit, n *node) SetupScope {
	clsNode := javaEnclosingClass(n)
	if clsNode == nil || b.javaClasses == nil {
		return SetupScope{}
	}
	info := b.javaClasses.byID[clsNode.Id()]
	if info == nil {
		return SetupScope{}
	}
	scope := SetupScope{Receiver: "this"}

	// Collect enclosing outer classes (for @Nested test classes) outer-to-inner,
	// and inheritance chains parent-to-child.
	var nesting []*javaClassInfo
	for cur := info; cur != nil; {
		nesting = append(nesting, cur)
		if cur.parent == nil {
			break
		}
		cur = b.javaClasses.byID[cur.parent.Id()]
	}
	slices.Reverse(nesting)

	hasUntrackedBase := false
	fields := map[string]bool{}
	var allBefore []*node
	var allAfter []*node

	for _, cls := range nesting {
		var chain []*javaClassInfo
		visited := map[uintptr]bool{}
		cur := cls
		for depth := 0; depth < 16 && cur != nil; depth++ {
			if visited[cur.node.Id()] {
				hasUntrackedBase = true
				break
			}
			visited[cur.node.Id()] = true
			chain = append(chain, cur)
			if b.isJavaKnownBase(cur.superclass) {
				break
			}
			if local, ok := b.javaClasses.byName[cur.superclass]; ok && local != nil {
				cur = local
				continue
			}
			hasUntrackedBase = true
			break
		}
		slices.Reverse(chain)
		for _, c := range chain {
			for f := range c.fields {
				fields[f] = true
			}
			allBefore = append(allBefore, c.before...)
		}
		for i := len(chain) - 1; i >= 0; i-- {
			allAfter = append(allAfter, chain[i].after...)
		}
	}

	b.classFields = fields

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

func (b *builder) javaPrepareTest(u *unit, n *node) {
	checkSkip := func(node *node) {
		for _, ann := range javaAnnotations(node) {
			_, e, ok := b.javaImports.resolveAnnotation(b.source, ann)
			if !ok {
				continue
			}
			if e.Registration == "skip" {
				u.skipped = true
				return
			}
			// The runner executes the tests that a factory method returns.
			u.hasSubtests = u.hasSubtests || e.Variant == "factory"
			if e.Registration == "test" && kind(ann) == "annotation" {
				for _, arg := range children(field(ann, "arguments")) {
					if kind(arg) == "element_value_pair" && b.text(field(arg, "key")) == "enabled" && b.text(field(arg, "value")) == "false" {
						u.skipped = true
						return
					}
				}
			}
		}
	}
	checkSkip(n)
	for p := javaEnclosingClass(n); p != nil && !u.skipped; p = javaEnclosingClass(p) {
		checkSkip(p)
	}
}

func (b *builder) javaDeclaredRows(u *unit, n *node) (DeclaredRows, bool) {
	var (
		found   bool
		isParam bool
		out     DeclaredRows
	)
	for _, ann := range javaAnnotations(n) {
		_, e, ok := b.javaImports.resolveAnnotation(b.source, ann)
		if !ok {
			continue
		}
		if e.Registration == "test" && e.Variant == "parameterized" {
			isParam = true
		}
		if e.Registration != "rows" {
			continue
		}
		if found {
			// Multiple row sources combine dynamically; keep unknown.
			return DeclaredRows{Unknown: true}, true
		}
		found = true
		switch e.Variant {
		case "values":
			rows, ok := b.javaValueSourceRows(ann)
			out = DeclaredRows{Rows: rows, Unknown: !ok}
		case "csv":
			rows, ok := b.javaCsvSourceRows(ann, len(u.params))
			out = DeclaredRows{Rows: rows, Unknown: !ok}
		default:
			out = DeclaredRows{Unknown: true}
		}
	}
	if !found && isParam {
		return DeclaredRows{Unknown: true}, true
	}
	return out, found
}

func (s source) javaLiteralTerm(n *node) (term, bool) {
	if n == nil {
		return term{}, false
	}
	switch kind(n) {
	case "decimal_integer_literal", "decimal_floating_point_literal", "string_literal", "character_literal", "true", "false", "null_literal":
		return s.term(n, 0), true
	case "unary_expression":
		op := s.text(field(n, "operator"))
		if (op == "-" || op == "+") && n.NamedChildCount() == 1 {
			sub := n.NamedChild(0)
			if kind(sub) == "decimal_integer_literal" || kind(sub) == "decimal_floating_point_literal" {
				t := term{raw: s.text(n), at: s.span(n)}
				cleaned := strings.ReplaceAll(strings.TrimRight(t.raw, "lL"), "_", "")
				if _, err := strconv.ParseInt(cleaned, 10, 64); err == nil {
					t.kind = "number"
				}
				return t, true
			}
		}
	}
	return term{}, false
}

func (b *builder) javaValueSourceRows(ann *node) ([][]term, bool) {
	args := children(field(ann, "arguments"))
	if len(args) != 1 || kind(args[0]) != "element_value_pair" {
		return nil, false
	}
	val := field(args[0], "value")
	if val == nil {
		return nil, false
	}
	var items []*node
	if kind(val) == "element_value_array_initializer" {
		items = children(val)
	} else {
		items = []*node{val}
	}
	if len(items) == 0 || len(items) > maxDeclaredRows {
		return nil, false
	}
	rows := make([][]term, 0, len(items))
	for _, item := range items {
		t, ok := b.javaLiteralTerm(item)
		if !ok {
			return nil, false
		}
		rows = append(rows, []term{t})
	}
	return rows, true
}

func (b *builder) javaCsvSourceRows(ann *node, paramCount int) ([][]term, bool) {
	args := children(field(ann, "arguments"))
	if len(args) == 0 {
		return nil, false
	}
	var val *node
	delimiter := ","
	for _, arg := range args {
		if kind(arg) == "element_value_pair" {
			k := b.text(field(arg, "key"))
			switch k {
			case "value", "textBlock":
				val = field(arg, "value")
			case "delimiter":
				d := trim(b.text(field(arg, "value")))
				if d != "" {
					delimiter = d
				}
			case "delimiterString":
				d := trim(b.text(field(arg, "value")))
				if d != "" {
					delimiter = d
				}
			default:
				return nil, false
			}
		} else {
			if val != nil {
				return nil, false
			}
			val = arg
		}
	}
	if val == nil {
		return nil, false
	}
	var items []*node
	if kind(val) == "element_value_array_initializer" {
		items = children(val)
	} else {
		items = []*node{val}
	}
	if len(items) == 0 || len(items) > maxDeclaredRows {
		return nil, false
	}
	rows := make([][]term, 0, len(items))
	for _, item := range items {
		if kind(item) != "string_literal" {
			return nil, false
		}
		raw := trim(b.text(item))
		parts := strings.Split(raw, delimiter)
		if paramCount > 0 && len(parts) != paramCount {
			return nil, false
		}
		at := b.span(item)
		row := make([]term, 0, len(parts))
		for _, p := range parts {
			cell := strings.TrimSpace(p)
			t := term{raw: cell, at: at}
			switch {
			case cell == "true" || cell == "false":
				t.kind = "bool"
			case cell == "" || cell == "null":
				t.kind = "null"
			default:
				if _, err := strconv.ParseInt(cell, 10, 64); err == nil {
					t.kind = "number"
				} else {
					t.kind = "text"
					t.raw = `"` + strings.Trim(cell, "'") + `"`
				}
			}
			row = append(row, t)
		}
		rows = append(rows, row)
	}
	return rows, true
}
