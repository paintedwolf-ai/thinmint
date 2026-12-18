package graph

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	golang "github.com/tree-sitter/tree-sitter-go/bindings/go"
)

func goAdapter() *adapter {
	return &adapter{
		name:             "go",
		displayName:      "Go",
		extensions:       []string{"go"},
		testFile:         func(_, stem string) bool { return strings.HasSuffix(stem, "_test") },
		grammar:          golang.Language,
		defaultFramework: "testing",
		capabilities: map[string]CapabilityStatus{
			"declarations":       supportedCapability(),
			"checks":             supportedCapability(),
			"fatality":           supportedCapability(),
			"setup_scope":        supportedCapability(),
			"declared_rows":      supportedCapability(),
			"branches_and_loops": supportedCapability(),
			"value_flow":         supportedCapability(),
			"interactions":       unsupportedCapability("no built-in Go mock framework table"),
		},
		packageScoped:       true,
		localImportsOnly:    true,
		rangeSingleVarIsKey: true,
		hasAddressOf:        true,
		rawBacktickStrings:  true,
		skipDirectCall:      true,
		subtestInBlock:      true,
		numberCardinality:   true,
		receiverMethods:     true,
		expectedFailures:    true,
		settlement:          true,

		params: func(s source, n *node) []string {
			p := field(n, "parameters")
			if p == nil {
				return nil
			}
			var args []string
			for i := uint(0); i < p.NamedChildCount(); i++ {
				a := p.NamedChild(i)
				for j := uint(0); j+1 < a.NamedChildCount(); j++ {
					args = append(args, s.text(a.NamedChild(j)))
				}
			}
			return args
		},

		function: func(s source, n *node) (string, *node, bool) {
			name := s.text(field(n, "name"))
			body := field(n, "body")
			switch n.Kind() {
			case "function_declaration":
				if goTest.MatchString(name) {
					return name, body, true
				}
				if goExample.MatchString(name) && body != nil && goExampleOutput.MatchString(s.text(body)) {
					return name, body, true
				}
				return name, body, false
			case "method_declaration":
				return name, body, goTest.MatchString(name)
			case "call_expression":
				target := field(n, "function")
				if kind(target) == "call_expression" {
					target = field(target, "function")
				}
				if !subtest.MatchString(s.text(target)) {
					return "", nil, false
				}
				a := field(n, "arguments")
				if a == nil || a.NamedChildCount() < 2 {
					return "", nil, false
				}
				for i := uint(1); i < a.NamedChildCount(); i++ {
					cb := a.NamedChild(i)
					if cb.Kind() == "func_literal" {
						return trim(s.text(a.NamedChild(0))), field(cb, "body"), true
					}
				}
			}
			return "", nil, false
		},

		imports: func(s source, root *node) map[string]string {
			return s.goImports(root)
		},

		frameworkLabels: func(s source, root *node, add func(string)) {
			for _, stmt := range children(root) {
				if kind(stmt) != "import_declaration" {
					continue
				}
				traverse(stmt, func(n *node) bool {
					if kind(n) == "import_spec" {
						add(s.fw.Label(s.lang, trim(s.text(field(n, "path")))))
					}
					return true
				})
			}
		},

		indexModule: func(idx *Index, s source, root *node, m *module) {
			if idx.Compiler && len(m.imports) > 0 && !root.HasError() {
				m.qualifiers, m.bindingFailure = s.goQualifiers()
			}
			m.globals = s.goGlobals(root)
			m.pkg = s.goPackage(root)
			s.goMethods(root, m)
		},

		initBuilder: func(b *builder, root *node) {
			b.goPackages = b.goImports(root)
			for _, c := range children(root) {
				if kind(c) == "package_clause" {
					b.scope = filepath.Dir(b.path) + ":" + b.text(c)
					break
				}
			}
		},

		enrichUnit: func(b *builder, u *unit, n, body *node) {
			if u.loss == nil {
				u.goResults = b.goResults(n)
			}
			u.helper = !u.test && b.testingHelper(n)
			u.testingParam, u.testingParamIndex = b.goTestingParam(body.Parent())
			if ps := children(field(n, "parameters")); len(ps) > 0 && kind(ps[len(ps)-1]) == "variadic_parameter_declaration" {
				u.variadic = true
			}
		},

		prepareTest: func(b *builder, u *unit, _, body *node, setup *[]event) {
			if goExample.MatchString(u.name) && body != nil && goExampleOutput.MatchString(b.text(body)) {
				*setup = append(*setup, event{op: "check", name: "equal", variant: "example_output", at: u.Span, expr: "Output:"})
			}
		},

		tableLoop: func(b *builder, n *node, u *unit, setup []event) bool {
			return b.goTable(n, u, setup)
		},

		lowerIfGuard: func(b *builder, u *unit, init, cond, cons, alt *node, sub func(*node) []event, add func(event)) bool {
			if alt != nil {
				return false
			}
			stmts := children(cons)
			if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
				stmts = children(stmts[0])
			}
			if len(stmts) != 1 || kind(stmts[0]) != "expression_statement" {
				return false
			}
			fn := b.text(field(stmts[0].NamedChild(0), "function"))
			entry, ok := b.named(u, fn)
			if !ok || entry.Effect != fw.Failure {
				return false
			}
			if guard, ok := b.goTypeGuard(init, cond); ok {
				add(guard)
				return true
			}
			if init != nil {
				for _, ev := range sub(init) {
					add(ev)
				}
			}
			if check, ok := b.goComparison(cond); ok {
				add(check)
			} else {
				b.predicates(cond, true, add)
			}
			return true
		},

		lowerIfCond: func(b *builder, u *unit, cond *node, add func(event), other *[]event) {
			if kind(cond) != "call_expression" {
				return
			}
			// A Testify assertion used as a condition checks before it branches,
			// and its false branch has already failed the test.
			if check, ok := b.goImported(u, cond, b.text(field(cond, "function"))); ok && check.op == "check" {
				add(check)
				failure := event{op: "nonfatal", at: b.span(cond)}
				if check.fatal {
					failure.op = "fail"
				}
				*other = append([]event{failure}, *other...)
			}
		},

		loopParts: func(b *builder, n *node) (*node, *node) {
			if n.NamedChildCount() > 0 && kind(n.NamedChild(0)) == "range_clause" {
				r := n.NamedChild(0)
				return field(r, "left"), field(r, "right")
			}
			return field(n, "left"), field(n, "right")
		},

		loopIteratesItems: func(source, *node) bool { return true },

		importedCall: func(b *builder, u *unit, n *node, name string, _ Span) ([]event, bool) {
			if check, ok := b.goImported(u, n, name); ok {
				return []event{check}, true
			}
			return nil, false
		},

		sliceExpr: func(s source, n *node, d int) (term, bool) {
			return term{
				raw:   s.text(n),
				at:    s.span(n),
				shape: s.shape(n),
				kind:  "expression",
				name:  "slice",
				args:  []term{s.term(field(n, "operand"), d+1)},
			}, true
		},

		textBoundary: func(v term, neg bool) (event, bool) {
			if len(v.args) != 2 {
				return event{}, false
			}
			var k string
			switch v.name {
			case "strings.HasPrefix":
				k = "prefix"
			case "strings.HasSuffix":
				k = "suffix"
			default:
				return event{}, false
			}
			if neg {
				k = "not_" + k
			}
			return event{op: "check", name: k, args: v.args, expr: v.raw}, true
		},

		quantifier: func(s source, n, fn *node) (string, *node, *node) {
			if s.text(fn) != "slices.ContainsFunc" {
				return "", nil, nil
			}
			args := children(field(n, "arguments"))
			if len(args) != 2 || kind(args[1]) != "func_literal" {
				return "", nil, nil
			}
			return "any", args[0], args[1]
		},

		shadowedQuantifier: func(f *frame, _ string) bool {
			return f.vars["slices"] != nil
		},

		membershipProbe: func(s source, body *node, arg string) *probe {
			return s.goProbe(body, arg)
		},

		resolveDef: func(p *program, caller *unit, name string) *unit {
			return p.defs[caller.scope+"\x00"+name]
		},

		callTarget: func(f *frame, v *Value) *unit {
			alias, symbol, qualified := strings.Cut(v.Name, ".")
			if !qualified {
				return nil
			}
			if target := f.projectMethodTarget(v); target != nil {
				return target
			}
			m := f.p.files[f.u.Path]
			if m.bindingFailure != "" && m.imports[alias] != "" {
				f.test.callUnknown(m.bindingFailure, v.Span, nil, v.Deps)
				return nil
			}
			if m.qualifiers != nil && m.qualifiers[v.Start] != m.imports[alias] {
				return nil
			}
			return f.importedTarget(alias, symbol, m.qualifiers != nil)
		},

		isReversible: func(v *Value) bool {
			return v.Name == "string" && v.Args[0].Name == "[]byte"
		},

		onCallOp: func(f *frame, v *Value, o *Operation) {
			if alias, method, ok := strings.Cut(v.Name, "."); ok && method == "Contains" && f.p.files[f.u.Path].imports[alias] == "slices" && f.vars[alias] == nil && !slices.Contains(f.u.params, alias) {
				o.standardContains = true
			}
		},

		isTextView: func(f *frame, v *Value) bool {
			return v.Name == "string" && f.vars[v.Name] == nil && !slices.Contains(f.u.params, v.Name) && f.p.resolve(f.u, v.Name) == nil
		},

		validateCheck: func(f *frame, e event) (string, bool) {
			if len(e.names) == 1 && e.names[0] == "panic" && (f.p.resolve(f.u, "panic") != nil || f.p.globals[f.u.scope+"\x00panic"]) {
				return "shadowed panic", true
			}
			return "", false
		},

		collectionCardinality: func(v *Value) (cardinality, bool) {
			// A Go array can be nonempty without any initializer elements.
			if v.Name == "" {
				return 0, false
			}
			if n, err := strconv.ParseInt(v.Name, 0, 64); err == nil {
				return sizeClass(n), true
			}
			return opaque, true
		},

		callCardinality: func(v *Value) (cardinality, bool) {
			// A variadic expansion might supply no elements. Explicit append
			// arguments contribute one element each, even to an empty slice.
			if v.Name != "append" || len(v.Args) <= 1 {
				return 0, false
			}
			if v.Args[len(v.Args)-1].Unknown {
				return opaque, true
			}
			if len(v.Args) > 2 || iterations(v.Args[0]) != empty {
				return multiple, true
			}
			return once, true
		},

		sizeOf: func(v *Value) *Value {
			if v.Kind == "call" && v.Name == "len" && len(v.Args) == 1 {
				input := v.Args[0]
				if input.Kind == "call" && (input.Name == "[]rune" || input.Name == "[]byte") && len(input.Args) == 1 {
					return input.Args[0]
				}
				return input
			}
			return nil
		},

		messageOf: func(v, source *Value) bool {
			return v.Kind == "call" && strings.HasSuffix(v.Name, ".Error") && len(v.Args) == 0 && len(v.Deps) == 1 && v.Deps[0] == source
		},
	}
}
