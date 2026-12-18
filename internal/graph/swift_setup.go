package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type swiftTypeInfo struct {
	node     *node
	declKind string // "class", "struct", "actor", "enum", "extension"
	name     string
	inherits []string
	parent   *node
	fields   map[string]bool
	methods  map[string]bool
	before   []*node
	after    []*node
	inits    []*node
	isXCTest bool
}

type swiftTypeIndex struct {
	byID   map[uintptr]*swiftTypeInfo
	byName map[string]*swiftTypeInfo
}

func swiftDeclKind(s source, n *node) string {
	if n == nil {
		return ""
	}
	if dk := field(n, "declaration_kind"); dk != nil {
		return s.text(dk)
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if !c.IsNamed() {
			txt := s.text(c)
			switch txt {
			case "class", "struct", "actor", "enum", "extension":
				return txt
			}
		}
	}
	return "class"
}

func swiftAttributes(n *node) []*node {
	if n == nil {
		return nil
	}
	var out []*node
	for _, c := range children(n) {
		if kind(c) == "modifiers" {
			for _, m := range children(c) {
				if kind(m) == "attribute" {
					out = append(out, m)
				}
			}
		} else if kind(c) == "attribute" {
			out = append(out, c)
		}
	}
	return out
}

func swiftHasModifier(s source, n *node, want string) bool {
	if n == nil {
		return false
	}
	for _, c := range children(n) {
		if kind(c) == "modifiers" {
			for _, m := range children(c) {
				if strings.TrimSpace(s.text(m)) == want {
					return true
				}
			}
		}
	}
	return false
}

func swiftEnclosingType(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class_declaration" {
			return p
		}
	}
	return nil
}

