package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

type phpClassInfo struct {
	node       *node
	name       string
	superclass string
	abstract   bool
	traits     []string
	methods    map[string]bool
	beforeCls  []*node
	before     []*node
	after      []*node
	afterCls   []*node
}

type phpPestScope struct {
	beforeAll  []*node
	beforeEach []*node
	afterEach  []*node
	afterAll   []*node
}

type phpClassIndex struct {
	byID       map[uintptr]*phpClassInfo
	byName     map[string]*phpClassInfo
	pestScopes map[uintptr]*phpPestScope
}

func phpCallArgs(n *node) []*node {
	argsNode := field(n, "arguments")
	if argsNode == nil {
		for _, c := range children(n) {
			if kind(c) == "arguments" {
				argsNode = c
				break
			}
		}
	}
	if argsNode == nil {
		return nil
	}
	var out []*node
	for _, c := range children(argsNode) {
		if kind(c) == "argument" && c.NamedChildCount() > 0 {
			out = append(out, c.NamedChild(c.NamedChildCount()-1))
		} else {
			out = append(out, c)
		}
	}
	return out
}

func phpAttributes(n *node) []*node {
	if n == nil {
		return nil
	}
	attrList := field(n, "attributes")
	if attrList == nil {
		return nil
	}
	var out []*node
	for _, grp := range children(attrList) {
		if kind(grp) == "attribute_group" {
			for _, a := range children(grp) {
				if kind(a) == "attribute" {
					out = append(out, a)
				}
			}
		}
	}
	return out
}

func phpDocblock(s source, n *node) string {
	if n == nil {
		return ""
	}
	prev := n.PrevNamedSibling()
	if prev == nil || kind(prev) != "comment" {
		return ""
	}
	raw := s.text(prev)
	if !strings.HasPrefix(raw, "/**") {
		return ""
	}
	return raw
}

func phpDocblockHasTag(doc, tag string) bool {
	if doc == "" {
		return false
	}
	search := "@" + tag
	for i := 0; i < len(doc); {
		pos := strings.Index(doc[i:], search)
		if pos < 0 {
			return false
		}
		start := i + pos
		end := start + len(search)
		beforeOK := start == 0 || doc[start-1] == ' ' || doc[start-1] == '\t' || doc[start-1] == '\n' || doc[start-1] == '\r' || doc[start-1] == '*'
		afterOK := end == len(doc) || doc[end] == ' ' || doc[end] == '\t' || doc[end] == '\n' || doc[end] == '\r' || doc[end] == '*' || doc[end] == '/'
		if beforeOK && afterOK {
			return true
		}
		i = end
	}
	return false
}

func phpEnclosingClass(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "class_declaration" {
			return p
		}
	}
	return nil
}

func phpQualifiedMethodName(s source, n *node) string {
	name := s.text(field(n, "name"))
	if name == "" {
		return ""
	}
	if cls := phpEnclosingClass(n); cls != nil {
		if cn := s.text(field(cls, "name")); cn != "" {
			return cn + "::" + name
		}
	}
	return name
}

func phpMethodVisibility(s source, n *node) string {
	for _, c := range children(n) {
		if kind(c) == "visibility_modifier" {
			return strings.ToLower(s.text(c))
		}
	}
	return "public"
}

func (s source) isPHPUnitBaseName(super string) bool {
	if super == "" {
		return false
	}
	fqn, ok := s.phpImports.resolveType(super)
	if !ok {
		return false
	}
	return fqn == `PHPUnit\Framework\TestCase`
}

