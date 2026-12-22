package graph

import (
	"slices"
	"strconv"
	"strings"
)

type cppClassInfo struct {
	node     *node
	name     string
	bases    []string
	fields   map[string]bool
	methods  map[string]bool
	setUp    []*node
	tearDown []*node
}

type cppClassIndex struct {
	byName         map[string]*cppClassInfo
	instantiations map[string][]*node // fixture name -> INSTANTIATE_TEST_SUITE_P call nodes
}

func cppNextCodeSibling(n *node) *node {
	if n == nil {
		return nil
	}
	for sib := n.NextNamedSibling(); sib != nil; sib = sib.NextNamedSibling() {
		if kind(sib) != "comment" {
			return sib
		}
	}
	return nil
}

// cppBlockRegistration checks the C++ grammar shape for block-bodied macro
// registrations such as TEST_CASE("name") { ... } and SECTION("a") { ... }:
// an expression_statement whose only named child is an error-free
// call_expression, whose only parse defect is a zero-width missing semicolon,
// and whose next code sibling is a compound_statement.
func cppBlockRegistration(stmt *node) (*node, *node, bool) {
	if kind(stmt) != "expression_statement" || stmt.NamedChildCount() != 1 {
		return nil, nil, false
	}
	call := stmt.NamedChild(0)
	if kind(call) != "call_expression" || call.HasError() {
		return nil, nil, false
	}
	sawMissingSemi := false
	for i := uint(0); i < stmt.ChildCount(); i++ {
		c := stmt.Child(i)
		if !isLoss(c) {
			continue
		}
		if c.IsMissing() && c.Kind() == ";" && c.StartByte() == c.EndByte() {
			sawMissingSemi = true
			continue
		}
		return nil, nil, false
	}
	if !sawMissingSemi {
		return nil, nil, false
	}
	body := cppNextCodeSibling(stmt)
	if kind(body) != "compound_statement" {
		return nil, nil, false
	}
	return call, body, true
}

// cppIgnoreLoss reports whether l is the benign zero-width missing semicolon
// of a C++ block-bodied registration statement. Every other error or missing
// node keeps its parse loss.
func cppIgnoreLoss(l *node) bool {
	if l == nil || !l.IsMissing() || l.Kind() != ";" || l.StartByte() != l.EndByte() {
		return false
	}
	_, _, ok := cppBlockRegistration(l.Parent())
	return ok
}

// cppSuiteLabel names a registered suite macro whose block n follows it.
func cppSuiteLabel(s source, n *node) string {
	if kind(n) != "compound_statement" || s.cppImports == nil {
		return ""
	}
	stmt := n.PrevNamedSibling()
	for kind(stmt) == "comment" {
		stmt = stmt.PrevNamedSibling()
	}
	call, _, ok := cppBlockRegistration(stmt)
	if !ok {
		return ""
	}
	if _, e, bound := s.cppImports.resolveName(s.text(field(call, "function"))); !bound || e.Registration != "suite" {
		return ""
	}
	return suiteLabel(s, children(field(call, "arguments")))
}

func cppDeclaratorIdent(n *node) *node {
	for n != nil {
		switch kind(n) {
		case "identifier", "field_identifier":
			return n
		case "pointer_declarator", "reference_declarator", "parenthesized_declarator", "array_declarator", "init_declarator":
			if d := field(n, "declarator"); d != nil {
				n = d
				continue
			}
			if n.NamedChildCount() > 0 {
				n = n.NamedChild(0)
				continue
			}
			return nil
		default:
			return nil
		}
	}
	return nil
}

func cppFunctionDeclName(s source, n *node) string {
	decl := field(n, "declarator")
	for decl != nil {
		switch kind(decl) {
		case "function_declarator":
			inner := field(decl, "declarator")
			switch kind(inner) {
			case "identifier", "field_identifier", "destructor_name", "operator_name":
				return s.text(inner)
			case "qualified_identifier":
				return s.text(inner)
			}
			return s.text(inner)
		case "pointer_declarator", "reference_declarator", "parenthesized_declarator":
			decl = field(decl, "declarator")
		default:
			return ""
		}
	}
	return ""
}