func swiftQualifiedName(s source, n *node) string {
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

func swiftHasThrows(n *node) bool {
	if n == nil {
		return false
	}
	for _, c := range children(n) {
		if kind(c) == "throws" {
			return true
		}
	}
	return false
}

func swiftFuncParams(s source, n *node) []string {
	var args []string
	for _, c := range children(n) {
		if kind(c) != "parameter" {
			continue
		}
		if name := field(c, "name"); name != nil && kind(name) == "simple_identifier" {
			args = append(args, s.text(name))
		}
	}
	return args
}

func (b *builder) swiftTypeIndex(root *node) *swiftTypeIndex {
	idx := &swiftTypeIndex{
		byID:   map[uintptr]*swiftTypeInfo{},
		byName: map[string]*swiftTypeInfo{},
	}
	var all []*swiftTypeInfo
	traverse(root, func(n *node) bool {
		if kind(n) != "class_declaration" {
			return true
		}
		dk := swiftDeclKind(b.source, n)
		info := &swiftTypeInfo{
			node:     n,
			declKind: dk,
			name:     b.text(field(n, "name")),
			parent:   swiftEnclosingType(n),
			fields:   map[string]bool{},
			methods:  map[string]bool{},
		}
		for _, c := range children(n) {
			if kind(c) == "inheritance_specifier" {
				if base := field(c, "inherits_from"); base != nil {
					raw := b.text(base)
					if gi := strings.Index(raw, "<"); gi >= 0 {
						raw = raw[:gi]
					}
					raw = strings.TrimSpace(raw)
					if raw != "" {
						info.inherits = append(info.inherits, raw)
					}
				}
			}
		}
		for _, member := range children(field(n, "body")) {
			switch kind(member) {
			case "property_declaration":
				if pat := field(member, "name"); pat != nil {
					if id := field(pat, "bound_identifier"); id != nil {
						if fn := b.text(id); fn != "" {
							info.fields[fn] = true
						}
					}
				}
			case "init_declaration":
				if field(member, "body") != nil && len(swiftFuncParams(b.source, member)) == 0 {
					info.inits = append(info.inits, member)
				}
			case "function_declaration":
				mn := b.text(field(member, "name"))
				if mn != "" {
					info.methods[mn] = true
				}
				if field(member, "body") == nil {
					continue
				}
				if b.swiftImports != nil && b.swiftImports.hasModule("XCTest") {
					if _, _, e, ok := b.swiftImports.resolveCall(b.source, "XCTest", mn); ok {
						switch e.Effect {
						case fw.Setup:
							info.before = append(info.before, member)
						case fw.Teardown:
							info.after = append(info.after, member)
						}
					}
				}
			}
		}
		idx.byID[n.Id()] = info
		all = append(all, info)
		if dk != "extension" && info.name != "" {
			if _, exists := idx.byName[info.name]; exists {
				idx.byName[info.name] = nil
			} else {
				idx.byName[info.name] = info
			}
		}
		return true
	})

	// Resolve XCTestCase inheritance transitively within the file.
	if b.swiftImports != nil && (b.swiftImports.hasModule("XCTest") || b.swiftImports.symbols["XCTestCase"] == "XCTest") {
		var checkXC func(info *swiftTypeInfo, depth int) bool
		checkXC = func(info *swiftTypeInfo, depth int) bool {
			if info == nil || depth > 16 {
				return false
			}
			if info.isXCTest {
				return true
			}
			if info.declKind == "extension" {
				if base := idx.byName[info.name]; base != nil {
					info.isXCTest = checkXC(base, depth+1)
					return info.isXCTest
				}
				return false
			}
			for _, inh := range info.inherits {
				if inh == "XCTestCase" || inh == "XCTest.XCTestCase" {
					info.isXCTest = true
					return true
				}
				if base := idx.byName[inh]; base != nil && checkXC(base, depth+1) {
					info.isXCTest = true
					return true
				}
			}
			return false
		}
		for _, info := range all {
			checkXC(info, 0)
		}
	}
	return idx
}

func (s source) swiftIsTestMethod(n *node) bool {
	if kind(n) != "function_declaration" || field(n, "body") == nil {
		return false
	}
	// Swift Testing: @Test attribute resolved via import Testing.
	for _, attr := range swiftAttributes(n) {
		if _, e, ok := s.swiftImports.resolveAttribute(s, attr); ok && e.Registration == "test" {
			return true
		}
	}
	// XCTest: func test*() inside an XCTestCase subclass (or extension in same file).
	if s.swiftImports == nil || (!s.swiftImports.hasModule("XCTest") && s.swiftImports.symbols["XCTestCase"] != "XCTest") {
		return false
	}
	name := s.text(field(n, "name"))
	if !strings.HasPrefix(name, "test") || len(name) <= 4 {
		return false
	}
	if len(swiftFuncParams(s, n)) != 0 {
		return false
	}
	if swiftHasModifier(s, n, "static") || swiftHasModifier(s, n, "class") ||
		swiftHasModifier(s, n, "private") || swiftHasModifier(s, n, "fileprivate") {
		return false
	}
	cls := swiftEnclosingType(n)
	if cls == nil {
		return false
	}
	if s.swiftTypes != nil {
		if info := s.swiftTypes.byID[cls.Id()]; info != nil {
			return info.isXCTest
		}
	}
	// Fallback when called outside builder (e.g., direct source.function).
	for _, c := range children(cls) {
		if kind(c) == "inheritance_specifier" {
			raw := strings.TrimSpace(s.text(field(c, "inherits_from")))
			if raw == "XCTestCase" || raw == "XCTest.XCTestCase" {
				return true
			}
		}
	}
	return false
}

var swiftKnownBases = map[string]bool{
	"":                        true,
	"XCTestCase":              true,
	"XCTest.XCTestCase":       true,
	"NSObject":                true,
	"Sendable":                true,
	"Equatable":               true,
	"Hashable":                true,
	"Codable":                 true,
	"Encodable":               true,
	"Decodable":               true,
	"Error":                   true,
	"LocalizedError":          true,
	"CustomStringConvertible": true,
}

func (b *builder) swiftSetupScope(_ *unit, n *node) SetupScope {
	clsNode := swiftEnclosingType(n)
	if clsNode == nil || b.swiftTypes == nil {
		return SetupScope{}
	}
	info := b.swiftTypes.byID[clsNode.Id()]
	if info == nil {
		return SetupScope{}
	}
	if info.declKind == "extension" {
		if base := b.swiftTypes.byName[info.name]; base != nil {
			info = base
		}
	}
	scope := SetupScope{Receiver: "self"}

	var nesting []*swiftTypeInfo
	for cur := info; cur != nil; {
		nesting = append(nesting, cur)
		if cur.parent == nil {
			break
		}
		cur = b.swiftTypes.byID[cur.parent.Id()]
	}
	slices.Reverse(nesting)

	hasUntrackedBase := false
	fields := map[string]bool{}
	var allBefore []*node
	var allAfter []*node

	for _, cls := range nesting {
		var chain []*swiftTypeInfo
		visited := map[uintptr]bool{}
		cur := cls
		for depth := 0; depth < 16 && cur != nil; depth++ {
			if visited[cur.node.Id()] {
				hasUntrackedBase = true
				break
			}
			visited[cur.node.Id()] = true
			chain = append(chain, cur)
			if cur.declKind != "class" {
				// Structs, actors, enums cannot inherit stored setup from a superclass.
				break
			}
			var next *swiftTypeInfo
			for _, inh := range cur.inherits {
				if swiftKnownBases[inh] {
					continue
				}
				if local, ok := b.swiftTypes.byName[inh]; ok && local != nil {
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
			allBefore = append(allBefore, c.inits...)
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
			Receiver: "self",
		})
	}
	for _, fn := range allAfter {
		scope.After = append(scope.After, SetupHook{
			At:       b.span(fn),
			Body:     field(fn, "body"),
			Receiver: "self",
		})
	}
	return scope
}

func (b *builder) swiftAttrHasDisabledTrait(attr *node) bool {
	if attr == nil {
		return false
	}
	for _, c := range children(attr) {
		switch kind(c) {
		case "prefix_expression":
			if b.text(field(c, "target")) == "disabled" {
				return true
			}
		case "call_expression":
			if c.NamedChildCount() > 0 && kind(c.NamedChild(0)) == "prefix_expression" {
				if b.text(field(c.NamedChild(0), "target")) == "disabled" {
					return true
				}
			}
		case "navigation_expression":
			if suf := field(c, "suffix"); suf != nil && b.text(field(suf, "suffix")) == "disabled" {
				return true
			}
		}
	}
	return false
}

func (b *builder) swiftPrepareTest(u *unit, n *node) {
	checkSkip := func(node *node) {
		for _, attr := range swiftAttributes(node) {
			_, e, ok := b.swiftImports.resolveAttribute(b.source, attr)
			if !ok {
				continue
			}
			if e.Registration == "test" || e.Registration == "suite" {
				if b.swiftAttrHasDisabledTrait(attr) {
					u.skipped = true
					return
				}
			}
		}
	}
	checkSkip(n)
	for p := swiftEnclosingType(n); p != nil && !u.skipped; p = swiftEnclosingType(p) {
		checkSkip(p)
	}
}

func (s source) swiftLiteralTerm(n *node) (term, bool) {
	if n == nil {
		return term{}, false
	}
	switch kind(n) {
	case "integer_literal", "real_literal", "line_string_literal", "multi_line_string_literal", "raw_string_literal", "boolean_literal", "nil_literal":
		return s.term(n, 0), true
	case "prefix_expression":
		op := strings.TrimSpace(s.text(field(n, "operation")))
		if op == "" && n.ChildCount() > 0 {
			op = strings.TrimSpace(s.text(n.Child(0)))
		}
		target := field(n, "target")
		if (op == "-" || op == "+") && (kind(target) == "integer_literal" || kind(target) == "real_literal") {
			t := term{raw: s.text(n), at: s.span(n)}
			cleaned := strings.ReplaceAll(t.raw, "_", "")
			if _, err := strconv.ParseInt(cleaned, 10, 64); err == nil {
				t.kind = "number"
			}
			return t, true
		}
	}
	return term{}, false
}

func (b *builder) swiftDeclaredRows(u *unit, n *node) (DeclaredRows, bool) {
	for _, attr := range swiftAttributes(n) {
		_, e, ok := b.swiftImports.resolveAttribute(b.source, attr)
		if !ok || e.Registration != "test" {
			continue
		}
		// Look for `arguments:` label inside the @Test(...) attribute children.
		kids := children(attr)
		argIdx := -1
		for i, c := range kids {
			if kind(c) == "simple_identifier" && b.text(c) == "arguments" {
				argIdx = i
				break
			}
		}
		if argIdx < 0 {
			continue
		}
		// Collect argument expressions following `arguments:`.
		var argNodes []*node
		for _, c := range kids[argIdx+1:] {
			// Stop if another labeled parameter starts (simple_identifier followed by colon).
			if kind(c) == "simple_identifier" {
				break
			}
			argNodes = append(argNodes, c)
		}
		if len(argNodes) != 1 {
			// Multiple argument collections (Cartesian product) or missing value -> unknown.
			return DeclaredRows{Unknown: true}, true
		}
		arr := argNodes[0]
		if kind(arr) != "array_literal" {
			return DeclaredRows{Unknown: true}, true
		}
		elems := children(arr)
		if len(elems) == 0 || len(elems) > maxDeclaredRows {
			return DeclaredRows{Unknown: true}, true
		}
		rows := make([][]term, 0, len(elems))
		for _, elem := range elems {
			if kind(elem) == "tuple_expression" {
				parts := children(elem)
				if len(u.params) > 0 && len(parts) != len(u.params) {
					return DeclaredRows{Unknown: true}, true
				}
				row := make([]term, 0, len(parts))
				for _, p := range parts {
					t, ok := b.swiftLiteralTerm(p)
					if !ok {
						return DeclaredRows{Unknown: true}, true
					}
					row = append(row, t)
				}
				rows = append(rows, row)
				continue
			}
			if len(u.params) > 1 {
				return DeclaredRows{Unknown: true}, true
			}
			t, ok := b.swiftLiteralTerm(elem)
			if !ok {
				return DeclaredRows{Unknown: true}, true
			}
			rows = append(rows, []term{t})
		}
		return DeclaredRows{Rows: rows}, true
	}
	return DeclaredRows{}, false
}

// swiftPostLowerTest enforces the stop boundary for throwing tests whose
// thrown error is the only signal (no explicit checks, failures, or skips).
func (b *builder) swiftPostLowerTest(u *unit, n *node, bodyEvents []event) []event {
	if u.skipped || !swiftHasThrows(n) {
		return bodyEvents
	}
	if swiftEventsHaveSignal(bodyEvents) {
		return bodyEvents
	}
	hasTryOrThrow := false
	traverse(field(n, "body"), func(c *node) bool {
		if kind(c) == "try_expression" || (kind(c) == "control_transfer_statement" && c.ChildCount() > 0 && b.text(c.Child(0)) == "throw") {
			hasTryOrThrow = true
			return false
		}
		return true
	})
	if hasTryOrThrow {
		bodyEvents = append(bodyEvents, event{
			op:   "unknown",
			at:   b.span(n),
			name: "throws test without explicit check",
		})
	}
	return bodyEvents
}

func swiftEventsHaveSignal(events []event) bool {
	for _, ev := range events {
		switch ev.op {
		case "check", "fail", "nonfatal", "skip":
			return true
		}
		if swiftEventsHaveSignal(ev.body) || swiftEventsHaveSignal(ev.other) || swiftEventsHaveSignal(ev.cleanup) {
			return true
		}
	}
	return false
}
