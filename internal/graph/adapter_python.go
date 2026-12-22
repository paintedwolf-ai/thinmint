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
		params:           defaultParams,
		function: func(s source, n *node) (string, *node, bool) {
			if n.Kind() == "function_definition" {
				name := s.text(field(n, "name"))
				if !strings.HasPrefix(name, "test") {
					return name, field(n, "body"), false
				}
				if cls := pythonEnclosingClass(n); cls != nil && !pythonIsCollectableTestClass(s, cls) {
					return name, field(n, "body"), false
				}
				return name, field(n, "body"), true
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
				applyMark := func(expr *node) {
					if expr == nil {
						return
					}
					item := expr
					if kind(item) == "call" {
						item = field(item, "function")
					}
					itemText := b.text(item)
					entry, ok := b.pythonDecoratorEntry(itemText)
					if !ok {
						return
					}
					if entry.Registration == "skip" {
						if pythonUnconditionalSkipMark(b.source, itemText, expr) {
							u.skipped = true
						}
					}
					if entry.Effect == fw.LenientMark && pythonUnconditionalLenientMark(b.source, expr) {
						u.lenientMark = true
					}
				}
				applyDecorators := func(target *node) {
					if target == nil || kind(target.Parent()) != "decorated_definition" {
						return
					}
					for _, dec := range children(target.Parent()) {
						if kind(dec) == "decorator" {
							applyMark(dec.NamedChild(0))
						}
					}
				}
				applyDecorators(n)
				for cls := pythonEnclosingClass(n); cls != nil; cls = pythonEnclosingClass(cls) {
					applyDecorators(cls)
					if b.pyClasses != nil {
						if info := b.pyClasses.byID[cls.Id()]; info != nil {
							for _, m := range info.marks {
								applyMark(m)
							}
						}
					}
				}
				if b.pyClasses != nil {
					for _, m := range b.pyClasses.moduleMarks {
						applyMark(m)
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
			catchClause:       pythonCatchClause,
			loopIteratesItems: func(source, *node) bool { return true },
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				if kind(n) != "call" || b.pyClasses == nil {
					return false
				}
				name := b.text(field(n, "function"))
				method, ok := strings.CutPrefix(name, "self.")
				if !ok || strings.Contains(method, ".") {
					return false
				}
				info := b.pyClasses.enclosing(u.Start)
				if info == nil {
					return false
				}
				if info.methods[method] || !info.mayInheritTestCase(b.text) {
					add(event{op: "eval", at: b.span(n), args: []term{b.term(n, 0)}})
					return true
				}
				return false
			},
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
				if (v.Name == "set" || v.Name == "frozenset" || v.Name == "sorted") && len(v.Args) == 1 {
					if (v.Origin == nil || v.Origin.Target == "") && (valueClassifier{f}).isShadowedIdent(v.Name) {
						v.Unknown = true
					}
				}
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
				if v.Kind == "expression" && v.Name == "*" && len(v.Args) == 2 {
					if c, ok := pythonRepeatCardinality(v.Args[0], v.Args[1]); ok {
						v.iterationBound = c
					}
					return
				}
				if v.Kind != "call" {
					return
				}
				if !v.MemberCall && (v.Origin == nil || v.Origin.Target == "") {
					vc := valueClassifier{f}
					switch v.Name {
					case "range":
						if vc.isShadowedIdent("range") {
							v.iterationBound = opaque
							return
						}
						if len(v.Args) == 1 {
							arg := v.Args[0]
							if sized := SizeOf(arg); sized != nil && (arg.Origin == nil || arg.Origin.Target == "") && !vc.isShadowedIdent("len") {
								v.iterationBound = iterations(sized)
							}
						}
						return
					case "dict":
						if !vc.isShadowedIdent("dict") {
							v.StdKind = StdMapping
						}
						return
					case "set", "frozenset":
						if vc.isShadowedIdent(v.Name) {
							v.NormalizerKind = NormalizerUnknown
						} else {
							v.StdKind = StdCollection
							v.NormalizerKind = NormalizerSet
						}
						return
					case "sorted":
						if vc.isShadowedIdent(v.Name) {
							v.NormalizerKind = NormalizerUnknown
						} else {
							v.StdKind = StdCollection
							v.NormalizerKind = NormalizerOrder
						}
						return
					}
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
				if len(v.Args) == 1 {
					arg := v.Args[0]
					if last, ok := integer(arg); ok {
						return sizeClass(last), true
					}
					if arg != nil && (arg.Kind == "call" || (arg.Kind == "id" && arg.Name != "captured")) {
						return dynamic, true
					}
					return opaque, true
				}
				first, okFirst := integer(v.Args[0])
				last, okLast := integer(v.Args[1])
				if !okFirst || !okLast {
					return opaque, true
				}
				return interval(first, last, false), true
			},
		},
	}
}

