package graph

import (
	"path/filepath"
	"strings"

	swift "github.com/alex-pinkus/tree-sitter-swift/bindings/go"
)

func swiftAdapter() *adapter {
	return &adapter{
		name:        "swift",
		displayName: "Swift",
		extensions:  []string{"swift"},
		testFile: func(path, stem string) bool {
			slash := "/" + filepath.ToSlash(path)
			if strings.Contains(slash, "/Tests/") {
				return true
			}
			return strings.HasSuffix(stem, "Tests")
		},
		grammar:          swift.Language,
		defaultFramework: "xctest",
		capabilities: map[string]CapabilityStatus{
			"declarations":       supportedCapability(),
			"checks":             supportedCapability(),
			"fatality":           supportedCapability(),
			"setup_scope":        supportedCapability(),
			"declared_rows":      supportedCapability(),
			"branches_and_loops": supportedCapability(),
			"value_flow":         supportedCapability(),
			"interactions":       unsupportedCapability("no built-in Swift mock framework table"),
		},

		params: func(s source, n *node) []string {
			return swiftFuncParams(s, n)
		},

		function: func(s source, n *node) (string, *node, bool) {
			if kind(n) != "function_declaration" {
				return "", nil, false
			}
			body := field(n, "body")
			if body == nil {
				return "", nil, false
			}
			name := swiftQualifiedName(s, n)
			return name, body, s.swiftIsTestMethod(n)
		},

		imports: func(s source, root *node) map[string]string {
			out := map[string]string{}
			idx := s.buildSwiftImports(root)
			for mod := range idx.modules {
				out[mod] = mod + "\x00*"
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
			if strings.HasPrefix(name, "self.") {
				if dot := strings.LastIndex(caller.name, "."); dot > 0 {
					if u := p.defs[caller.scope+"\x00"+caller.name[:dot]+"."+strings.TrimPrefix(name, "self.")]; u != nil {
						return u
					}
				}
			}
			return nil
		},

		sizeOf: func(v *Value) *Value {
			if v.Kind == "member" && v.Name == "count" && len(v.Args) == 1 {
				return v.Args[0]
			}
			return nil
		},

		messageOf: func(v, source *Value) bool {
			return v.Kind == "member" && (v.Name == "localizedDescription" || v.Name == "description") && len(v.Args) == 1 && v.Args[0] == source
		},
		adapterFlags: adapterFlags{
			unwrapCast:      true,
			skipDirectCall:  true,
			receiverMethods: true,
		},
		moduleHooks: moduleHooks{

			frameworkLabels: swiftFrameworkLabels,

			initBuilder: func(b *builder, root *node) {
				b.swiftImports = b.buildSwiftImports(root)
				if b.tests {
					b.swiftTypes = b.swiftTypeIndex(root)
				}
			},

			prepareTest: func(b *builder, u *unit, n, _ *node, _ *[]event) {
				b.swiftPrepareTest(u, n)
			},

			declaredRows: func(b *builder, u *unit, n, _ *node) (DeclaredRows, bool) {
				return b.swiftDeclaredRows(u, n)
			},

			setupScope: func(b *builder, u *unit, n, _ *node) SetupScope {
				return b.swiftSetupScope(u, n)
			},

			postLowerTest: func(b *builder, u *unit, n *node, _ *[]event, bodyEvents []event) []event {
				return b.swiftPostLowerTest(u, n, bodyEvents)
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
					item := field(n, "item")
					if kind(item) == "pattern" {
						if id := field(item, "bound_identifier"); id != nil {
							item = id
						}
					}
					return item, field(n, "collection")
				}
				return nil, nil
			},

			loopIteratesItems: func(_ source, n *node) bool {
				return kind(n) == "for_statement"
			},

			catchClause: swiftCatchClause,
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				return b.swiftLowerCall(u, n, add)
			},
		},
	}
}