func (s source) phpIsTestCaseClass(cls *node) bool {
	if cls == nil || kind(cls) != "class_declaration" {
		return false
	}
	if s.phpClasses != nil {
		info := s.phpClasses.byID[cls.Id()]
		if info != nil {
			if info.abstract {
				return false
			}
			cur := info
			visited := map[uintptr]bool{}
			for depth := 0; depth < 16 && cur != nil; depth++ {
				if visited[cur.node.Id()] {
					break
				}
				visited[cur.node.Id()] = true
				if s.isPHPUnitBaseName(cur.superclass) {
					return true
				}
				if local, ok := s.phpClasses.byName[cur.superclass]; ok && local != nil {
					cur = local
					continue
				}
				if cur.superclass != "" {
					if strings.HasSuffix(cur.superclass, "TestCase") || strings.HasSuffix(info.name, "Test") || (s.phpImports != nil && s.phpImports.hasPHPUnit) {
						return true
					}
				}
				break
			}
			return false
		}
	}
	// Fallback before class index is built.
	for _, c := range children(cls) {
		if kind(c) == "abstract_modifier" {
			return false
		}
		if kind(c) == "base_clause" && c.NamedChildCount() > 0 {
			super := s.text(c.NamedChild(0))
			if s.isPHPUnitBaseName(super) || strings.HasSuffix(super, "TestCase") {
				return true
			}
		}
	}
	return false
}

func (s source) phpIsTestMethod(n *node) bool {
	if kind(n) != "method_declaration" || field(n, "body") == nil {
		return false
	}
	if phpMethodVisibility(s, n) != "public" {
		return false
	}
	cls := phpEnclosingClass(n)
	if cls == nil {
		return false
	}
	// Explicit #[Test] attribute from PHPUnit\Framework\Attributes registers a test method.
	for _, attr := range phpAttributes(n) {
		if _, e, ok := s.phpImports.resolveAttribute(s, attr); ok && e.Registration == "test" {
			return true
		}
	}
	if !s.phpIsTestCaseClass(cls) {
		return false
	}
	name := s.text(field(n, "name"))
	if strings.HasPrefix(name, "test") {
		return true
	}
	if phpDocblockHasTag(phpDocblock(s, n), "test") {
		return true
	}
	return false
}

// phpPestTestChain checks whether n is the outermost node of a Pest test()/it()
// call (possibly followed by chained modifiers like ->skip(), ->with(), ->throws()).
func (s source) phpPestTestChain(n *node) (title string, body *node, chain []*node, ok bool) {
	if n == nil || phpEnclosingClass(n) != nil {
		return "", nil, nil, false
	}
	// Only match at the outermost member_call_expression of a chain.
	if p := n.Parent(); kind(p) == "member_call_expression" && field(p, "object") == n {
		return "", nil, nil, false
	}
	cur := n
	for kind(cur) == "member_call_expression" {
		chain = append(chain, cur)
		cur = field(cur, "object")
	}
	if kind(cur) != "function_call_expression" {
		return "", nil, nil, false
	}
	fn := s.text(field(cur, "function"))
	if s.phpImports != nil && s.phpImports.localFuncs[fn] {
		return "", nil, nil, false
	}
	if s.fw.Export(s.lang, fw.Global, fn, fn) != "pest-test" {
		return "", nil, nil, false
	}
	args := phpCallArgs(cur)
	if len(args) < 2 {
		return "", nil, nil, false
	}
	cb := args[1]
	if kind(cb) != "anonymous_function" && kind(cb) != "arrow_function" {
		return "", nil, nil, false
	}
	b := field(cb, "body")
	if b == nil {
		return "", nil, nil, false
	}
	slices.Reverse(chain)
	return trim(s.text(args[0])), b, chain, true
}

// phpSuiteLabel names a Pest describe() group. Any other call taking the
// test as part of a callback leaves its container unresolved.
func phpSuiteLabel(s source, n *node) string {
	if kind(n) != "function_call_expression" {
		return ""
	}
	fn := s.text(field(n, "function"))
	if s.phpImports != nil && s.phpImports.localFuncs[fn] || s.fw.Export(s.lang, fw.Global, fn, fn) != "pest-suite" {
		return unresolvedContainer
	}
	return suiteLabel(s, phpCallArgs(n))
}

func phpPestCallback(n *node) *node {
	cur := n
	for kind(cur) == "member_call_expression" {
		cur = field(cur, "object")
	}
	if kind(cur) != "function_call_expression" {
		return nil
	}
	args := phpCallArgs(cur)
	if len(args) < 2 {
		return nil
	}
	cb := args[1]
	if kind(cb) == "anonymous_function" || kind(cb) == "arrow_function" {
		return cb
	}
	return nil
}