// pythonApproxNormalizer resolves bound pytest.approx calls and extracts
// their expected value and explicit tolerance keyword/positional arguments.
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
	var slots [4]*node
	var seen [4]bool
	posIdx := 0
	for _, a := range children(field(n, "arguments")) {
		var slot int
		var val *node
		switch kind(a) {
		case "list_splat", "dictionary_splat":
			t.approxKind = ApproxUnknown
			return true
		case "keyword_argument":
			switch s.text(field(a, "name")) {
			case "expected":
				slot = 0
			case "rel":
				slot = 1
			case "abs":
				slot = 2
			case "nan_ok":
				slot = 3
			default:
				t.approxKind = ApproxUnknown
				return true
			}
			val = field(a, "value")
		default:
			if posIdx >= len(slots) {
				t.approxKind = ApproxUnknown
				return true
			}
			slot = posIdx
			val = a
			posIdx++
		}
		if seen[slot] {
			t.approxKind = ApproxUnknown
			return true
		}
		seen[slot] = true
		slots[slot] = val
	}
	if !seen[0] || slots[0] == nil || (slots[3] != nil && kind(slots[3]) != "false") {
		// Leave t.args intact so unmodeled argument dependencies are preserved.
		t.approxKind = ApproxUnknown
		return true
	}
	relTerm := term{kind: "null", at: t.at}
	if slots[1] != nil && kind(slots[1]) != "none" {
		relTerm = s.term(slots[1], d+1)
	}
	absTerm := term{kind: "null", at: t.at}
	if slots[2] != nil && kind(slots[2]) != "none" {
		absTerm = s.term(slots[2], d+1)
	}
	t.approxKind = ApproxPytest
	t.args = []term{s.term(slots[0], d+1), relTerm, absTerm}
	return true
}

func pythonIsCollectableTestClass(s source, cls *node) bool {
	if cls == nil {
		return false
	}
	if strings.HasPrefix(s.text(field(cls, "name")), "Test") {
		return true
	}
	bases := children(field(cls, "superclasses"))
	for _, base := range bases {
		if pythonBaseIsStdlibTestCase(s, base) {
			return true
		}
	}
	return false
}

func pythonBaseIsStdlibTestCase(s source, base *node) bool {
	if base == nil || s.pyImports == nil {
		return false
	}
	isStdlibTarget := func(target string) bool {
		return target == "unittest.TestCase" ||
			target == "unittest.case.TestCase" ||
			target == "unittest.IsolatedAsyncioTestCase" ||
			target == "unittest.async_case.IsolatedAsyncioTestCase"
	}
	switch kind(base) {
	case "identifier":
		return isStdlibTarget(s.pyImports[s.text(base)])
	case "attribute":
		attr := s.text(field(base, "attribute"))
		obj := field(base, "object")
		if kind(obj) == "identifier" {
			mod := s.pyImports[s.text(obj)]
			if mod != "" && isStdlibTarget(mod+"."+attr) {
				return true
			}
		}
		if kind(obj) == "attribute" {
			innerAttr := s.text(field(obj, "attribute"))
			root := field(obj, "object")
			if kind(root) == "identifier" {
				mod := s.pyImports[s.text(root)]
				if mod != "" && isStdlibTarget(mod+"."+innerAttr+"."+attr) {
					return true
				}
			}
		}
	}
	return false
}

func pythonUnconditionalSkipMark(s source, itemText string, expr *node) bool {
	last := itemText
	if idx := strings.LastIndex(itemText, "."); idx >= 0 {
		last = itemText[idx+1:]
	}
	isSkipIf := last == "skipif" || last == "skipIf"
	isSkipUnless := last == "skipUnless"
	if !isSkipIf && !isSkipUnless {
		return true
	}
	if kind(expr) != "call" {
		return false
	}
	args := children(field(expr, "arguments"))
	var cond *node
	for _, a := range args {
		if kind(a) == "keyword_argument" {
			if s.text(field(a, "name")) == "condition" {
				cond = field(a, "value")
				break
			}
			continue
		}
		cond = a
		break
	}
	if cond == nil {
		return false
	}
	if isSkipIf {
		return kind(cond) == "true"
	}
	return kind(cond) == "false"
}
