package graph

import (
	"path/filepath"
	"strings"

	java "github.com/tree-sitter/tree-sitter-java/bindings/go"
)

func javaAdapter() *adapter {
	return &adapter{
		name:        "java",
		displayName: "Java",
		extensions:  []string{"java"},
		testFile: func(path, stem string) bool {
			slash := "/" + filepath.ToSlash(path)
			if strings.Contains(slash, "/test/") || strings.Contains(slash, "/androidTest/") {
				return true
			}
			return strings.HasSuffix(stem, "Test") || strings.HasSuffix(stem, "Tests") || strings.HasSuffix(stem, "IT")
		},
		grammar:          java.Language,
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
			p := field(n, "parameters")
			if p == nil {
				return nil
			}
			var args []string
			for _, c := range children(p) {
				switch kind(c) {
				case "formal_parameter", "spread_parameter":
					if name := field(c, "name"); name != nil {
						args = append(args, s.text(name))
					} else if c.NamedChildCount() > 0 {
						last := c.NamedChild(c.NamedChildCount() - 1)
						if kind(last) == "variable_declarator" {
							args = append(args, s.text(field(last, "name")))
						} else {
							args = append(args, s.text(last))
						}
					}
				}
			}
			return args
		},

		function: func(s source, n *node) (string, *node, bool) {
			if kind(n) != "method_declaration" {
				return "", nil, false
			}
			body := field(n, "body")
			if body == nil {
				return "", nil, false
			}
			name := javaQualifiedMethodName(s, n)
			return name, body, s.javaIsTestMethod(n)
		},

		imports: func(s source, root *node) map[string]string {
			out := map[string]string{}
			idx := s.buildJavaImports(root)
			for simple, fqn := range idx.types {
				if fqn != "" {
					out[simple] = strings.ReplaceAll(fqn, ".", "/") + ".java\x00*"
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
			if v.Kind == "member" && v.Name == "length" && len(v.Args) == 1 {
				return v.Args[0]
			}
			if v.Kind == "call" && (strings.HasSuffix(v.Name, ".size") || strings.HasSuffix(v.Name, ".length")) && len(v.Args) == 0 && len(v.Deps) == 1 {
				return v.Deps[0]
			}
			return nil
		},

		messageOf: func(v, source *Value) bool {
			return v.Kind == "call" && (strings.HasSuffix(v.Name, ".getMessage") || strings.HasSuffix(v.Name, ".toString")) && len(v.Deps) == 1 && v.Deps[0] == source
		},
		adapterFlags: adapterFlags{
			unwrapCast:      true,
			skipDirectCall:  true,
			receiverMethods: true,
		},
		moduleHooks: moduleHooks{

			indexModule: func(_ *Index, s source, root *node, m *module) {
				imp := s.buildJavaImports(root)
				m.pkg = imp.pkg
				m.typeImports = imp.types
			},

			frameworkLabels: javaFrameworkLabels,

			initBuilder: func(b *builder, root *node) {
				b.javaImports = b.buildJavaImports(root)
				if b.tests {
					b.javaClasses = b.javaClassSetupIndex(root)
				}
			},

			prepareTest: func(b *builder, u *unit, n, _ *node, _ *[]event) {
				b.javaPrepareTest(u, n)
			},

			declaredRows: func(b *builder, u *unit, n, _ *node) (DeclaredRows, bool) {
				return b.javaDeclaredRows(u, n)
			},

			setupScope: func(b *builder, u *unit, n, _ *node) SetupScope {
				return b.javaSetupScope(u, n)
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
				if kind(n) == "enhanced_for_statement" {
					return field(n, "name"), field(n, "value")
				}
				return nil, nil
			},

			loopIteratesItems: func(_ source, n *node) bool {
				return kind(n) == "enhanced_for_statement"
			},

			catchClause: javaCatchClause,
			lowerCall: func(b *builder, u *unit, n *node, add func(event)) bool {
				return b.javaLowerCall(u, n, add)
			},

			stdType: func(s source, _ *node, raw string) StdKind {
				return javaStandardType(s, raw)
			},

			normalizeCall: func(s source, n, _ *node, t *term, _ int) {
				obj := field(n, "object")
				if obj == nil {
					return
				}
				owner := s.text(obj)
				method := s.text(field(n, "name"))
				if owner == "" || method == "" || s.localShadow[owner] {
					return
				}
				pkg, simple, ok := javaResolveStdClass(s, owner)
				if !ok {
					return
				}
				if pkg == "java.util" {
					switch simple + "." + method {
					case "List.of", "List.copyOf", "Set.of", "Set.copyOf", "Map.of", "Map.copyOf",
						"Arrays.asList", "Collections.emptyList", "Collections.emptySet", "Collections.emptyMap",
						"Collections.singletonList", "Collections.singleton", "Collections.singletonMap":
						t.stdKind = StdCollection
					}
				} else if pkg == "java.lang" && simple == "String" {
					switch method {
					case "valueOf", "format", "join":
						t.stdKind = StdText
					}
				}
			},
		},
		valueSemanticsHooks: valueSemanticsHooks{
			validSizeReceiver: func(v, target *Value) bool {
				if target == nil || target.Unknown {
					return false
				}
				if v.Kind == "member" && v.Name == "length" {
					return target.Kind == "collection" || target.Type == "array" || target.ShapeKind == SequenceLiteral || target.StdKind == StdArray
				}
				if v.Kind == "call" && strings.HasSuffix(v.Name, ".length") {
					return target.Kind == "text" || target.Type == "text" || target.StdKind == StdText
				}
				if v.Kind == "call" && strings.HasSuffix(v.Name, ".size") {
					return target.StdKind == StdCollection
				}
				return false
			},
		},
	}
}

func javaLangTextType(simple string) bool {
	switch simple {
	case "String", "StringBuilder", "StringBuffer", "CharSequence":
		return true
	}
	return false
}

func javaUtilCollectionType(simple string) bool {
	switch simple {
	case "List", "ArrayList", "LinkedList",
		"Set", "HashSet", "LinkedHashSet", "TreeSet", "EnumSet",
		"Map", "HashMap", "LinkedHashMap", "TreeMap",
		"Collection", "Queue", "Deque", "ArrayDeque", "PriorityQueue", "Stack", "Vector":
		return true
	}
	return false
}

func javaResolveStdClass(s source, name string) (string, string, bool) {
	if name == "" {
		return "", "", false
	}
	if dot := strings.LastIndex(name, "."); dot > 0 {
		return name[:dot], name[dot+1:], true
	}
	if s.javaImports == nil || s.javaImports.localTypes[name] {
		return "", "", false
	}
	if fqn, ok := s.javaImports.types[name]; ok {
		if fqn == "" {
			return "", "", false
		}
		if dot := strings.LastIndex(fqn, "."); dot > 0 {
			return fqn[:dot], fqn[dot+1:], true
		}
		return "", "", false
	}
	if javaLangTextType(name) {
		return "java.lang", name, true
	}
	return "", "", false
}

func javaStandardType(s source, raw string) StdKind {
	t := strings.TrimSpace(raw)
	if t == "" {
		return StdNone
	}
	if strings.HasSuffix(t, "[]") {
		return StdArray
	}
	base := stripTypeGenerics(t)
	pkg, simple, ok := javaResolveStdClass(s, base)
	if !ok {
		return StdNone
	}
	if pkg == "java.lang" && javaLangTextType(simple) {
		return StdText
	}
	if pkg == "java.util" && javaUtilCollectionType(simple) {
		return StdCollection
	}
	if pkg == "java.util.concurrent" && (simple == "CopyOnWriteArrayList" || simple == "ConcurrentHashMap") {
		return StdCollection
	}
	return StdNone
}