func phpEnclosingPestScope(n *node) *node {
	for p := n.Parent(); p != nil; p = p.Parent() {
		if kind(p) == "program" {
			return p
		}
		if kind(p) == "compound_statement" {
			if af := p.Parent(); kind(af) == "anonymous_function" {
				if arg := af.Parent(); kind(arg) == "argument" {
					if args := arg.Parent(); kind(args) == "arguments" {
						if call := args.Parent(); kind(call) == "function_call_expression" {
							return p
						}
					}
				}
			}
		}
	}
	return nil
}

func (b *builder) phpClassSetupIndex(root *node) *phpClassIndex {
	idx := &phpClassIndex{
		byID:       map[uintptr]*phpClassInfo{},
		byName:     map[string]*phpClassInfo{},
		pestScopes: map[uintptr]*phpPestScope{},
	}
	getScope := func(scopeNode *node) *phpPestScope {
		if scopeNode == nil {
			return nil
		}
		sc := idx.pestScopes[scopeNode.Id()]
		if sc == nil {
			sc = &phpPestScope{}
			idx.pestScopes[scopeNode.Id()] = sc
		}
		return sc
	}
	recordPestHook := func(callNode *node, hookName string, args []*node) {
		if len(args) == 0 {
			return
		}
		cb := args[0]
		if kind(cb) != "anonymous_function" && kind(cb) != "arrow_function" {
			return
		}
		sc := getScope(phpEnclosingPestScope(callNode))
		if sc == nil {
			return
		}
		switch hookName {
		case "beforeAll":
			sc.beforeAll = append(sc.beforeAll, cb)
		case "beforeEach":
			sc.beforeEach = append(sc.beforeEach, cb)
		case "afterEach":
			sc.afterEach = append(sc.afterEach, cb)
		case "afterAll":
			sc.afterAll = append(sc.afterAll, cb)
		}
	}

	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "class_declaration":
			info := &phpClassInfo{
				node:    n,
				name:    b.text(field(n, "name")),
				methods: map[string]bool{},
			}
			for _, c := range children(n) {
				switch kind(c) {
				case "abstract_modifier":
					info.abstract = true
				case "base_clause":
					if c.NamedChildCount() > 0 {
						info.superclass = b.text(c.NamedChild(0))
					}
				}
			}
			for _, member := range children(field(n, "body")) {
				switch kind(member) {
				case "use_declaration":
					for _, tc := range children(member) {
						if kind(tc) == "name" || kind(tc) == "qualified_name" {
							info.traits = append(info.traits, b.text(tc))
						}
					}
				case "method_declaration":
					mn := b.text(field(member, "name"))
					if mn != "" {
						info.methods[mn] = true
					}
					if field(member, "body") == nil {
						continue
					}
					switch mn {
					case "setUpBeforeClass":
						info.beforeCls = append(info.beforeCls, member)
						continue
					case "setUp":
						info.before = append(info.before, member)
						continue
					case "tearDown":
						info.after = append(info.after, member)
						continue
					case "tearDownAfterClass":
						info.afterCls = append(info.afterCls, member)
						continue
					}
					for _, attr := range phpAttributes(member) {
						_, e, ok := b.phpImports.resolveAttribute(b.source, attr)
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
		case "function_call_expression":
			fn := b.text(field(n, "function"))
			if b.phpImports != nil && b.phpImports.localFuncs[fn] {
				return true
			}
			role := b.fw.Export(b.lang, fw.Global, fn, fn)
			if role == "pest-before" || role == "pest-after" {
				recordPestHook(n, fn, phpCallArgs(n))
				return false
			}
		case "member_call_expression":
			// Handle pest()->beforeEach(fn) / uses()->beforeEach(fn)
			method := b.text(field(n, "name"))
			role := b.fw.Export(b.lang, fw.Global, method, method)
			if role == "pest-before" || role == "pest-after" {
				if obj := field(n, "object"); kind(obj) == "function_call_expression" {
					rootFn := b.text(field(obj, "function"))
					if rootFn == "pest" || rootFn == "uses" {
						recordPestHook(n, method, phpCallArgs(n))
						return false
					}
				}
			}
		}
		return true
	})
	return idx
}