func cppFunctionDeclarator(n *node) *node {
	decl := field(n, "declarator")
	for decl != nil {
		switch kind(decl) {
		case "function_declarator":
			return decl
		case "pointer_declarator", "reference_declarator", "parenthesized_declarator":
			decl = field(decl, "declarator")
		default:
			return nil
		}
	}
	return nil
}

func cppMacroParams(s source, fnDecl *node) []string {
	params := field(fnDecl, "parameters")
	if params == nil {
		return nil
	}
	var out []string
	for _, p := range children(params) {
		if text := strings.TrimSpace(s.text(p)); text != "" {
			out = append(out, text)
		}
	}
	return out
}

func cppCleanBaseName(raw string) string {
	s := strings.TrimSpace(raw)
	if idx := strings.Index(s, "<"); idx >= 0 {
		s = s[:idx]
	}
	return strings.TrimSpace(s)
}

func cppIsKnownGTestBase(base string) bool {
	b := strings.TrimPrefix(strings.TrimSpace(base), "::")
	switch b {
	case "", "testing::Test", "Test", "testing::TestWithParam", "TestWithParam":
		return true
	}
	return false
}

func (b *builder) cppClassSetupIndex(root *node) *cppClassIndex {
	idx := &cppClassIndex{
		byName:         map[string]*cppClassInfo{},
		instantiations: map[string][]*node{},
	}
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "class_specifier", "struct_specifier":
			body := field(n, "body")
			if body == nil {
				return true
			}
			name := b.text(field(n, "name"))
			if name == "" {
				return true
			}
			info := &cppClassInfo{
				node:    n,
				name:    name,
				fields:  map[string]bool{},
				methods: map[string]bool{},
			}
			for _, c := range children(n) {
				if kind(c) == "base_class_clause" {
					for _, bc := range children(c) {
						if kind(bc) == "access_specifier" || kind(bc) == "virtual" {
							continue
						}
						if bn := cppCleanBaseName(b.text(bc)); bn != "" {
							info.bases = append(info.bases, bn)
						}
					}
				}
			}
			var suiteSetUp, testSetUp, testTearDown, suiteTearDown []*node
			for _, member := range children(body) {
				switch kind(member) {
				case "field_declaration":
					for _, c := range children(member) {
						if id := cppDeclaratorIdent(c); id != nil {
							info.fields[b.text(id)] = true
						}
					}
				case "function_definition":
					mn := cppFunctionDeclName(b.source, member)
					if mn != "" {
						info.methods[mn] = true
					}
					if field(member, "body") == nil {
						continue
					}
					switch mn {
					case "SetUpTestSuite", "SetUpTestCase":
						suiteSetUp = append(suiteSetUp, member)
					case "SetUp":
						testSetUp = append(testSetUp, member)
					case "TearDown":
						testTearDown = append(testTearDown, member)
					case "TearDownTestSuite", "TearDownTestCase":
						suiteTearDown = append(suiteTearDown, member)
					}
				}
			}
			info.setUp = append(suiteSetUp, testSetUp...)
			info.tearDown = append(testTearDown, suiteTearDown...)
			if _, dup := idx.byName[name]; dup {
				idx.byName[name] = nil
			} else {
				idx.byName[name] = info
			}
		case "call_expression":
			fn := field(n, "function")
			if kind(fn) != "identifier" || b.cppImports == nil {
				return true
			}
			if _, e, ok := b.cppImports.resolveName(b.text(fn)); ok && e.Registration == "rows" {
				args := children(field(n, "arguments"))
				if len(args) >= 3 {
					fixture := strings.TrimSpace(b.text(args[1]))
					if fixture != "" {
						idx.instantiations[fixture] = append(idx.instantiations[fixture], n)
					}
				}
			}
		}
		return true
	})
	return idx
}

func cppQualifiedName(s source, n *node, base string) string {
	var parts []string
	for p := n.Parent(); p != nil; p = p.Parent() {
		switch kind(p) {
		case "class_specifier", "struct_specifier":
			if cn := s.text(field(p, "name")); cn != "" {
				parts = append(parts, cn)
			}
		case "namespace_definition":
			if nn := s.text(field(p, "name")); nn != "" {
				parts = append(parts, nn)
			}
		}
	}
	if len(parts) == 0 {
		return base
	}
	slices.Reverse(parts)
	parts = append(parts, base)
	return strings.Join(parts, "::")
}

