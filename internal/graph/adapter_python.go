package graph

import (
	"path/filepath"
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	py "github.com/tree-sitter/tree-sitter-python/bindings/go"
)

func pythonAdapter() *adapter {
	return &adapter{
		name:        "py",
		displayName: "Python",
		extensions:  []string{"py"},
		testFile: func(path, stem string) bool {
			return strings.HasPrefix(stem, "test_") || strings.HasSuffix(stem, "_test") || stem == "tests" || strings.Contains("/"+path, "/tests/")
		},
		grammar:          py.Language,
		defaultFramework: "python-test",
		capabilities: map[string]CapabilityStatus{
			"declarations":       supportedCapability(),
			"checks":             supportedCapability(),
			"fatality":           supportedCapability(),
			"setup_scope":        supportedCapability(),
			"declared_rows":      supportedCapability(),
			"branches_and_loops": supportedCapability(),
			"value_flow":         supportedCapability(),
			"interactions":       supportedCapability(),
		},

		params: defaultParams,

		function: func(s source, n *node) (string, *node, bool) {
			if n.Kind() == "function_definition" {
				name := s.text(field(n, "name"))
				return name, field(n, "body"), strings.HasPrefix(name, "test")
			}
			return "", nil, false
		},

		imports: func(s source, root *node) map[string]string {
			out := map[string]string{}
			add := func(local, path, name string) {
				if local == "" || name == "" || path == "" {
					return
				}
				key := filepath.ToSlash(filepath.Clean(filepath.Join(filepath.Dir(s.path), path))) + "\x00" + name
				if _, exists := out[local]; exists {
					key = ""
				}
				out[local] = key
			}
			for _, stmt := range children(root) {
				switch kind(stmt) {
				case "import_statement":
					for _, part := range children(stmt) {
						key, alias := s.text(part), s.text(part)
						if kind(part) == "aliased_import" {
							key = s.text(field(part, "name"))
							alias = s.text(field(part, "alias"))
						}
						if !strings.Contains(alias, ".") {
							add(alias, strings.ReplaceAll(key, ".", "/")+".py", "*")
						}
					}
				case "import_from_statement":
					moduleName := field(stmt, "module_name")
					if moduleName == nil {
						continue
					}
					base := s.text(moduleName)
					if strings.HasPrefix(base, "..") {
						continue
					}
					for _, x := range children(stmt) {
						if x.Id() == moduleName.Id() {
							continue
						}
						orig, local := s.text(x), s.text(x)
						if kind(x) == "aliased_import" {
							orig = s.text(field(x, "name"))
							local = s.text(field(x, "alias"))
						}
						add(local, strings.ReplaceAll(strings.TrimPrefix(base, "."), ".", "/")+".py", orig)
					}
				}
			}
			return out
		},

		resolveDef: func(p *program, caller *unit, name string) *unit {
			key, imported := p.lookupImport(caller, name)
			if !imported && strings.Contains(name, ".") {
				return p.pythonMethod(caller, name)
			}
			if !imported {
				return p.defs[caller.scope+"\x00"+name]
			}
			return p.resolveImportedDef(key)
		},

		sizeOf: func(v *Value) *Value {
			if v.Kind == "call" && v.Name == "len" && len(v.Args) == 1 {
				return v.Args[0]
			}
			return nil
		},

		messageOf: func(v, source *Value) bool {
			return v.Kind == "call" && v.Name == "str" && len(v.Args) == 1 && v.Args[0] == source
		},
		adapterFlags: adapterFlags{
			functionScopedBind: true,
			receiverMethods:    true,
			expectedFailures:   true,
			hasPathParent:      true,
		},
		moduleHooks: moduleHooks{

			frameworkLabels: func(s source, root *node, add func(string)) {
				for _, stmt := range children(root) {
					if kind(stmt) != "import_from_statement" && kind(stmt) != "import_statement" {
						continue
					}
					for _, n := range children(stmt) {
						if kind(stmt) == "import_from_statement" {
							mod := field(stmt, "module_name")
							if mod == nil || mod.Id() != n.Id() {
								continue
							}
						}
						if kind(n) == "aliased_import" {
							n = field(n, "name")
						}
						base, _, _ := strings.Cut(s.text(n), ".")
						add(s.fw.Label(s.lang, base))
					}
				}
			},

			indexModule: func(_ *Index, s source, root *node, m *module) {
				s.pythonClasses(root, m)
				m.globals = s.pythonCollections(root)
				m.pyImports = s.pythonImports(root)
			},

			initBuilder: func(b *builder, root *node) {
				b.pyImports = b.pythonImports(root)
				if b.tests {
					b.pyClasses = b.pythonClassSetupIndex(root)
				}
			},

			declHead: func(_ source, n *node) int {
				if kind(n.Parent()) == "decorated_definition" {
					return int(n.Parent().StartByte())
				}
				return int(n.StartByte())
			},

			prepareTest: func(b *builder, u *unit, n, _ *node, _ *[]event) {
				if kind(n.Parent()) != "decorated_definition" {
					return
				}
				for _, dec := range children(n.Parent()) {
					if kind(dec) != "decorator" {
						continue
					}
					item := dec.NamedChild(0)
					if kind(item) == "call" {
						item = field(item, "function")
					}
					entry, _ := b.pythonDecoratorEntry(b.text(item))
					if entry.Registration == "skip" {
						u.skipped = true
					}
					if entry.Effect == fw.LenientMark && !pythonHasStrictTrue(b.source, dec.NamedChild(0)) {
						u.lenientMark = true
					}
				}
			},

			declaredRows: func(b *builder, u *unit, n, _ *node) (DeclaredRows, bool) {
				return b.pythonDeclaredRows(u, n)
			},

			setupScope: func(b *builder, u *unit, n, _ *node) SetupScope {
				return b.pythonSetupScope(u, n)
			},

			enterScope: func(b *builder, body *node) {
				b.pyShadow = b.shadow
				for _, name := range []string{"type", "isinstance"} {
					if _, ok := b.pyImports[name]; ok {
						b.shadow[name] = true
					}
				}
				b.pythonLocals(body)
			},

			leaveScope: func(b *builder, prev map[string]bool) {
				b.pyShadow = prev
			},

			collectionDecl: func(_ source, stmt *node, add func(id, value *node, ok bool)) {
				if kind(stmt) != "expression_statement" || stmt.NamedChildCount() != 1 {
					return
				}
				assignment := stmt.NamedChild(0)
				if kind(assignment) == "assignment" {
					v := field(assignment, "right")
					add(field(assignment, "left"), v, slices.Contains([]string{"set", "list", "dictionary", "tuple"}, kind(v)))
				}
			},
		},
		loweringHooks: loweringHooks{

			catchClause: pythonCatchClause,

			loopIteratesItems: func(source, *node) bool { return true },

			importedCall: func(b *builder, u *unit, n *node, name string, at Span) ([]event, bool) {
				if b.inKnownSetupHook && b.pythonIsSuperHookCall(n) {
					return nil, true
				}
				if entry, ok := b.pythonImportEntry(name); ok {
					switch entry.Effect {
					case fw.Check:
						return []event{b.apply(entry, children(field(n, "arguments")))}, true
					case fw.Skip:
						u.skipped = true
						return []event{{op: "skip", at: at}}, true
					case fw.None:
						return nil, true
					}
				}
				return nil, false
			},

			mockAssignment: func(b *builder, left, _, fn *node, args []*node, at Span) (event, bool) {
				switch b.text(fn) {
				case "Mock", "MagicMock", "unittest.mock.Mock", "unittest.mock.MagicMock", "mock.Mock", "mock.MagicMock":
				default:
					return event{}, false
				}
				if kind(args[0]) != "keyword_argument" || b.text(field(args[0], "name")) != "return_value" {
					return event{}, false
				}
				return event{
					at:      at,
					op:      "mock",
					name:    b.text(left),
					declare: true,
					args:    []term{b.term(field(args[0], "value"), 0)},
				}, true
			},

			pathIdent: func(raw string) bool { return raw == "__file__" },

			isSliceSubscript: func(n *node) bool {
				return kind(n) == "subscript" && kind(field(n, "subscript")) == "slice"
			},

			binaryPath: func(s source, n *node, d int) (term, bool) {
				if s.text(field(n, "operator")) != "/" {
					return term{}, false
				}
				return term{
					raw:   s.text(n),
					at:    s.span(n),
					shape: s.shape(n),
					kind:  "path",
					name:  "join",
					args:  s.terms([]*node{field(n, "left"), field(n, "right")}, d+1),
				}, true
			},

			normalizeCall: func(s source, n, fn *node, t *term, d int) {
				if (pythonApproxNormalizer{s}).normalize(n, fn, t, d) {
					return
				}
				if kind(fn) == "identifier" {
					pythonClassifyIteratorCall(s, n, s.text(fn), t)
					return
				}
				if kind(fn) != "attribute" {
					return
				}
				obj := fn.NamedChild(0)
				method := s.text(fn.NamedChild(fn.NamedChildCount() - 1))
				if len(t.args) == 0 && (kind(obj) == "dictionary" || kind(obj) == "string") && (method == "items" || method == "keys" || method == "values" || method == "split") {
					t.name = "." + method
					t.args = []term{s.term(obj, d+1)}
				}
				if method == "resolve" && len(t.args) == 0 {
					t.kind, t.name = "path", "resolve"
					t.args = []term{s.term(obj, d+1)}
				}
				if (method == "encode" || method == "decode") && len(t.args) == 0 {
					t.name = "." + method
					t.args = []term{s.term(obj, d+1)}
				}
				if (method == "startswith" || method == "endswith") && len(t.args) == 1 {
					t.name = "." + method
					t.args = append([]term{s.term(obj, d+1)}, t.args...)
				}
				switch method {
				case "strip", "lower", "upper", "casefold", "trim", "to_lowercase", "to_uppercase", "unwrap", "expect":
					t.name = "." + method
					t.args = append([]term{s.term(obj, d+1)}, t.args...)
				}
			},

			predicateCall: func(s source, n *node, v term, neg bool) (event, bool) {
				if v.name == "isinstance" && !s.pyShadow[v.name] && len(v.args) == 2 && positional(children(field(n, "arguments"))) {
					return typeCheck(v.args[0], v.args[1], neg), true
				}
				switch v.name {
				case "re.search", "re.match", "re.fullmatch":
					if len(v.args) >= 2 {
						e := event{op: "check", name: "pattern", expr: s.text(n), args: []term{v.args[1], v.args[0]}}
						if neg {
							e.variant = "negated"
						}
						return e, true
					}
				}
				return event{}, false
			},

			textBoundary: func(v term, neg bool) (event, bool) {
				if len(v.args) != 2 {
					return event{}, false
				}
				var k string
				switch v.name {
				case ".startswith":
					k = "prefix"
				case ".endswith":
					k = "suffix"
				default:
					return event{}, false
				}
				if neg {
					k = "not_" + k
				}
				return event{op: "check", name: k, args: v.args, expr: v.raw}, true
			},

			projectedType: func(s source, x, y *node, negative bool) (event, bool) {
				fn := s.text(field(x, "function"))
				if fn != "type" || s.pyShadow[fn] {
					return event{}, false
				}
				if args := children(field(x, "arguments")); len(args) == 1 && positional(args) {
					return typeCheck(s.term(args[0], 0), s.term(y, 0), negative), true
				}
				return event{}, false
			},

			quantifier: func(s source, n, fn *node) (string, *node, *node) {
				name := s.text(fn)
				if name != "all" && name != "any" {
					return "", nil, nil
				}
				gen := field(n, "arguments")
				if kind(gen) == "argument_list" && gen.NamedChildCount() == 1 {
					gen = gen.NamedChild(0)
				}
				if kind(gen) != "generator_expression" && kind(gen) != "list_comprehension" {
					return "", nil, nil
				}
				parts := children(gen)
				if len(parts) != 2 || kind(parts[1]) != "for_in_clause" || kind(field(parts[1], "left")) != "identifier" {
					return "", nil, nil
				}
				return name, field(parts[1], "right"), parts[0]
			},

			shadowedQuantifier: func(f *frame, name string) bool {
				_, defined := f.p.defs[f.u.scope+"\x00"+name]
				_, imported := f.p.files[f.u.Path].imports[name]
				return defined || imported || f.vars[name] != nil
			},

			membershipProbe: func(s source, body *node, arg string) *probe {
				expr := singleBodyExpr(body)
				if kind(expr) != "comparison_operator" || expr.ChildCount() != 3 || s.text(expr.Child(1)) != "in" {
					return nil
				}
				obj, key := expr.Child(2), expr.Child(0)
				if kind(obj) != "identifier" || s.text(obj) == arg || kind(key) != "identifier" || s.text(key) != arg {
					return nil
				}
				return &probe{s.text(obj), s.span(expr)}
			},

			conditionalExpr: func(_ source, body *node) (*node, *node, *node, *node) {
				expr := singleReturnExpr(body, false)
				if kind(expr) != "conditional_expression" {
					return nil, nil, nil, nil
				}
				args := children(expr)
				if len(args) != 3 {
					return nil, nil, nil, nil
				}
				return args[1], args[0], args[2], expr
			},
		},
		valueSemanticsHooks: valueSemanticsHooks{

			isReversible: func(v *Value) bool {
				return v.Name == ".decode" && v.Args[0].Name == ".encode"
			},

			onCallValue: func(f *frame, v *Value, x term) {
				f.pythonIteration(v, x)
			},

			isBuiltinShadowed: func(f *frame, name string) bool {
				if slices.Contains(f.u.params, name) || f.vars[name] != nil {
					return true
				}
				if f.p.defs[f.u.scope+"\x00"+name] != nil {
					return true
				}
				if file, ok := f.p.files[f.u.Path]; ok {
					if target, bound := file.pyImports[name]; bound && target != "builtins."+name {
						return true
					}
				}
				return false
			},

			classifyValue: func(f *frame, v *Value, x term) {
				if v.Kind != "call" {
					return
				}
				if v.Name == "dict" && (v.Origin == nil || v.Origin.Target == "") && !(valueClassifier{f}).isShadowedIdent("dict") {
					v.StdKind = StdMapping
					return
				}
				if !strings.HasSuffix(v.Name, ".get") || len(v.Args) != 1 {
					return
				}
				if v.Name == "os.environ.get" && !slices.Contains(f.u.params, "os") && f.vars["os"] == nil {
					if v.Origin != nil && v.Origin.Target != "" && v.Origin.Target != "ambient:os.environ.get" {
						v.LookupKind = LookupNone
						return
					}
					if file, ok := f.p.files[f.u.Path]; ok && file.pyImports["os"] == "os" {
						v.LookupKind = LookupNullable
						return
					}
					v.LookupKind = LookupUnknown
					return
				}
				if v.Origin != nil && v.Origin.Target != "" {
					v.LookupKind = LookupNone
					return
				}
				var recv *Value
				if x.receiver != "" && v.Name == x.receiver+".get" {
					recv = f.vars[x.receiver]
				} else if len(v.Deps) == 2 {
					recv = v.Deps[1]
				}
				if recv == nil {
					v.LookupKind = LookupUnknown
					return
				}
				if recv.ShapeKind == MappingLiteral || recv.StdKind == StdMapping {
					v.LookupKind = LookupNullable
					return
				}
				v.LookupKind = LookupUnknown
			},

			callCardinality: func(v *Value) (cardinality, bool) {
				if v.Name != "range" {
					return 0, false
				}
				if len(v.Args) < 1 || len(v.Args) > 2 {
					return opaque, true
				}
				last, ok := integer(v.Args[len(v.Args)-1])
				if !ok {
					return dynamic, true
				}
				if len(v.Args) == 1 {
					return sizeClass(last), true
				}
				first, ok := integer(v.Args[0])
				if !ok {
					return dynamic, true
				}
				return interval(first, last, false), true
			},
		},
	}
}

