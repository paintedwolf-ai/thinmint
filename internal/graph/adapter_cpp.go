package graph

import (
	"path/filepath"
	"strings"

	cpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
)

func cppAdapter() *adapter {
	return &adapter{
		name:        "cpp",
		displayName: "C++",
		extensions:  []string{"cc", "cpp", "cxx", "h", "hpp", "hxx", "hh"},
		testFile: func(path, stem string) bool {
			switch strings.TrimPrefix(filepath.Ext(path), ".") {
			case "h", "hpp", "hxx", "hh":
				return false
			}
			slash := "/" + filepath.ToSlash(path)
			if strings.Contains(slash, "/test/") || strings.Contains(slash, "/tests/") {
				return true
			}
			return strings.HasSuffix(stem, "_test") || strings.HasSuffix(stem, ".test") || strings.HasPrefix(stem, "test_")
		},
		grammar:          cpp.Language,
		defaultFramework: "gtest",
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
			fd := cppFunctionDeclarator(n)
			if fd == nil {
				return nil
			}
			p := field(fd, "parameters")
			if p == nil {
				return nil
			}
			var args []string
			for _, c := range children(p) {
				if kind(c) == "parameter_declaration" {
					if id := cppDeclaratorIdent(field(c, "declarator")); id != nil {
						args = append(args, s.text(id))
					}
				}
			}
			return args
		},

		function: cppFunction,

		imports: cppImports,

		resolveDef: func(p *program, caller *unit, name string) *unit {
			if u := p.defs[caller.scope+"\x00"+name]; u != nil {
				return u
			}
			if idx := strings.LastIndex(caller.name, "::"); idx > 0 && !strings.Contains(name, "::") {
				if u := p.defs[caller.scope+"\x00"+caller.name[:idx]+"::"+name]; u != nil {
					return u
				}
			}
			if dot := strings.LastIndex(caller.name, "."); dot > 0 && !strings.Contains(name, "::") {
				if u := p.defs[caller.scope+"\x00"+caller.name[:dot]+"::"+name]; u != nil {
					return u
				}
			}
			if strings.HasPrefix(name, "this->") {
				if dot := strings.LastIndex(caller.name, "."); dot > 0 {
					if u := p.defs[caller.scope+"\x00"+caller.name[:dot]+"::"+strings.TrimPrefix(name, "this->")]; u != nil {
						return u
					}
				}
			}
			// Check included local header support files.
			for _, target := range p.files[caller.Path].imports {
				if strings.HasSuffix(target, "\x00*") {
					headerPath := strings.TrimSuffix(target, "\x00*")
					if u := p.defs[headerPath+"\x00"+name]; u != nil {
						return u
					}
				}
			}
			return nil
		},

		sizeOf: func(v *Value) *Value {
			if v.Kind == "call" && (strings.HasSuffix(v.Name, ".size") || strings.HasSuffix(v.Name, "->size") || strings.HasSuffix(v.Name, ".length") || strings.HasSuffix(v.Name, "->length")) && len(v.Args) == 0 && len(v.Deps) == 1 {
				return v.Deps[0]
			}
			return nil
		},

		messageOf: func(v, source *Value) bool {
			return v.Kind == "call" && (strings.HasSuffix(v.Name, ".what") || strings.HasSuffix(v.Name, "->what") || strings.HasSuffix(v.Name, ".c_str") || strings.HasSuffix(v.Name, ".str")) && len(v.Deps) == 1 && v.Deps[0] == source
		},
		adapterFlags: adapterFlags{
			hasAddressOf:    true,
			unwrapCast:      true,
			skipDirectCall:  true,
			receiverMethods: true,
		},
		moduleHooks: moduleHooks{

			frameworkLabels: cppFrameworkLabels,

			ignoreLoss: cppIgnoreLoss,

			initBuilder: func(b *builder, root *node) {
				b.cppImports = b.buildCppImports(root)
				if b.tests {
					b.cppClasses = b.cppClassSetupIndex(root)
				}
			},

			prepareTest: func(b *builder, u *unit, n, _ *node, _ *[]event) {
				b.cppPrepareTest(u, n)
			},

			declaredRows: func(b *builder, u *unit, n, _ *node) (DeclaredRows, bool) {
				return b.cppDeclaredRows(u, n)
			},

			setupScope: func(b *builder, u *unit, n, _ *node) SetupScope {
				return b.cppSetupScope(u, n)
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
				if kind(n) == "for_range_loop" {
					return cppDeclaratorIdent(field(n, "declarator")), field(n, "right")
				}
				return nil, nil
			},

			loopIteratesItems: func(_ source, n *node) bool {
				return kind(n) == "for_range_loop"
			},

			lowerBlock: func(b *builder, u *unit, n *node, depth int) ([]event, bool) {
				return b.cppLowerBlock(u, n, depth)
			},

			catchClause: cppCatchClause,
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				return b.cppLowerCall(u, n, add)
			},

			normalizeCall: func(_ source, _ *node, fn *node, t *term, _ int) {
				if kind(fn) == "identifier" && t.name == "GetParam" && len(t.args) == 0 {
					t.kind = "id"
					t.name = ""
					t.raw = "GetParam"
				}
			},
		},
	}
}
