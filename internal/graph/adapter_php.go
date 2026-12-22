package graph

import (
	"path/filepath"
	"strings"

	php "github.com/tree-sitter/tree-sitter-php/bindings/go"
)

func phpAdapter() *adapter {
	return &adapter{
		name:        "php",
		displayName: "PHP",
		extensions:  []string{"php"},
		testFile: func(path, stem string) bool {
			slash := "/" + filepath.ToSlash(path)
			if strings.Contains(slash, "/tests/") {
				return true
			}
			return strings.HasSuffix(stem, "Test")
		},
		grammar:          php.LanguagePHP,
		defaultFramework: "phpunit",
		params: func(s source, n *node) []string {
			target := n
			if kind(n) == "function_call_expression" || kind(n) == "member_call_expression" {
				target = phpPestCallback(n)
			}
			if target == nil {
				return nil
			}
			p := field(target, "parameters")
			if p == nil {
				return nil
			}
			var args []string
			for _, c := range children(p) {
				switch kind(c) {
				case "simple_parameter", "variadic_parameter", "property_promotion_parameter":
					if name := field(c, "name"); name != nil {
						args = append(args, s.text(name))
					}
				}
			}
			return args
		},
		function: func(s source, n *node) (string, *node, bool) {
			switch kind(n) {
			case "method_declaration":
				body := field(n, "body")
				if body == nil {
					return "", nil, false
				}
				return phpQualifiedMethodName(s, n), body, s.phpIsTestMethod(n)
			case "function_definition":
				body := field(n, "body")
				if body == nil {
					return "", nil, false
				}
				return s.text(field(n, "name")), body, false
			case "function_call_expression", "member_call_expression":
				if title, body, _, ok := s.phpPestTestChain(n); ok {
					return title, body, true
				}
			}
			return "", nil, false
		},
		imports: func(s source, root *node) map[string]string {
			out := map[string]string{}
			idx := s.buildPHPImports(root)
			for simple, fqn := range idx.types {
				if fqn != "" {
					out[simple] = strings.ReplaceAll(fqn, `\`, "/") + ".php\x00*"
				}
			}
			return out
		},
		resolveDef: func(p *program, caller *unit, name string) *unit {
			if u := p.defs[caller.scope+"\x00"+name]; u != nil {
				return u
			}
			if cls, _, ok := strings.Cut(caller.name, "::"); ok {
				if strings.HasPrefix(name, "$this->") {
					if u := p.defs[caller.scope+"\x00"+cls+"::"+strings.TrimPrefix(name, "$this->")]; u != nil {
						return u
					}
				}
				if strings.HasPrefix(name, "self::") || strings.HasPrefix(name, "static::") {
					if _, method, ok := strings.Cut(name, "::"); ok {
						if u := p.defs[caller.scope+"\x00"+cls+"::"+method]; u != nil {
							return u
						}
					}
				}
			}
			return nil
		},
		sizeOf: func(v *Value) *Value {
			if v.Kind == "call" && (v.Name == "count" || v.Name == "sizeof" || v.Name == "strlen") && len(v.Args) == 1 {
				return v.Args[0]
			}
			return nil
		},
		messageOf: func(v, source *Value) bool {
			return v.Kind == "call" && (strings.HasSuffix(v.Name, "->getMessage") || strings.HasSuffix(v.Name, "->__toString")) && len(v.Deps) == 1 && v.Deps[0] == source
		},
		adapterFlags: adapterFlags{
			unwrapCast:         true,
			skipDirectCall:     true,
			functionScopedBind: true,
		},
		moduleHooks: moduleHooks{
			indexModule: func(_ *Index, s source, root *node, m *module) {
				imp := s.buildPHPImports(root)
				m.pkg = imp.ns
				m.typeImports = imp.types
				for fn, fqn := range imp.funcs {
					if m.typeImports == nil {
						m.typeImports = map[string]string{}
					}
					m.typeImports["func:"+fn] = fqn
				}
			},
			frameworkLabels: phpFrameworkLabels,
			initBuilder: func(b *builder, root *node) {
				b.phpImports = b.buildPHPImports(root)
				if b.tests {
					b.phpClasses = b.phpClassSetupIndex(root)
				}
			},
			prepareTest: func(b *builder, u *unit, n, _ *node, _ *[]event) {
				b.phpPrepareTest(u, n)
			},
			declaredRows: func(b *builder, u *unit, n, _ *node) (DeclaredRows, bool) {
				return b.phpDeclaredRows(u, n)
			},
			setupScope: func(b *builder, u *unit, n, _ *node) SetupScope {
				return b.phpSetupScope(u, n)
			},
			postLowerTest: func(b *builder, u *unit, n *node, setup *[]event, bodyEvents []event) []event {
				return (phpAssertionLowerer{b}).phpPostLowerTest(u, n, setup, bodyEvents)
			},
		},
		loweringHooks: loweringHooks{
			closureCapture: phpClosureCapture,
			loopParts: func(_ *builder, n *node) (*node, *node) {
				if kind(n) != "foreach_statement" {
					return nil, nil
				}
				body := field(n, "body")
				var parts []*node
				for _, c := range children(n) {
					if body != nil && c.Id() == body.Id() {
						continue
					}
					parts = append(parts, c)
				}
				if len(parts) < 2 {
					return nil, nil
				}
				iterable, target := parts[0], parts[1]
				if kind(target) == "pair" && target.NamedChildCount() >= 2 {
					target = target.NamedChild(1)
				}
				return target, iterable
			},
			loopIteratesItems: func(_ source, n *node) bool {
				return kind(n) == "foreach_statement"
			},
			catchClause: phpCatchClause,
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				return (phpAssertionLowerer{b}).phpLowerCall(u, n, add)
			},
		},
	}
}

// phpClosureCapture restricts outer variable captures according to PHP closure
// semantics: anonymous_function captures only bindings listed in its use clause
// (by-reference for &$var, by-value for $var where object-handle property
// writes still mutate the outer object), while arrow_function captures outer
// bindings by value only.
func phpClosureCapture(b *builder, fn *node, outer captureScope) captureScope {
	switch kind(fn) {
	case "function_definition", "method_declaration":
		// Named functions and methods never see the enclosing variables.
		return captureScope{restrictByRef: true, restrictByVal: true}
	case "anonymous_function":
		byRef := map[string]bool{}
		byVal := map[string]bool{}
		for _, ch := range children(fn) {
			if kind(ch) != "anonymous_function_use_clause" {
				continue
			}
			for _, uc := range children(ch) {
				switch kind(uc) {
				case "by_ref":
					for _, vc := range children(uc) {
						if kind(vc) == "variable_name" {
							if name := b.text(vc); name != "" {
								if outer.allowsDirect(name) {
									byRef[name] = true
								} else if outer.allowsMember(name) {
									byVal[name] = true
								}
							}
						}
					}
				case "variable_name":
					if name := b.text(uc); name != "" && outer.allowsMember(name) {
						byVal[name] = true
					}
				}
			}
		}
		return captureScope{
			restrictByRef: true,
			byRef:         byRef,
			restrictByVal: true,
			byVal:         byVal,
		}
	case "arrow_function":
		if !outer.restrictByRef || !outer.restrictByVal {
			return captureScope{restrictByRef: true, byRef: map[string]bool{}}
		}
		merged := map[string]bool{}
		for k := range outer.byRef {
			merged[k] = true
		}
		for k := range outer.byVal {
			merged[k] = true
		}
		return captureScope{
			restrictByRef: true,
			byRef:         map[string]bool{},
			restrictByVal: true,
			byVal:         merged,
		}
	}
	return outer
}