func (b *builder) phpSetupScope(_ *unit, n *node) SetupScope {
	if b.phpClasses == nil {
		return SetupScope{}
	}
	// Pest test closure: collect beforeAll/beforeEach/afterEach/afterAll from enclosing scopes.
	if kind(n) == "function_call_expression" || kind(n) == "member_call_expression" {
		scope := SetupScope{Receiver: "$this"}
		var scopes []*phpPestScope
		for scNode := phpEnclosingPestScope(n); scNode != nil; scNode = phpEnclosingPestScope(scNode) {
			if sc := b.phpClasses.pestScopes[scNode.Id()]; sc != nil {
				scopes = append(scopes, sc)
			}
			if kind(scNode) == "program" {
				break
			}
		}
		slices.Reverse(scopes)
		for _, sc := range scopes {
			for _, cb := range sc.beforeAll {
				scope.Before = append(scope.Before, SetupHook{At: b.span(cb), Body: field(cb, "body"), Receiver: "$this"})
			}
			for _, cb := range sc.beforeEach {
				scope.Before = append(scope.Before, SetupHook{At: b.span(cb), Body: field(cb, "body"), Receiver: "$this"})
			}
		}
		for i := len(scopes) - 1; i >= 0; i-- {
			sc := scopes[i]
			for _, cb := range sc.afterEach {
				scope.After = append(scope.After, SetupHook{At: b.span(cb), Body: field(cb, "body"), Receiver: "$this"})
			}
			for _, cb := range sc.afterAll {
				scope.After = append(scope.After, SetupHook{At: b.span(cb), Body: field(cb, "body"), Receiver: "$this"})
			}
		}
		return scope
	}

	// PHPUnit method: collect setUpBeforeClass/setUp/tearDown/tearDownAfterClass along class chain.
	clsNode := phpEnclosingClass(n)
	if clsNode == nil {
		return SetupScope{}
	}
	info := b.phpClasses.byID[clsNode.Id()]
	if info == nil {
		return SetupScope{}
	}
	scope := SetupScope{Receiver: "$this"}
	var chain []*phpClassInfo
	visited := map[uintptr]bool{}
	hasUntrackedBase := false
	cur := info
	for depth := 0; depth < 16 && cur != nil; depth++ {
		if visited[cur.node.Id()] {
			hasUntrackedBase = true
			break
		}
		visited[cur.node.Id()] = true
		chain = append(chain, cur)
		if cur.superclass == "" || b.isPHPUnitBaseName(cur.superclass) {
			break
		}
		if local, ok := b.phpClasses.byName[cur.superclass]; ok && local != nil {
			cur = local
			continue
		}
		hasUntrackedBase = true
		break
	}
	slices.Reverse(chain)
	if hasUntrackedBase {
		scope.Unknowns = append(scope.Unknowns, event{
			op:   "unknown",
			at:   b.span(clsNode),
			name: "inherited setup",
		})
	}
	for _, c := range chain {
		for _, fn := range c.beforeCls {
			scope.Before = append(scope.Before, SetupHook{At: b.span(fn), Body: field(fn, "body"), Receiver: "$this"})
		}
		for _, fn := range c.before {
			scope.Before = append(scope.Before, SetupHook{At: b.span(fn), Body: field(fn, "body"), Receiver: "$this"})
		}
	}
	for i := len(chain) - 1; i >= 0; i-- {
		c := chain[i]
		for _, fn := range c.after {
			scope.After = append(scope.After, SetupHook{At: b.span(fn), Body: field(fn, "body"), Receiver: "$this"})
		}
		for _, fn := range c.afterCls {
			scope.After = append(scope.After, SetupHook{At: b.span(fn), Body: field(fn, "body"), Receiver: "$this"})
		}
	}
	return scope
}

