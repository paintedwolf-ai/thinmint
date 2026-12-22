package graph

import (
	"path/filepath"
	"slices"
	"strings"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/graph/settlement"
	js "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

func jsAdapter() *adapter {
	return webAdapter("js", "JavaScript", []string{"js", "jsx", "mjs", "cjs"}, js.Language, false)
}

func tsAdapter() *adapter {
	return webAdapter("ts", "TypeScript", []string{"ts", "mts", "cts"}, typescript.LanguageTypescript, true)
}

func tsxAdapter() *adapter {
	return webAdapter("tsx", "TSX", []string{"tsx"}, typescript.LanguageTSX, true)
}

func webTestFile(path, stem string) bool {
	return strings.HasSuffix(stem, ".test") || strings.HasSuffix(stem, ".spec") || strings.HasSuffix(stem, "_test") || strings.HasPrefix(stem, "test-") || stem == "test" || strings.Contains("/"+path, "/__tests__/") || strings.Contains("/"+path, "/test/") || strings.Contains("/"+path, "/tests/")
}

func webAdapter(name, displayName string, extensions []string, grammar func() unsafe.Pointer, unwrapCast bool) *adapter {
	return &adapter{
		name:             name,
		displayName:      displayName,
		extensions:       extensions,
		testFile:         webTestFile,
		grammar:          grammar,
		defaultFramework: "js-test",
		params:           defaultParams,
		function: func(s source, n *node) (string, *node, bool) {
			name := s.text(field(n, "name"))
			body := field(n, "body")
			switch n.Kind() {
			case "function_declaration", "method_declaration", "method_definition":
				return name, body, false
			case "call_expression":
				target := field(n, "function")
				if kind(target) == "call_expression" {
					target = field(target, "function")
				}
				if target == nil || target.EndByte()-target.StartByte() > 128 {
					return "", nil, false
				}
				fn := s.text(target)
				if !jsTest.MatchString(fn) && (webBindingIndex{s}).role(target, 0) != "tape" {
					return "", nil, false
				}
				a := field(n, "arguments")
				if a == nil || a.NamedChildCount() < 2 {
					return "", nil, false
				}
				for i := uint(1); i < a.NamedChildCount(); i++ {
					cb := a.NamedChild(i)
					switch cb.Kind() {
					case "arrow_function", "function_expression":
						return trim(s.text(a.NamedChild(0))), field(cb, "body"), true
					}
				}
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
				if kind(stmt) != "import_statement" {
					continue
				}
				path := trim(s.text(field(stmt, "source")))
				if !strings.HasPrefix(path, ".") {
					continue
				}
				traverse(stmt, func(n *node) bool {
					if kind(n) == "namespace_import" && n.NamedChildCount() == 1 {
						add(s.text(n.NamedChild(0)), path, "*")
					}
					if kind(n) == "identifier" && kind(n.Parent()) == "import_clause" {
						add(s.text(n), path, "default")
					}
					if kind(n) == "import_specifier" {
						orig := s.text(field(n, "name"))
						local := s.text(field(n, "alias"))
						if local == "" {
							local = orig
						}
						add(local, path, orig)
					}
					return true
				})
			}
			return out
		},
		resolveDef: func(p *program, caller *unit, name string) *unit {
			key, imported := p.lookupImport(caller, name)
			if !imported {
				return p.defs[caller.scope+"\x00"+name]
			}
			return p.resolveImportedDef(key)
		},
		sizeOf: func(v *Value) *Value {
			if v.Kind == "member" && v.Name == "length" && len(v.Args) == 1 {
				return v.Args[0]
			}
			return nil
		},
		messageOf: func(v, source *Value) bool {
			return v.Kind == "member" && v.Name == "message" && len(v.Args) == 1 && v.Args[0] == source
		},
		adapterFlags: adapterFlags{
			unwrapCast: unwrapCast,
		},
		moduleHooks: moduleHooks{
			frameworkLabels: func(s source, root *node, add func(string)) {
				for _, stmt := range children(root) {
					if kind(stmt) == "import_statement" {
						add(s.fw.Label(s.lang, trim(s.text(field(stmt, "source")))))
					}
				}
				if s.bindings != nil && s.bindings.web != nil && s.bindings.web.tape {
					if _, bind, ok := s.fw.Role(s.lang, "tape"); ok {
						add(bind.Label)
					}
				}
			},
			indexModule: func(_ *Index, s source, root *node, m *module) {
				m.exports = s.jsExports(root)
				s.jsClasses(root, m)
			},
			initBuilder: func(b *builder, root *node) {
				if b.tests {
					(webBindingIndex{b.source}).index(root)
					b.webPromises = settlement.NewWebPromiseTracker(b.data, root)
				}
			},
			enrichUnit: func(b *builder, u *unit, n, body *node) {
				if u.test {
					u.captured = b.captures(n, b.params(body.Parent()))
				} else {
					u.projection = b.projectText(body, u.params)
					u.returnsArray = webReturnsArray(b.source, n)
				}
			},
			declaredRows: func(b *builder, _ *unit, n, _ *node) (DeclaredRows, bool) {
				if kind(n) != "call_expression" {
					return DeclaredRows{}, false
				}
				fn := field(n, "function")
				if kind(fn) != "call_expression" {
					return DeclaredRows{}, false
				}
				a := field(fn, "arguments")
				if a == nil || a.NamedChildCount() == 0 {
					return DeclaredRows{}, false
				}
				rows, ok := b.literalRows(a.NamedChild(0))
				return DeclaredRows{Rows: rows, Unknown: !ok}, true
			},
			titleUses: func(s source, u *unit, args *node) {
				s.webTitleUses(u, args)
			},
			postLowerTest: func(b *builder, u *unit, n *node, setup *[]event, bodyEvents []event) []event {
				if b.bindings != nil && b.bindings.web != nil {
					rendered := false
					for _, e := range bodyEvents {
						if e.op == "bind" && slices.Contains(e.names, renderedView) {
							if rendered {
								*setup = append(*setup, event{op: "unknown", name: "multiple renders", at: e.at})
								break
							}
							rendered = true
						}
					}
				}
				if (webBindingIndex{b.source}).role(field(n, "function"), 0) == "tape" {
					bodyEvents = tapeCompletion(bodyEvents, u.Span)
				}
				return bodyEvents
			},
			implicitReturn: func(_ *builder, n, body *node) *node {
				if kind(n) == "arrow_function" && kind(body) != "statement_block" {
					return body
				}
				return nil
			},
			prepareTest: func(b *builder, u *unit, n, body *node, setup *[]event) {
				if b.bindings != nil && b.bindings.web != nil && b.bindings.web.exhausted {
					*setup = append(*setup, event{op: "unknown", name: "binding analysis budget exceeded", at: u.Span})
				}
				if webEnclosingSuiteSkipped(b.source, n) {
					u.skipped = true
				}
				if strings.HasSuffix(b.path, ".test-d.ts") || strings.HasSuffix(b.path, ".test-d.tsx") ||
					strings.HasSuffix(b.path, ".spec-d.ts") || strings.HasSuffix(b.path, ".spec-d.tsx") ||
					(body != nil && strings.Contains(b.text(body), "@ts-expect-error")) {
					*setup = append(*setup, event{op: "check", name: "type", variant: "type_test", at: u.Span, expr: "typecheck"})
				}
				// JS/TS function declarations are hoisted to the enclosing function scope.
				for _, stmt := range children(body) {
					if kind(stmt) == "function_declaration" {
						if name := b.text(field(stmt, "name")); name != "" && (b.usedLocals == nil || b.usedLocals[name]) {
							*setup = append(*setup, event{op: "bind", declare: true, names: []string{name}, args: []term{{at: b.span(stmt), kind: "closure", raw: name}}})
						}
					}
				}
			},
		},
		loweringHooks: loweringHooks{
			capturedFailure: func(b *builder, n *node) (event, bool) {
				return b.webCapturedFailure(n)
			},
			enrichLoopInput: func(b *builder, n, _ *node, input *term) {
				if input.kind == "id" {
					input.name = b.enclosingBound(n, input.raw)
				}
			},
			loopIteratesItems: func(s source, n *node) bool {
				return s.text(field(n, "operator")) == "of"
			},
			mockAssignment: func(b *builder, left, _, fn *node, args []*node, at Span) (event, bool) {
				if kind(fn) != "member_expression" {
					return event{}, false
				}
				constructor := field(fn, "object")
				if kind(constructor) != "call_expression" || len(children(field(constructor, "arguments"))) != 0 {
					return event{}, false
				}
				switch b.text(field(constructor, "function")) {
				case "vi.fn", "jest.fn":
				default:
					return event{}, false
				}
				variant := b.text(field(fn, "property"))
				if variant != "mockReturnValue" && variant != "mockResolvedValue" {
					return event{}, false
				}
				return event{
					at:      at,
					op:      "mock",
					name:    b.text(left),
					variant: variant,
					declare: true,
					args:    b.terms(args, 0),
				}, true
			},
			mockCall: func(b *builder, n, fn *node) (event, bool) {
				if kind(fn) == "member_expression" && kind(field(fn, "object")) == "identifier" && (b.text(field(fn, "property")) == "mockReturnValue" || b.text(field(fn, "property")) == "mockResolvedValue") {
					return event{
						op:      "mock",
						variant: b.text(field(fn, "property")),
						name:    b.text(field(fn, "object")),
						args:    b.terms(children(field(n, "arguments")), 0),
					}, true
				}
				return event{}, false
			},
			isPatternLiteral: func(n *node) bool { return kind(n) == "regex" },
			pathIdent:        func(raw string) bool { return raw == "__dirname" },
			ternaryPath: func(s source, n *node, d int) (term, bool) {
				choices := s.terms([]*node{field(n, "consequence"), field(n, "alternative")}, d+1)
				if choices[0].kind == "path" && choices[1].kind == "path" {
					return term{
						raw:   s.text(n),
						at:    s.span(n),
						shape: s.shape(n),
						kind:  "path",
						name:  "alternatives",
						args:  choices,
					}, true
				}
				return term{}, false
			},
			normalizeMember: func(s source, n *node, t *term) {
				if (t.raw == "document.body" || t.raw == "document.documentElement") && !(webBindingIndex{s}).isBound(n, "document") {
					t.stdKind = StdDOM
				}
			},
			stdType: func(s source, n *node, raw string) StdKind {
				t := strings.TrimSpace(raw)
				if t == "" {
					return StdNone
				}
				if t == "string" {
					return StdText
				}
				if strings.HasSuffix(t, "[]") {
					return StdCollection
				}
				base := stripTypeGenerics(t)
				if strings.Contains(base, ".") {
					return StdNone
				}
				switch base {
				case "String":
					if !(webBindingIndex{s}).isBound(n, "String") {
						return StdText
					}
				case "Array", "ReadonlyArray",
					"Int8Array", "Uint8Array", "Uint8ClampedArray",
					"Int16Array", "Uint16Array", "Int32Array", "Uint32Array",
					"Float32Array", "Float64Array", "BigInt64Array", "BigUint64Array":
					if !(webBindingIndex{s}).isBound(n, base) {
						return StdCollection
					}
				}
				return StdNone
			},
			normalizeCall: func(s source, n, fn *node, t *term, d int) {
				s.javascriptRead(n, fn, t, d)
				t.iterSource, t.iterBound = s.jsMapSource(n)
				if t.receiver == "Object" && len(t.args) == 1 && (t.name == "Object.entries" || t.name == "Object.keys" || t.name == "Object.values") {
					t.typ = "array"
					t.iterKind = IteratorPreserving
					t.iterArgIndices = []int{0}
					if t.args[0].kind == "id" {
						t.args[0].name = s.enclosingBound(n, t.args[0].raw)
					}
				}
				if t.receiver == "Array" && t.name == "Array.from" && len(t.args) == 1 {
					t.typ = "array"
					t.iterKind = IteratorPreserving
					t.iterArgIndices = []int{0}
				}
				if !(webBindingIndex{s}).isBound(n, "document") {
					switch t.name {
					case "document.createElement", "document.createElementNS":
						t.stdKind = StdDOM
					case "document.querySelector", "document.getElementById", "document.body.querySelector", "document.documentElement.querySelector":
						t.stdKind = StdDOM
						if len(t.args) == 1 {
							t.lookupKind = LookupNullable
						}
					}
				}
				switch t.name {
				case "Array", "Array.from", "Array.of":
					if !(webBindingIndex{s}).isBound(n, "Array") {
						t.stdKind = StdCollection
					}
				case "Object.keys", "Object.values", "Object.entries":
					if !(webBindingIndex{s}).isBound(n, "Object") {
						t.stdKind = StdCollection
					}
				case "String":
					if !(webBindingIndex{s}).isBound(n, "String") {
						t.stdKind = StdText
					}
				}
				if kind(fn) == "member_expression" {
					obj := fn.NamedChild(0)
					method := s.text(fn.NamedChild(fn.NamedChildCount() - 1))
					if (method == "startsWith" || method == "endsWith") && len(t.args) == 1 {
						t.name = "." + method
						t.args = append([]term{s.term(obj, d+1)}, t.args...)
					}
				}
			},
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				if kind(n) != "call_expression" {
					return false
				}
				fn := field(n, "function")
				if kind(fn) != "member_expression" || b.text(field(fn, "property")) != "forEach" {
					return false
				}
				args := children(field(n, "arguments"))
				if len(args) != 1 {
					return false
				}
				cb := args[0]
				if kind(cb) != "arrow_function" && kind(cb) != "function_expression" {
					return false
				}
				// Async callbacks passed to Array.prototype.forEach are not awaited
				// and must not be modeled as synchronous element iteration.
				if isAsyncNode(b.source, cb) {
					return false
				}
				body := field(cb, "body")
				if body == nil {
					return false
				}
				itemName := ""
				if p := field(cb, "parameter"); p != nil && kind(p) == "identifier" {
					itemName = b.text(p)
				} else if params := b.params(cb); len(params) > 0 {
					itemName = params[0]
				}
				add(event{
					op:   "loop",
					expr: "foreach",
					at:   b.span(n),
					name: itemName,
					args: []term{b.term(field(fn, "object"), 0)},
					body: b.block(u, body, 0),
				})
				return true
			},
			textBoundary: func(v term, neg bool) (event, bool) {
				if len(v.args) != 2 {
					return event{}, false
				}
				var k string
				switch v.name {
				case ".startsWith":
					k = "prefix"
				case ".endsWith":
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
				if kind(x) == "unary_expression" && s.text(field(x, "operator")) == "typeof" && kind(y) == "string" {
					return typeCheck(s.term(field(x, "argument"), 0), s.term(y, 0), negative), true
				}
				return event{}, false
			},
			quantifier: func(s source, n, fn *node) (string, *node, *node) {
				if kind(fn) != "member_expression" {
					return "", nil, nil
				}
				mode := "all"
				switch s.text(field(fn, "property")) {
				case "every":
				case "some":
					mode = "any"
				default:
					return "", nil, nil
				}
				args := children(field(n, "arguments"))
				if len(args) != 1 || kind(args[0]) != "arrow_function" && kind(args[0]) != "function_expression" {
					return "", nil, nil
				}
				return mode, field(fn, "object"), args[0]
			},
			enrichQuantifierCollection: func(s source, n *node, col *term) {
				if col.kind == "id" {
					col.name = s.enclosingBound(n, col.raw)
				}
			},
			membershipProbe: func(s source, body *node, arg string) *probe {
				expr := singleBodyExpr(body)
				if kind(expr) != "call_expression" {
					return nil
				}
				fn := field(expr, "function")
				if s.text(field(fn, "property")) != "includes" {
					return nil
				}
				obj := field(fn, "object")
				args := children(field(expr, "arguments"))
				if len(args) != 1 {
					return nil
				}
				key := args[0]
				if kind(obj) != "identifier" || s.text(obj) == arg || kind(key) != "identifier" || s.text(key) != arg {
					return nil
				}
				return &probe{s.text(obj), s.span(expr)}
			},
			conditionalExpr: func(_ source, body *node) (*node, *node, *node, *node) {
				expr := singleReturnExpr(body, false)
				if kind(expr) != "ternary_expression" {
					return nil, nil, nil, nil
				}
				return field(expr, "condition"), field(expr, "consequence"), field(expr, "alternative"), expr
			},
		},
		valueSemanticsHooks: valueSemanticsHooks{
			onCallValue: func(f *frame, v *Value, x term) {
				f.jsIteration(v, x)
				if v.Origin.Target != "" || x.iterKind == IteratorNone {
					return
				}
				if x.receiver != "" && (slices.Contains(f.u.params, x.receiver) || f.vars[x.receiver] != nil) {
					v.IterKind = IteratorUnknown
					return
				}
				v.IterKind = x.iterKind
				for _, idx := range x.iterArgIndices {
					if idx >= 0 && idx < len(v.Args) {
						v.IterSources = append(v.IterSources, v.Args[idx])
					}
				}
			},
			classifyValue: func(f *frame, v *Value, x term) {
				if v.Kind != "call" {
					return
				}
				var method string
				for _, m := range []string{".querySelector", ".getElementById", ".closest", ".getAttribute"} {
					if strings.HasSuffix(v.Name, m) {
						method = m
						break
					}
				}
				if method == "" || len(v.Args) != 1 {
					return
				}
				if v.Origin != nil && v.Origin.Target != "" {
					v.LookupKind = LookupNone
					return
				}
				if v.LookupKind == LookupNullable {
					return
				}
				var recv *Value
				if x.receiver != "" && strings.HasPrefix(v.Name, x.receiver+".") {
					recv = f.vars[x.receiver]
				} else if len(v.Deps) == 2 {
					recv = v.Deps[1]
				}
				if recv == nil {
					v.LookupKind = LookupUnknown
					return
				}
				if recv.StdKind == StdDOM {
					if method == ".getElementById" {
						v.LookupKind = LookupNone
						return
					}
					v.LookupKind = LookupNullable
					return
				}
				v.LookupKind = LookupUnknown
			},
			validSizeReceiver: func(v, target *Value) bool {
				if target == nil || target.Unknown || v.Kind != "member" || v.Name != "length" {
					return false
				}
				return target.Kind == "text" ||
					target.Type == "text" || target.Type == "array" ||
					target.ShapeKind == SequenceLiteral ||
					target.StdKind == StdCollection || target.StdKind == StdText
			},
		},
	}
}

func webReturnsArray(s source, n *node) bool {
	ret := field(n, "return_type")
	if ret == nil || ret.NamedChildCount() != 1 {
		return false
	}
	typ := ret.NamedChild(0)
	if kind(typ) == "readonly_type" && typ.NamedChildCount() == 1 {
		typ = typ.NamedChild(0)
	}
	switch kind(typ) {
	case "array_type":
		return true
	case "generic_type":
		nameNode := field(typ, "name")
		if kind(nameNode) != "type_identifier" {
			return false
		}
		name := s.text(nameNode)
		if name != "Array" && name != "ReadonlyArray" {
			return false
		}
		return !webTypeShadowed(s, n, name)
	default:
		return false
	}
}

func webTestCallSkipped(fn string) bool {
	if fn == "" {
		return false
	}
	parts := strings.Split(fn, ".")
	if parts[0] == "xit" || parts[0] == "xtest" {
		return true
	}
	if parts[0] != "it" && parts[0] != "test" {
		return false
	}
	for _, p := range parts[1:] {
		if p == "skip" || p == "todo" || p == "fixme" {
			return true
		}
	}
	return false
}

func webEnclosingSuiteSkipped(s source, n *node) bool {
	if n == nil || s.bindings == nil || s.bindings.web == nil || s.bindings.web.exhausted {
		return false
	}
	wb := webBindingIndex{s}
	for p, steps := n.Parent(), 0; p != nil && steps < maxWebAncestorWalk; p, steps = p.Parent(), steps+1 {
		if kind(p) != "call_expression" {
			continue
		}
		callee := field(p, "function")
		if kind(callee) == "call_expression" {
			callee = field(callee, "function")
		}
		if callee == nil || callee.EndByte()-callee.StartByte() > 128 {
			continue
		}
		rootIdent := callee
		for depth := 0; kind(rootIdent) == "member_expression" && depth < 8; depth++ {
			rootIdent = field(rootIdent, "object")
		}
		if kind(rootIdent) != "identifier" {
			continue
		}
		parts := strings.Split(s.text(callee), ".")
		head := parts[0]
		isSkip := false
		switch head {
		case "xdescribe", "xcontext":
			isSkip = true
		case "describe", "suite", "context":
			for _, seg := range parts[1:] {
				if seg == "skip" || seg == "todo" || seg == "fixme" {
					isSkip = true
					break
				}
			}
		}
		if !isSkip {
			continue
		}
		// Shadowed local declaration blocks implicit global suite-skip semantics.
		if _, bind, ok := wb.lookup(rootIdent); ok && bind.role == "" {
			continue
		}
		return true
	}
	return false
}

func webTypeShadowed(s source, n *node, name string) bool {
	root := n
	for root.Parent() != nil {
		root = root.Parent()
	}
	shadowed := false
	traverse(root, func(cur *node) bool {
		if shadowed {
			return false
		}
		switch kind(cur) {
		case "type_alias_declaration", "interface_declaration", "class_declaration":
			if s.text(field(cur, "name")) == name {
				shadowed = true
				return false
			}
		case "import_specifier":
			alias := field(cur, "alias")
			if alias != nil && s.text(alias) == name {
				shadowed = true
				return false
			}
			if alias == nil && s.text(field(cur, "name")) == name {
				shadowed = true
				return false
			}
		}
		return true
	})
	return shadowed
}