// pythonApproxNormalizer recognizes and normalizes bound pytest.approx calls.
type pythonApproxNormalizer struct {
	s source
}

func (pa pythonApproxNormalizer) isBoundPytestApprox(fn *node) bool {
	s := pa.s
	if fn == nil || s.pyImports == nil {
		return false
	}
	switch kind(fn) {
	case "attribute":
		obj := fn.NamedChild(0)
		method := s.text(fn.NamedChild(fn.NamedChildCount() - 1))
		if kind(obj) != "identifier" || method != "approx" {
			return false
		}
		mod := s.text(obj)
		return !s.pyShadow[mod] && s.pyImports[mod] == "pytest"
	case "identifier":
		name := s.text(fn)
		return !s.pyShadow[name] && s.pyImports[name] == "pytest.approx"
	}
	return false
}

func (pa pythonApproxNormalizer) normalize(n, fn *node, t *term, d int) bool {
	s := pa.s
	if !pa.isBoundPytestApprox(fn) {
		return false
	}
	var expNode, relNode, absNode, nanOkNode *node
	var seenExp, seenRel, seenAbs, seenNanOk bool
	posIdx := 0
	invalid := false
	for _, a := range children(field(n, "arguments")) {
		switch kind(a) {
		case "list_splat", "dictionary_splat":
			invalid = true
		case "keyword_argument":
			k := s.text(field(a, "name"))
			val := field(a, "value")
			switch k {
			case "expected":
				if seenExp {
					invalid = true
				} else {
					seenExp = true
					expNode = val
				}
			case "rel":
				if seenRel {
					invalid = true
				} else {
					seenRel = true
					if kind(val) != "none" {
						relNode = val
					}
				}
			case "abs":
				if seenAbs {
					invalid = true
				} else {
					seenAbs = true
					if kind(val) != "none" {
						absNode = val
					}
				}
			case "nan_ok":
				if seenNanOk {
					invalid = true
				} else {
					seenNanOk = true
					nanOkNode = val
				}
			default:
				invalid = true
			}
		default:
			switch posIdx {
			case 0:
				if seenExp {
					invalid = true
				} else {
					seenExp = true
					expNode = a
				}
			case 1:
				if seenRel {
					invalid = true
				} else {
					seenRel = true
					if kind(a) != "none" {
						relNode = a
					}
				}
			case 2:
				if seenAbs {
					invalid = true
				} else {
					seenAbs = true
					if kind(a) != "none" {
						absNode = a
					}
				}
			case 3:
				if seenNanOk {
					invalid = true
				} else {
					seenNanOk = true
					nanOkNode = a
				}
			default:
				invalid = true
			}
			posIdx++
		}
	}
	if nanOkNode != nil && kind(nanOkNode) != "false" {
		invalid = true
	}
	if invalid || expNode == nil {
		// Leave t.args intact so unmodeled argument dependencies are preserved.
		t.approxKind = ApproxUnknown
		return true
	}
	relTerm := term{kind: "null", at: t.at}
	if relNode != nil {
		relTerm = s.term(relNode, d+1)
	}
	absTerm := term{kind: "null", at: t.at}
	if absNode != nil {
		absTerm = s.term(absNode, d+1)
	}
	t.approxKind = ApproxPytest
	t.args = []term{s.term(expNode, d+1), relTerm, absTerm}
	return true
}