func (b *builder) phpPrepareTest(u *unit, n *node) {
	if _, _, chain, ok := b.phpPestTestChain(n); ok {
		for _, step := range chain {
			switch b.text(field(step, "name")) {
			case "skip", "todo":
				u.skipped = true
				return
			}
		}
	}
}

func (s source) phpLiteralTerm(n *node) (term, bool) {
	if n == nil {
		return term{}, false
	}
	switch kind(n) {
	case "integer", "float", "string", "boolean", "null":
		return s.term(n, 0), true
	case "unary_op_expression":
		op := s.text(field(n, "operator"))
		arg := field(n, "argument")
		if (op == "-" || op == "+") && (kind(arg) == "integer" || kind(arg) == "float") {
			t := term{raw: s.text(n), at: s.span(n)}
			if _, err := strconv.ParseInt(strings.ReplaceAll(t.raw, "_", ""), 10, 64); err == nil {
				t.kind = "number"
			}
			return t, true
		}
	case "array_creation_expression":
		return s.term(n, 0), true
	}
	return term{}, false
}

func (b *builder) phpExtractLiteralRow(arr *node) ([]term, bool) {
	if kind(arr) != "array_creation_expression" {
		return nil, false
	}
	elems := children(arr)
	row := make([]term, 0, len(elems))
	for _, elem := range elems {
		val := elem
		if kind(elem) == "array_element_initializer" {
			if elem.NamedChildCount() == 0 {
				return nil, false
			}
			val = elem.NamedChild(elem.NamedChildCount() - 1)
		}
		t, ok := b.phpLiteralTerm(val)
		if !ok {
			return nil, false
		}
		row = append(row, t)
	}
	return row, true
}

func (b *builder) phpDeclaredRows(_ *unit, n *node) (DeclaredRows, bool) {
	// Pest ->with([...]) dataset chains.
	if _, _, chain, ok := b.phpPestTestChain(n); ok {
		for _, step := range chain {
			if b.text(field(step, "name")) != "with" {
				continue
			}
			args := phpCallArgs(step)
			if len(args) != 1 || kind(args[0]) != "array_creation_expression" {
				return DeclaredRows{Unknown: true}, true
			}
			items := children(args[0])
			if len(items) == 0 || len(items) > maxDeclaredRows {
				return DeclaredRows{Unknown: true}, true
			}
			rows := make([][]term, 0, len(items))
			for _, item := range items {
				val := item
				if kind(item) == "array_element_initializer" && item.NamedChildCount() > 0 {
					val = item.NamedChild(item.NamedChildCount() - 1)
				}
				if kind(val) == "array_creation_expression" {
					row, ok := b.phpExtractLiteralRow(val)
					if !ok {
						return DeclaredRows{Unknown: true}, true
					}
					rows = append(rows, row)
				} else {
					t, ok := b.phpLiteralTerm(val)
					if !ok {
						return DeclaredRows{Unknown: true}, true
					}
					rows = append(rows, []term{t})
				}
			}
			return DeclaredRows{Rows: rows}, true
		}
		return DeclaredRows{}, false
	}

	// PHPUnit #[TestWith([...])], #[DataProvider(...)], and @dataProvider docblocks.
	var (
		found   bool
		unknown bool
		rows    [][]term
	)
	for _, attr := range phpAttributes(n) {
		_, e, ok := b.phpImports.resolveAttribute(b.source, attr)
		if !ok || e.Registration != "rows" {
			continue
		}
		found = true
		if e.Variant != "values" {
			unknown = true
			continue
		}
		args := phpCallArgs(attr)
		if len(args) == 0 {
			unknown = true
			continue
		}
		row, ok := b.phpExtractLiteralRow(args[0])
		if !ok {
			unknown = true
			continue
		}
		rows = append(rows, row)
		if len(rows) > maxDeclaredRows {
			unknown = true
		}
	}
	if phpDocblockHasTag(phpDocblock(b.source, n), "dataProvider") {
		return DeclaredRows{Unknown: true}, true
	}
	if !found {
		return DeclaredRows{}, false
	}
	if unknown {
		return DeclaredRows{Unknown: true}, true
	}
	return DeclaredRows{Rows: rows}, true
}