func cppFunction(s source, n *node) (string, *node, bool) {
	switch kind(n) {
	case "function_definition":
		body := field(n, "body")
		if body == nil {
			return "", nil, false
		}
		name := cppFunctionDeclName(s, n)
		if name == "" {
			return "", nil, false
		}
		if s.cppImports != nil {
			if _, e, ok := s.cppImports.resolveName(name); ok && e.Registration == "test" {
				if fd := cppFunctionDeclarator(n); fd != nil {
					if ps := cppMacroParams(s, fd); len(ps) >= 2 {
						return ps[0] + "." + ps[1], body, true
					} else if len(ps) == 1 {
						return ps[0], body, true
					}
				}
				return name, body, true
			}
		}
		return cppQualifiedName(s, n, name), body, false

	case "call_expression":
		if s.cppImports == nil {
			return "", nil, false
		}
		call, body, ok := cppBlockRegistration(n.Parent())
		if !ok || call.Id() != n.Id() {
			return "", nil, false
		}
		fn := field(n, "function")
		if kind(fn) != "identifier" {
			return "", nil, false
		}
		macro := s.text(fn)
		_, e, bound := s.cppImports.resolveName(macro)
		if !bound || e.Registration != "test" {
			return "", nil, false
		}
		args := children(field(n, "arguments"))
		if e.Variant == "fixture" && len(args) >= 2 {
			fix := strings.TrimSpace(s.text(args[0]))
			title := trim(s.text(args[1]))
			if fix != "" && title != "" {
				return fix + "." + title, body, true
			}
		}
		if len(args) >= 1 {
			title := trim(s.text(args[0]))
			if title != "" {
				return title, body, true
			}
		}
		return macro, body, true
	}
	return "", nil, false
}

func (b *builder) cppPrepareTest(u *unit, n *node) {
	switch kind(n) {
	case "function_definition":
		// GoogleTest disables tests whose suite or name starts with DISABLED_.
		if fd := cppFunctionDeclarator(n); fd != nil {
			for _, p := range cppMacroParams(b.source, fd) {
				if strings.HasPrefix(p, "DISABLED_") {
					u.skipped = true
					return
				}
			}
		}
	case "call_expression":
		args := children(field(n, "arguments"))
		for i, arg := range args {
			raw := b.text(arg)
			// Catch2 hides/skips tests with [.] or [.tag] or [!hide] tags.
			if i >= 1 && kind(arg) == "string_literal" {
				if strings.Contains(raw, "[.") || strings.Contains(raw, "[!hide]") {
					u.skipped = true
					return
				}
			}
			// doctest skips tests decorated with doctest::skip().
			if strings.Contains(raw, "doctest::skip") {
				u.skipped = true
				return
			}
		}
	}
}

func (b *builder) cppFixtureName(n *node) (string, bool) {
	if b.cppImports == nil {
		return "", false
	}
	switch kind(n) {
	case "function_definition":
		name := cppFunctionDeclName(b.source, n)
		_, e, ok := b.cppImports.resolveName(name)
		if !ok || e.Registration != "test" || (e.Variant != "fixture" && e.Variant != "parameterized") {
			return "", false
		}
		if fd := cppFunctionDeclarator(n); fd != nil {
			if ps := cppMacroParams(b.source, fd); len(ps) >= 1 {
				return ps[0], true
			}
		}
	case "call_expression":
		fn := field(n, "function")
		if kind(fn) != "identifier" {
			return "", false
		}
		_, e, ok := b.cppImports.resolveName(b.text(fn))
		if !ok || e.Registration != "test" || e.Variant != "fixture" {
			return "", false
		}
		args := children(field(n, "arguments"))
		if len(args) >= 1 {
			return strings.TrimSpace(b.text(args[0])), true
		}
	}
	return "", false
}

