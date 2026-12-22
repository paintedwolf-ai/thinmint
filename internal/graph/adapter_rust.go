package graph

import (
	"strconv"
	"strings"
	"unicode/utf8"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	rs "github.com/tree-sitter/tree-sitter-rust/bindings/go"
)

func rustAdapter() *adapter {
	return &adapter{
		name:             "rs",
		displayName:      "Rust",
		extensions:       []string{"rs"},
		testFile:         func(_, _ string) bool { return true },
		grammar:          rs.Language,
		defaultFramework: "rust-test",
		params: func(s source, n *node) []string {
			p := field(n, "parameters")
			if p == nil {
				return nil
			}
			var args []string
			for i := uint(0); i < p.NamedChildCount(); i++ {
				args = append(args, s.text(field(p.NamedChild(i), "pattern")))
			}
			return args
		},
		function: func(s source, n *node) (string, *node, bool) {
			if n.Kind() == "function_item" {
				return s.text(field(n, "name")), field(n, "body"), rustIsTest(s, n)
			}
			return "", nil, false
		},
		imports: func(source, *node) map[string]string {
			return map[string]string{}
		},
		resolveDef: func(p *program, caller *unit, name string) *unit {
			return p.defs[p.rustKey(caller, name)]
		},
		sizeOf: func(v *Value) *Value {
			if v.Kind == "call" && v.Name == ".len" && len(v.Args) == 1 {
				return v.Args[0]
			}
			if v.Kind == "call" && strings.HasSuffix(v.Name, ".len") && len(v.Args) == 0 && len(v.Deps) == 1 {
				return v.Deps[0]
			}
			return nil
		},
		messageOf: func(v, source *Value) bool {
			return v.Kind == "call" && strings.HasSuffix(v.Name, ".to_string") && len(v.Args) == 0 && len(v.Deps) == 1 && v.Deps[0] == source
		},
		adapterFlags: adapterFlags{
			inlineTests:  true,
			hasSharedRef: true,
		},
		moduleHooks: moduleHooks{
			indexModule: func(_ *Index, s source, root *node, m *module) {
				rustScopes(s, root, m)
				m.rustMacros = s.rustWrappers(root)
			},
			initBuilder: func(b *builder, root *node) {
				b.wrappers = b.rustWrappers(root)
			},
			enrichUnit: func(b *builder, u *unit, n, _ *node) {
				u.testOnly = rustInCfgTest(b.source, n)
			},
			declHead: func(_ source, n *node) int {
				head := int(n.StartByte())
				for p := n.PrevNamedSibling(); p != nil && kind(p) == "attribute_item"; p = p.PrevNamedSibling() {
					head = int(p.StartByte())
				}
				return head
			},
			prepareTest: func(b *builder, u *unit, n, _ *node, setup *[]event) {
				var ignored bool
				for p := n.PrevNamedSibling(); p != nil && kind(p) == "attribute_item"; p = p.PrevNamedSibling() {
					attr := p.NamedChild(0)
					if attr == nil {
						continue
					}
					nameNode := attr.NamedChild(0)
					if nameNode == nil {
						continue
					}
					attrName := b.text(nameNode)
					if attrName == "ignore" {
						ignored = true
						continue
					}
					// External framework attributes require an explicit table binding
					// (no arbitrary suffix stripping of qualified paths).
					if entry, bound := rustAttrBinding(b.fw, attrName); bound && entry.Effect == fw.Check && entry.Variant == "property_verdict" && field(n, "return_type") != nil {
						*setup = append(*setup, event{op: "check", name: entry.Kind, variant: entry.Variant, at: u.Span, expr: attrName})
					}
				}
				u.skipped = ignored
			},
			postLowerTest: func(b *builder, u *unit, n *node, _ *[]event, bodyEvents []event) []event {
				var shouldPanic bool
				variant := ""
				for p := n.PrevNamedSibling(); p != nil && kind(p) == "attribute_item"; p = p.PrevNamedSibling() {
					attr := p.NamedChild(0)
					if attr == nil {
						continue
					}
					nameNode := attr.NamedChild(0)
					if nameNode == nil || b.text(nameNode) != "should_panic" {
						continue
					}
					shouldPanic = true
					variant = rustShouldPanicVariant(b, attr)
				}
				if !shouldPanic {
					return bodyEvents
				}
				check := event{
					op:      "check",
					name:    "throws",
					variant: variant,
					at:      u.Span,
					expr:    "should_panic",
				}
				regionBody := append([]event{check}, bodyEvents...)
				return []event{{op: "region", expr: "expected_failure", variant: "attribute", at: u.Span, body: regionBody}}
			},
			implicitReturn: func(_ *builder, _, body *node) *node {
				if body.NamedChildCount() > 0 {
					return body.NamedChild(body.NamedChildCount() - 1)
				}
				return nil
			},
		},
		loweringHooks: loweringHooks{
			loopParts: func(_ *builder, n *node) (*node, *node) {
				return field(n, "pattern"), field(n, "value")
			},
			loopIteratesItems: func(source, *node) bool { return true },
			lowerCall: func(b *builder, _ *unit, n *node, add func(event)) bool {
				if kind(n) != "call_expression" {
					return false
				}
				fn := field(n, "function")
				if kind(fn) != "field_expression" {
					return false
				}
				method := b.text(field(fn, "field"))
				args := children(field(n, "arguments"))
				if (method == "expect_err" && len(args) == 1) || (method == "unwrap_err" && len(args) == 0) {
					add(event{
						op:      "check",
						name:    "variant",
						variant: "Err",
						at:      b.span(n),
						expr:    b.text(n),
						args:    []term{b.term(field(fn, "value"), 0)},
					})
					return true
				}
				if (method == "expect" && len(args) == 1) || (method == "unwrap_or_else" && len(args) == 1 && rustUnconditionalPanicClosure(b.data, args[0])) {
					add(event{
						op:      "check",
						name:    "present",
						variant: "unwrap",
						at:      b.span(n),
						expr:    b.text(n),
						args:    []term{b.term(field(fn, "value"), 0)},
					})
					return true
				}
				return false
			},
			normalizeCall: func(s source, n, fn *node, t *term, d int) {
				t.iterSource, t.iterBound = s.rustIter(n)
				if kind(fn) != "field_expression" {
					return
				}
				obj := fn.NamedChild(0)
				method := s.text(fn.NamedChild(fn.NamedChildCount() - 1))
				if (method == "starts_with" || method == "ends_with") && len(t.args) == 1 {
					t.name = "." + method
					t.args = append([]term{s.term(obj, d+1)}, t.args...)
				}
				switch method {
				case "strip", "lower", "upper", "casefold", "trim", "to_lowercase", "to_uppercase", "unwrap", "expect":
					t.name = "." + method
					t.args = append([]term{s.term(obj, d+1)}, t.args...)
				case "is_err", "is_none", "len":
					if len(t.args) == 0 {
						t.name = "." + method
						t.receiver = ""
						t.args = []term{s.term(obj, d+1)}
					}
				}
			},
			predicateCall: func(s source, n *node, v term, neg bool) (event, bool) {
				if typ := s.rustTypeArgument(n, "<dyn std::any::Any>::is", 1); typ != nil {
					if args := children(field(n, "arguments")); len(args) == 1 {
						arg := args[0]
						if kind(arg) == "reference_expression" {
							if inner := field(arg, "value"); inner != nil {
								arg = inner
							}
						}
						return typeCheck(s.term(arg, 0), s.typeToken(typ), neg), true
					}
				}
				switch v.name {
				case ".is_err", ".is_ok", ".is_some", ".is_none":
					if len(v.args) == 1 {
						variant := map[string]string{".is_some": "Some", ".is_none": "None", ".is_ok": "Ok", ".is_err": "Err"}[v.name]
						if neg {
							variant = map[string]string{"Some": "None", "None": "Some", "Ok": "Err", "Err": "Ok"}[variant]
						}
						return event{op: "check", name: "variant", variant: variant, expr: s.text(n), args: v.args}, true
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
				case ".starts_with":
					k = "prefix"
				case ".ends_with":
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
				if strings.TrimPrefix(fn, "::") != "std::any::Any::type_id" {
					return event{}, false
				}
				if args := children(field(x, "arguments")); len(args) == 1 {
					if typ := s.rustTypeArgument(y, "std::any::TypeId::of", 0); typ != nil {
						arg := args[0]
						if kind(arg) == "reference_expression" {
							if inner := field(arg, "value"); inner != nil {
								arg = inner
							}
						}
						return typeCheck(s.term(arg, 0), s.typeToken(typ), negative), true
					}
				}
				return event{}, false
			},
			quantifier: func(s source, n, fn *node) (string, *node, *node) {
				if kind(fn) != "field_expression" {
					return "", nil, nil
				}
				mode := s.text(field(fn, "field"))
				if mode != "all" && mode != "any" {
					return "", nil, nil
				}
				iter := field(fn, "value")
				iterFn := field(iter, "function")
				if kind(iterFn) != "field_expression" || len(children(field(iter, "arguments"))) != 0 {
					return "", nil, nil
				}
				method := s.text(field(iterFn, "field"))
				if method != "iter" && method != "into_iter" {
					return "", nil, nil
				}
				args := children(field(n, "arguments"))
				if len(args) != 1 || kind(args[0]) != "closure_expression" {
					return "", nil, nil
				}
				return mode, field(iterFn, "value"), args[0]
			},
			membershipProbe: func(s source, body *node, arg string) *probe {
				expr := singleBodyExpr(body)
				if kind(expr) != "call_expression" {
					return nil
				}
				fn := field(expr, "function")
				if s.text(field(fn, "field")) != "contains" {
					return nil
				}
				obj := field(fn, "value")
				args := children(field(expr, "arguments"))
				if len(args) != 1 {
					return nil
				}
				key := args[0]
				if kind(key) == "reference_expression" {
					key = field(key, "value")
				}
				if kind(obj) != "identifier" || s.text(obj) == arg || kind(key) != "identifier" || s.text(key) != arg {
					return nil
				}
				return &probe{s.text(obj), s.span(expr)}
			},
			conditionalExpr: func(_ source, body *node) (*node, *node, *node, *node) {
				expr := singleReturnExpr(body, true)
				if kind(expr) != "if_expression" {
					return nil, nil, nil, nil
				}
				single := func(n *node) *node {
					items := children(n)
					if len(items) != 1 {
						return nil
					}
					return items[0]
				}
				cond := field(expr, "condition")
				alt := single(field(expr, "alternative"))
				if kind(alt) != "block" {
					return nil, nil, nil, nil
				}
				return cond, single(field(expr, "consequence")), single(alt), expr
			},
			stdType: func(s source, n *node, raw string) StdKind {
				return rustStandardType(s, n, raw)
			},
		},
		valueSemanticsHooks: valueSemanticsHooks{
			globalKey: func(p *program, u *unit, name string) string {
				return p.rustKey(u, name)
			},
			callCardinality: func(v *Value) (cardinality, bool) {
				// Opaque calls can use a range to select the visited elements.
				// Without a transfer, neither a missing bound nor a supplied
				// interval establishes the cardinality of that selection.
				if !v.MemberCall {
					return 0, false
				}
				for _, arg := range v.Args {
					if arg.Unknown || arg.Kind == "interval" {
						return opaque, true
					}
				}
				return 0, false
			},
		},
	}
}

func rustInCfgTest(s source, n *node) bool {
	for cur := n; cur != nil; cur = cur.Parent() {
		for p := cur.PrevNamedSibling(); p != nil; p = p.PrevNamedSibling() {
			switch kind(p) {
			case "attribute_item":
				if isCfgTestAttrNode(s, p) {
					return true
				}
			case "line_comment", "block_comment":
				continue
			default:
				p = nil
			}
			if p == nil {
				break
			}
		}
		var container *node
		switch kind(cur) {
		case "mod_item":
			container = field(cur, "body")
		case "source_file":
			container = cur
		}
		if container != nil {
			for _, child := range children(container) {
				if kind(child) == "inner_attribute_item" && isCfgTestAttrNode(s, child) {
					return true
				}
			}
		}
	}
	return false
}

func rustTokenTreeSegments(s source, tree *node) ([][]*node, bool) {
	if kind(tree) != "token_tree" {
		return nil, false
	}
	n := tree.ChildCount()
	if n < 2 || s.text(tree.Child(0)) != "(" || s.text(tree.Child(n-1)) != ")" {
		return nil, false
	}
	var segs [][]*node
	var cur []*node
	for i := uint(1); i < n-1; i++ {
		ch := tree.Child(i)
		switch kind(ch) {
		case "line_comment", "block_comment":
			continue
		}
		if !ch.IsNamed() && s.text(ch) == "," {
			segs = append(segs, cur)
			cur = nil
			continue
		}
		cur = append(cur, ch)
	}
	if len(cur) > 0 {
		segs = append(segs, cur)
	}
	return segs, true
}

func isCfgTestAttrNode(s source, item *node) bool {
	if item == nil {
		return false
	}
	var attr *node
	for _, ch := range children(item) {
		if kind(ch) == "attribute" {
			attr = ch
			break
		}
	}
	if attr == nil {
		return false
	}
	path := attr.NamedChild(0)
	if kind(path) != "identifier" || s.text(path) != "cfg" {
		return false
	}
	segs, ok := rustTokenTreeSegments(s, field(attr, "arguments"))
	if !ok || len(segs) != 1 {
		return false
	}
	seg := segs[0]
	if len(seg) == 1 && kind(seg[0]) == "identifier" && s.text(seg[0]) == "test" {
		return true
	}
	if len(seg) == 2 && kind(seg[0]) == "identifier" && s.text(seg[0]) == "all" {
		innerSegs, ok := rustTokenTreeSegments(s, seg[1])
		if !ok {
			return false
		}
		for _, part := range innerSegs {
			if len(part) == 1 && kind(part[0]) == "identifier" && s.text(part[0]) == "test" {
				return true
			}
		}
	}
	return false
}

func rustShadowsPrelude(s source, n *node, name string) bool {
	if n == nil || name == "" {
		return false
	}
	for scope := n.Parent(); scope != nil; scope = scope.Parent() {
		switch kind(scope) {
		case "block", "declaration_list", "source_file":
			for _, stmt := range children(scope) {
				switch kind(stmt) {
				case "struct_item", "enum_item", "type_item", "trait_item", "union_item":
					if s.text(field(stmt, "name")) == name {
						return true
					}
				case "use_declaration":
					if arg := field(stmt, "argument"); arg != nil && rustUseShadows(s, arg, "", name) {
						return true
					}
				}
			}
		}
	}
	return false
}
func rustAttrBinding(set *fw.Set, attrName string) (fw.Entry, bool) {
	if set == nil || attrName == "" {
		return fw.Entry{}, false
	}
	if i := strings.LastIndex(attrName, "::"); i >= 0 {
		qual, name := attrName[:i], attrName[i+2:]
		_, _, entry, bound := set.Name("rs", fw.Qualifier, qual, name)
		return entry, bound
	}
	_, _, entry, bound := set.Name("rs", fw.Macro, attrName, attrName)
	return entry, bound
}

func rustIsTest(s source, n *node) bool {
	for p := n.PrevNamedSibling(); p != nil && kind(p) == "attribute_item"; p = p.PrevNamedSibling() {
		attr := p.NamedChild(0)
		if attr == nil {
			continue
		}
		nameNode := attr.NamedChild(0)
		if nameNode == nil {
			continue
		}
		attrName := s.text(nameNode)
		if attrName == "test" || attrName == "rstest" || strings.HasSuffix(attrName, "::test") || strings.HasSuffix(attrName, "::rstest") {
			return true
		}
		if entry, bound := rustAttrBinding(s.fw, attrName); bound && entry.Effect == fw.Check && entry.Variant == "property_verdict" {
			return true
		}
	}
	return false
}

func rustJoinPath(prefix, part string) string {
	part = strings.TrimSpace(strings.TrimPrefix(part, "::"))
	if prefix == "" {
		return part
	}
	if part == "" || part == "self" {
		return prefix
	}
	return prefix + "::" + part
}

func rustIsStdPreludePath(full, name string) bool {
	full = strings.TrimPrefix(strings.TrimSpace(full), "::")
	switch name {
	case "Vec":
		return full == "std::vec::Vec" || full == "alloc::vec::Vec" || full == "std::prelude::v1::Vec"
	case "String":
		return full == "std::string::String" || full == "alloc::string::String" || full == "std::prelude::v1::String"
	}
	return false
}

func rustIsStdPreludeWildcard(prefix string) bool {
	p := strings.TrimPrefix(strings.TrimSpace(prefix), "::")
	return p == "std::prelude::v1" || p == "std::prelude::rust_2015" || p == "std::prelude::rust_2018" || p == "std::prelude::rust_2021" || p == "std::prelude::rust_2024"
}

func rustUseShadows(s source, arg *node, prefix, name string) bool {
	if arg == nil {
		return false
	}
	switch kind(arg) {
	case "scoped_identifier":
		bound := s.text(field(arg, "name"))
		if bound != name {
			return false
		}
		full := rustJoinPath(prefix, s.text(arg))
		return !rustIsStdPreludePath(full, name)
	case "identifier":
		bound := s.text(arg)
		if bound != name {
			return false
		}
		full := rustJoinPath(prefix, bound)
		return !rustIsStdPreludePath(full, name)
	case "self":
		if prefix == "" {
			return false
		}
		bound := prefix
		if idx := strings.LastIndex(bound, "::"); idx >= 0 {
			bound = bound[idx+2:]
		}
		if bound != name {
			return false
		}
		return !rustIsStdPreludePath(prefix, name)
	case "use_as_clause":
		alias := s.text(field(arg, "alias"))
		if alias != name {
			return false
		}
		full := rustJoinPath(prefix, s.text(field(arg, "path")))
		return !rustIsStdPreludePath(full, name)
	case "scoped_use_list":
		next := rustJoinPath(prefix, s.text(field(arg, "path")))
		return rustUseShadows(s, field(arg, "list"), next, name)
	case "use_list":
		for _, item := range children(arg) {
			if rustUseShadows(s, item, prefix, name) {
				return true
			}
		}
		return false
	case "use_wildcard":
		// A wildcard import from a non-prelude module may bring a same-named
		// type into scope; abstain rather than assuming the prelude binding.
		base := prefix
		if pathNode := arg.NamedChild(0); pathNode != nil {
			base = rustJoinPath(prefix, s.text(pathNode))
		}
		return !rustIsStdPreludeWildcard(base)
	}
	return false
}

func rustStandardType(s source, n *node, raw string) StdKind {
	t := strings.TrimSpace(raw)
	for {
		if strings.HasPrefix(t, "&") {
			t = strings.TrimSpace(strings.TrimPrefix(t, "&"))
			if strings.HasPrefix(t, "'") {
				if sp := strings.IndexByte(t, ' '); sp > 0 {
					t = strings.TrimSpace(t[sp+1:])
				}
			}
			t = strings.TrimSpace(strings.TrimPrefix(t, "mut "))
			continue
		}
		break
	}
	if t == "" {
		return StdNone
	}
	if t == "str" {
		return StdText
	}
	if strings.HasPrefix(t, "[") && strings.HasSuffix(t, "]") {
		return StdCollection
	}
	base := stripTypeGenerics(strings.TrimPrefix(t, "::"))
	switch base {
	case "std::string::String", "alloc::string::String":
		return StdText
	case "std::vec::Vec", "alloc::vec::Vec",
		"std::collections::HashMap", "std::collections::HashSet",
		"std::collections::BTreeMap", "std::collections::BTreeSet",
		"std::collections::VecDeque", "std::collections::LinkedList", "std::collections::BinaryHeap":
		return StdCollection
	case "String":
		if !rustShadowsPrelude(s, n, "String") {
			return StdText
		}
	case "Vec":
		if !rustShadowsPrelude(s, n, "Vec") {
			return StdCollection
		}
	}
	return StdNone
}

// rustShouldPanicVariant classifies a parsed #[should_panic] attribute into:
//   - "root_failure": absent or empty expected literal (matches any panic)
//   - "": non-empty expected string literal (constrained)
//   - "unknown_failure": non-literal or unrecognized attribute form (preserves Unknown)
func rustShouldPanicVariant(b *builder, attr *node) string {
	if attr.NamedChildCount() == 1 {
		return "root_failure"
	}
	if attr.NamedChildCount() != 2 {
		return "unknown_failure"
	}
	tt := attr.NamedChild(1)
	if kind(tt) != "token_tree" {
		return "unknown_failure"
	}
	var toks []*node
	for i := uint(0); i < tt.ChildCount(); i++ {
		c := tt.Child(i)
		if kind(c) == "line_comment" || kind(c) == "block_comment" {
			continue
		}
		toks = append(toks, c)
	}
	if len(toks) < 2 || toks[0].IsNamed() || b.text(toks[0]) != "(" || toks[len(toks)-1].IsNamed() || b.text(toks[len(toks)-1]) != ")" {
		return "unknown_failure"
	}
	inner := toks[1 : len(toks)-1]
	if len(inner) > 0 && !inner[len(inner)-1].IsNamed() && b.text(inner[len(inner)-1]) == "," {
		inner = inner[:len(inner)-1]
	}
	if len(inner) == 0 {
		return "root_failure"
	}
	if len(inner) != 3 || kind(inner[0]) != "identifier" || b.text(inner[0]) != "expected" || inner[1].IsNamed() || b.text(inner[1]) != "=" {
		return "unknown_failure"
	}
	val := inner[2]
	switch kind(val) {
	case "string_literal":
		decoded, ok := rustDecodeStringLiteral(b.text(val))
		if !ok {
			return "unknown_failure"
		}
		if decoded == "" {
			return "root_failure"
		}
		return ""
	case "raw_string_literal":
		raw := b.text(val)
		if len(raw) < 3 || raw[0] != 'r' {
			return "unknown_failure"
		}
		rest := raw[1:]
		hashes := 0
		for hashes < len(rest) && rest[hashes] == '#' {
			hashes++
		}
		if hashes >= len(rest) || rest[hashes] != '"' {
			return "unknown_failure"
		}
		body := rest[hashes+1:]
		suffix := `"` + strings.Repeat("#", hashes)
		if !strings.HasSuffix(body, suffix) {
			return "unknown_failure"
		}
		if len(body) == len(suffix) {
			return "root_failure"
		}
		return ""
	default:
		return "unknown_failure"
	}
}

// rustDecodeStringLiteral decodes a Rust normal string literal, including line
// continuations (\ followed by newline and ASCII whitespace), standard escapes,
// \xHH ASCII escapes, and \u{...} Unicode scalar escapes. Any unsupported or
// malformed escape returns ok=false so callers preserve Unknown.
func rustDecodeStringLiteral(raw string) (string, bool) {
	if len(raw) < 2 || raw[0] != '"' || raw[len(raw)-1] != '"' {
		return "", false
	}
	s := raw[1 : len(raw)-1]
	var out strings.Builder
	for i := 0; i < len(s); {
		if s[i] != '\\' {
			out.WriteByte(s[i])
			i++
			continue
		}
		if i+1 >= len(s) {
			return "", false
		}
		switch s[i+1] {
		case '\n':
			i += 2
			for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
				i++
			}
		case '\r':
			if i+2 >= len(s) || s[i+2] != '\n' {
				return "", false
			}
			i += 3
			for i < len(s) && (s[i] == ' ' || s[i] == '\t' || s[i] == '\n' || s[i] == '\r') {
				i++
			}
		case 'n':
			out.WriteByte('\n')
			i += 2
		case 'r':
			out.WriteByte('\r')
			i += 2
		case 't':
			out.WriteByte('\t')
			i += 2
		case '\\':
			out.WriteByte('\\')
			i += 2
		case '0':
			out.WriteByte(0)
			i += 2
		case '\'':
			out.WriteByte('\'')
			i += 2
		case '"':
			out.WriteByte('"')
			i += 2
		case 'x':
			if i+4 > len(s) {
				return "", false
			}
			v, err := strconv.ParseUint(s[i+2:i+4], 16, 8)
			if err != nil || v > 0x7f {
				return "", false
			}
			out.WriteByte(byte(v))
			i += 4
		case 'u':
			if i+3 >= len(s) || s[i+2] != '{' {
				return "", false
			}
			end := strings.IndexByte(s[i+3:], '}')
			if end < 1 {
				return "", false
			}
			hexStr := strings.ReplaceAll(s[i+3:i+3+end], "_", "")
			if len(hexStr) == 0 || len(hexStr) > 6 {
				return "", false
			}
			v, err := strconv.ParseUint(hexStr, 16, 32)
			r := rune(v)
			if err != nil || !utf8.ValidRune(r) {
				return "", false
			}
			out.WriteRune(r)
			i += 3 + end + 1
		default:
			return "", false
		}
	}
	return out.String(), true
}

func rustUnconditionalPanicClosure(data []byte, n *node) bool {
	if kind(n) != "closure_expression" {
		return false
	}
	body := field(n, "body")
	for kind(body) == "block" {
		stmts := children(body)
		if len(stmts) != 1 {
			return false
		}
		body = stmts[0]
	}
	if kind(body) == "expression_statement" {
		stmts := children(body)
		if len(stmts) != 1 {
			return false
		}
		body = stmts[0]
	}
	if kind(body) != "macro_invocation" {
		return false
	}
	mac := field(body, "macro")
	if mac == nil {
		return false
	}
	name := strings.TrimSpace(mac.Utf8Text(data))
	return name == "panic" || name == "std::panic" || name == "core::panic"
}
