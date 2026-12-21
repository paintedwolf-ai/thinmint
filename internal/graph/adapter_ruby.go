package graph

import (
	"strings"

	ruby "github.com/tree-sitter/tree-sitter-ruby/bindings/go"
)

func rubyAdapter() *adapter {
	return &adapter{
		name:        "rb",
		displayName: "Ruby",
		extensions:  []string{"rb"},
		testFile: func(_, stem string) bool {
			if stem == "spec_helper" || stem == "test_helper" {
				return false
			}
			return strings.HasSuffix(stem, "_spec") ||
				strings.HasSuffix(stem, "_test") ||
				strings.HasPrefix(stem, "test_") ||
				strings.HasPrefix(stem, "spec_")
		},
		grammar:          ruby.Language,
		defaultFramework: "ruby-test",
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

		params: rubyMethodParams,

		function: func(s source, n *node) (string, *node, bool) {
			switch kind(n) {
			case "method", "singleton_method":
				body := field(n, "body")
				if body == nil {
					return "", nil, false
				}
				rawName := s.text(field(n, "name"))
				name := rubyQualifiedMethodName(s, n)
				isTest := kind(n) == "method" && strings.HasPrefix(rawName, "test_")
				return name, body, isTest
			case "call":
				name, body, _, ok := rubyIsExampleCall(s, n)
				if !ok {
					return "", nil, false
				}
				return name, body, true
			}
			return "", nil, false
		},

		imports: rubyRelativeImports,

		resolveDef: func(p *program, caller *unit, name string) *unit {
			if u := p.defs[caller.scope+"\x00"+name]; u != nil {
				return u
			}
			if idx := strings.LastIndex(caller.name, "::"); idx > 0 && !strings.Contains(name, "::") {
				if u := p.defs[caller.scope+"\x00"+caller.name[:idx]+"::"+name]; u != nil {
					return u
				}
			}
			if strings.HasPrefix(name, "self.") {
				if idx := strings.LastIndex(caller.name, "::"); idx > 0 {
					if u := p.defs[caller.scope+"\x00"+caller.name[:idx]+"::"+strings.TrimPrefix(name, "self.")]; u != nil {
						return u
					}
				}
			}
			var found *unit
			for _, ref := range p.files[caller.Path].imports {
				targetPath, ok := strings.CutSuffix(ref, "\x00*")
				if !ok {
					continue
				}
				if u := p.defs[targetPath+"\x00"+name]; u != nil {
					if found != nil && found != u {
						return nil
					}
					found = u
				}
			}
			return found
		},

		sizeOf: func(v *Value) *Value {
			if v.Kind == "call" && (strings.HasSuffix(v.Name, ".length") || strings.HasSuffix(v.Name, ".size") || strings.HasSuffix(v.Name, ".count")) && len(v.Args) == 0 && len(v.Deps) == 1 {
				return v.Deps[0]
			}
			return nil
		},

		messageOf: func(v, source *Value) bool {
			return v.Kind == "call" && (strings.HasSuffix(v.Name, ".message") || strings.HasSuffix(v.Name, ".to_s")) && len(v.Deps) == 1 && v.Deps[0] == source
		},
		adapterFlags: adapterFlags{
			skipDirectCall:   true,
			receiverMethods:  true,
			bareZeroArgCalls: true,
		},
		moduleHooks: moduleHooks{

			frameworkLabels: rubyFrameworkLabels,

			initBuilder: func(b *builder, root *node) {
				b.rubyImports = b.buildRubyImports(root)
				if b.tests {
					b.rubyBuildIndexes(root)
				}
			},

			prepareTest: func(b *builder, u *unit, n, body *node, setup *[]event) {
				b.rubyPrepareTest(u, n, body, setup)
			},

			declaredRows: func(b *builder, u *unit, n, _ *node) (DeclaredRows, bool) {
				return b.rubyDeclaredRows(u, n)
			},

			setupScope: func(b *builder, u *unit, n, _ *node) SetupScope {
				return b.rubySetupScope(u, n)
			},

			enterScope: func(b *builder, body *node) {
				b.localShadow = b.shadow
				if b.rubyImports == nil || len(b.rubyImports.methodMissingClasses) == 0 || body == nil {
					b.rubyDynamicReceivers = nil
					return
				}
				dyn := map[string]bool{}
				traverse(body, func(c *node) bool {
					if kind(c) == "assignment" {
						lhs, rhs := field(c, "left"), field(c, "right")
						if kind(lhs) == "identifier" && kind(rhs) == "call" && b.text(field(rhs, "method")) == "new" {
							if cls := b.text(field(rhs, "receiver")); b.rubyImports.methodMissingClasses[cls] {
								dyn[b.text(lhs)] = true
							}
						}
					}
					return true
				})
				b.rubyDynamicReceivers = dyn
			},

			leaveScope: func(b *builder, prev map[string]bool) {
				b.localShadow = prev
				b.rubyDynamicReceivers = nil
			},

			implicitReturn: func(_ *builder, n, body *node) *node {
				if kind(n) != "method" && kind(n) != "singleton_method" {
					return nil
				}
				stmts := children(body)
				if len(stmts) == 0 {
					return nil
				}
				last := stmts[len(stmts)-1]
				switch kind(last) {
				case "return", "assignment", "operator_assignment", "if", "unless", "for", "while", "until", "case":
					return nil
				}
				return last
			},
		},
		loweringHooks: loweringHooks{

			loopParts: func(_ *builder, n *node) (*node, *node) {
				if kind(n) == "for" {
					val := field(n, "value")
					if kind(val) == "in" && val.NamedChildCount() > 0 {
						val = val.NamedChild(0)
					}
					return field(n, "pattern"), val
				}
				return nil, nil
			},

			loopIteratesItems: func(_ source, n *node) bool {
				return kind(n) == "for"
			},

			isPatternLiteral: func(n *node) bool {
				return kind(n) == "regex"
			},

			catchClause: rubyCatchClause,
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				return b.rubyLowerCall(u, n, add)
			},
		},
	}
}