func (b *builder) cppSetupScope(_ *unit, n *node) SetupScope {
	fixName, hasFixture := b.cppFixtureName(n)
	if !hasFixture {
		b.classFields = nil
		return SetupScope{}
	}
	scope := SetupScope{Receiver: "this"}
	if b.cppClasses == nil {
		b.classFields = nil
		scope.Unknowns = append(scope.Unknowns, event{op: "unknown", at: b.span(n), name: "inherited setup"})
		return scope
	}
	info, exists := b.cppClasses.byName[fixName]
	if !exists || info == nil {
		b.classFields = nil
		scope.Unknowns = append(scope.Unknowns, event{op: "unknown", at: b.span(n), name: "inherited setup"})
		return scope
	}

	var chain []*cppClassInfo
	visited := map[uintptr]bool{}
	hasUntrackedBase := false
	var walk func(*cppClassInfo, int)
	walk = func(cur *cppClassInfo, depth int) {
		if cur == nil || depth > 16 || visited[cur.node.Id()] {
			if cur != nil {
				hasUntrackedBase = true
			}
			return
		}
		visited[cur.node.Id()] = true
		for _, base := range cur.bases {
			if cppIsKnownGTestBase(base) {
				continue
			}
			if local, ok := b.cppClasses.byName[base]; ok && local != nil {
				walk(local, depth+1)
				continue
			}
			hasUntrackedBase = true
		}
		chain = append(chain, cur)
	}
	walk(info, 0)

	fields := map[string]bool{}
	var allBefore []*node
	var allAfter []*node
	for _, c := range chain {
		for f := range c.fields {
			fields[f] = true
		}
		allBefore = append(allBefore, c.setUp...)
	}
	for i := len(chain) - 1; i >= 0; i-- {
		allAfter = append(allAfter, chain[i].tearDown...)
	}
	b.classFields = fields

	if hasUntrackedBase {
		scope.Unknowns = append(scope.Unknowns, event{op: "unknown", at: b.span(n), name: "inherited setup"})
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

func (s source) cppLiteralTerm(n *node) (term, bool) {
	if n == nil {
		return term{}, false
	}
	switch kind(n) {
	case "number_literal", "string_literal", "raw_string_literal", "char_literal", "true", "false", "null":
		return s.term(n, 0), true
	case "unary_expression":
		op := s.text(field(n, "operator"))
		if (op == "-" || op == "+") && n.NamedChildCount() == 1 {
			sub := n.NamedChild(0)
			if kind(sub) == "number_literal" {
				t := term{raw: s.text(n), at: s.span(n)}
				cleaned := strings.ReplaceAll(strings.TrimRight(t.raw, "uUlL"), "'", "")
				if _, err := strconv.ParseInt(cleaned, 10, 64); err == nil {
					t.kind = "number"
				}
				return t, true
			}
		}
	}
	return term{}, false
}

func (b *builder) cppDeclaredRows(_ *unit, n *node) (DeclaredRows, bool) {
	if kind(n) != "function_definition" || b.cppImports == nil {
		return DeclaredRows{}, false
	}
	name := cppFunctionDeclName(b.source, n)
	_, e, ok := b.cppImports.resolveName(name)
	if !ok || e.Registration != "test" || e.Variant != "parameterized" {
		return DeclaredRows{}, false
	}
	fd := cppFunctionDeclarator(n)
	if fd == nil {
		return DeclaredRows{Unknown: true}, true
	}
	ps := cppMacroParams(b.source, fd)
	if len(ps) < 1 || b.cppClasses == nil {
		return DeclaredRows{Unknown: true}, true
	}
	insts := b.cppClasses.instantiations[ps[0]]
	if len(insts) != 1 {
		return DeclaredRows{Unknown: true}, true
	}
	args := children(field(insts[0], "arguments"))
	if len(args) < 3 {
		return DeclaredRows{Unknown: true}, true
	}
	gen := args[2]
	if kind(gen) != "call_expression" {
		return DeclaredRows{Unknown: true}, true
	}
	genFn := strings.TrimPrefix(b.text(field(gen, "function")), "::")
	genFn = strings.TrimPrefix(genFn, "testing::")
	if genFn != "Values" {
		// Range, ValuesIn, Combine, Bool, and custom generators stay unresolved.
		return DeclaredRows{Unknown: true}, true
	}
	vals := children(field(gen, "arguments"))
	if len(vals) == 0 || len(vals) > maxDeclaredRows {
		return DeclaredRows{Unknown: true}, true
	}
	rows := make([][]term, 0, len(vals))
	for _, v := range vals {
		t, lit := b.cppLiteralTerm(v)
		if !lit {
			return DeclaredRows{Unknown: true}, true
		}
		rows = append(rows, []term{t})
	}
	return DeclaredRows{Params: []string{"GetParam"}, Rows: rows}, true
}
