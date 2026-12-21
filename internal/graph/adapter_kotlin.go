package graph

import (
	"path/filepath"
	"strings"

	kotlin "github.com/tree-sitter-grammars/tree-sitter-kotlin/bindings/go"
)

func kotlinAdapter() *adapter {
	return &adapter{
		name:        "kt",
		displayName: "Kotlin",
		extensions:  []string{"kt"},
		testFile: func(path, stem string) bool {
			slash := "/" + filepath.ToSlash(path)
			if strings.Contains(slash, "/test/") || strings.Contains(slash, "/androidTest/") {
				return true
			}
			return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "Spec")
		},
		grammar:          kotlin.Language,
		defaultFramework: "junit",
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

		params: func(s source, n *node) []string {
			for _, c := range children(n) {
				if kind(c) == "function_value_parameters" {
					var args []string
					for _, p := range children(c) {
						if kind(p) == "parameter" {
							for _, pc := range children(p) {
								if kind(pc) == "identifier" {
									args = append(args, kotlinUnwrapName(s.text(pc)))
									break
								}
							}
						}
					}
					return args
				}
			}
			return nil
		},

		function: func(s source, n *node) (string, *node, bool) {
			switch kind(n) {
			case "function_declaration":
				body := kotlinFuncBody(n)
				if body == nil {
					return "", nil, false
				}
				return kotlinQualifiedFuncName(s, n), body, s.kotlinIsTestFunc(n)
			case "call_expression":
				if s.kotlinSpecs != nil {
					if spec := s.kotlinSpecs.byCallID[n.Id()]; spec != nil {
						return spec.name, spec.body, true
					}
				}
			}
			return "", nil, false
		},

		imports: func(s source, root *node) map[string]string {
			out := map[string]string{}
			idx := s.buildKotlinImports(root)
			for localName, imp := range idx.imports {
				if imp.owner != "" {
					out[localName] = strings.ReplaceAll(imp.owner+"."+imp.member, ".", "/") + ".kt\x00*"
				}
			}
			return out
		},

		resolveDef: func(p *program, caller *unit, name string) *unit {
			if u := p.defs[caller.scope+"\x00"+name]; u != nil {
				return u
			}
			if dot := strings.LastIndex(caller.name, "."); dot > 0 && !strings.Contains(name, ".") {
				if u := p.defs[caller.scope+"\x00"+caller.name[:dot]+"."+name]; u != nil {
					return u
				}
			}
			if strings.HasPrefix(name, "this.") {
				if dot := strings.LastIndex(caller.name, "."); dot > 0 {
					if u := p.defs[caller.scope+"\x00"+caller.name[:dot]+"."+strings.TrimPrefix(name, "this.")]; u != nil {
						return u
					}
				}
			}
			return nil
		},

		sizeOf: func(v *Value) *Value {
			if v.Kind == "member" && (v.Name == "size" || v.Name == "length") && len(v.Args) == 1 {
				return v.Args[0]
			}
			if v.Kind == "call" && (strings.HasSuffix(v.Name, ".size") || strings.HasSuffix(v.Name, ".length") || strings.HasSuffix(v.Name, ".count")) && len(v.Args) == 0 && len(v.Deps) == 1 {
				return v.Deps[0]
			}
			return nil
		},

		messageOf: func(v, source *Value) bool {
			if v.Kind == "member" && v.Name == "message" && len(v.Args) == 1 && v.Args[0] == source {
				return true
			}
			return v.Kind == "call" && (strings.HasSuffix(v.Name, ".getMessage") || strings.HasSuffix(v.Name, ".toString")) && len(v.Deps) == 1 && v.Deps[0] == source
		},
		adapterFlags: adapterFlags{
			unwrapCast:      true,
			skipDirectCall:  true,
			receiverMethods: true,
		},
		moduleHooks: moduleHooks{

			indexModule: func(_ *Index, s source, root *node, m *module) {
				imp := s.buildKotlinImports(root)
				m.pkg = imp.pkg
				if len(imp.imports) > 0 {
					m.typeImports = make(map[string]string, len(imp.imports))
					for alias, ki := range imp.imports {
						if ki.owner != "" && ki.member != "" {
							m.typeImports[alias] = ki.owner + "." + ki.member
						}
					}
				}
			},

			frameworkLabels: kotlinFrameworkLabels,

			initBuilder: func(b *builder, root *node) {
				b.kotlinImports = b.buildKotlinImports(root)
				if b.tests {
					b.kotlinClasses, b.kotlinSpecs = b.kotlinClassSetupIndex(root)
				}
			},

			prepareTest: func(b *builder, u *unit, n, _ *node, _ *[]event) {
				b.kotlinPrepareTest(u, n)
			},

			declaredRows: func(b *builder, u *unit, n, _ *node) (DeclaredRows, bool) {
				return b.kotlinDeclaredRows(u, n)
			},

			setupScope: func(b *builder, u *unit, n, _ *node) SetupScope {
				return b.kotlinSetupScope(u, n)
			},

			enterScope: func(b *builder, _ *node) {
				b.localShadow = b.shadow
			},

			leaveScope: func(b *builder, prev map[string]bool) {
				b.localShadow = prev
			},
		},
		loweringHooks: loweringHooks{

			loopParts: func(_ *builder, n *node) (*node, *node) {
				if kind(n) == "for_statement" {
					ch := children(n)
					if len(ch) >= 2 {
						left := ch[0]
						if kind(left) == "variable_declaration" && left.NamedChildCount() > 0 {
							left = left.NamedChild(0)
						}
						return left, ch[1]
					}
				}
				return nil, nil
			},

			loopIteratesItems: func(_ source, n *node) bool {
				return kind(n) == "for_statement"
			},

			catchClause: kotlinCatchClause,
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				return b.kotlinLowerCall(u, n, add)
			},

			normalizeCall: func(s source, n, _ *node, t *term, d int) {
				if kind(n) != "call_expression" {
					return
				}
				callee, _, rawArgs, lambda := kotlinUnpackCall(n)
				if callee == nil {
					return
				}
				vals := make([]*node, 0, len(rawArgs)+1)
				for _, a := range rawArgs {
					vals = append(vals, kotlinArgValue(a))
				}
				if lambda != nil {
					vals = append(vals, lambda)
				}
				t.args = s.terms(vals, d+1)
				if kind(callee) == "navigation_expression" && callee.NamedChildCount() >= 2 {
					obj := callee.NamedChild(0)
					method := kotlinUnwrapName(s.text(callee.NamedChild(callee.NamedChildCount() - 1)))
					t.memberCall = true
					t.name = s.text(obj) + "." + method
					if kind(obj) == "identifier" || kind(obj) == "this_expression" {
						t.receiver = s.text(obj)
					}
					if method == "contains" {
						t.name = ".contains"
						t.args = append([]term{s.term(obj, d+1)}, t.args...)
					}
					return
				}
				t.name = kotlinUnwrapName(s.text(callee))
			},
		},
	}
}
