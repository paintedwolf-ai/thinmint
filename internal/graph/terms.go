package graph

import (
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph/settlement"
)

func trim(v string) string     { return strings.Trim(strings.TrimSpace(v), "'\x22\x60") }
func children(n *node) []*node { return settlement.NamedChildren(n) }

// extractInterpolations returns parsed AST expressions embedded inside an
// interpolated string/template literal. Plain string literals and escaped
// interpolation sequences contain no interpolation AST nodes and return nil.
func extractInterpolations(n *node) []*node {
	if n == nil || n.NamedChildCount() == 0 {
		return nil
	}
	var out []*node
	var walk func(cur *node, inEncapsed bool)
	walk = func(cur *node, inEncapsed bool) {
		for _, c := range children(cur) {
			k := kind(c)
			switch k {
			case "template_substitution", "interpolation", "interpolated_expression":
				if expr := field(c, "expression"); expr != nil {
					out = append(out, expr)
				} else if c.NamedChildCount() > 0 {
					out = append(out, children(c)...)
				} else {
					out = append(out, c)
				}
			case "interpolated_identifier":
				out = append(out, c)
			case "string", "string_literal", "concatenated_string", "encapsed_string", "heredoc", "heredoc_body", "template_string", "line_string_literal", "multi_line_string_literal", "interpolated_string_expression":
				walk(c, inEncapsed || k == "encapsed_string" || k == "heredoc" || k == "heredoc_body")
			case "string_content", "string_start", "string_end", "string_fragment", "string_text", "escape_sequence", "line_str_text", "multi_line_str_text", "heredoc_start", "heredoc_end", "interpolated_string_text", "interpolation_start", "interpolation_end":
				// Literal text or escape sequence: not an interpolation.
			default:
				if inEncapsed {
					out = append(out, c)
				}
			}
		}
	}
	k := kind(n)
	walk(n, k == "encapsed_string" || k == "heredoc")
	return out
}
func (s source) terms(nodes []*node, d int) []term {
	var out []term
	for _, n := range nodes {
		out = append(out, s.term(n, d))
	}
	return out
}
func (s source) term(n *node, d int) term {
	if n == nil {
		return term{}
	}
	t := term{raw: s.text(n), at: s.span(n)}
	if d > 16 || len(t.raw) > 4096 {
		return t
	}
	t.shape = s.shape(n)
	switch kind(n) {
	case "range_expression", "range":
		if ends := children(n); len(ends) == 2 {
			t.kind = "interval"
			t.name = s.text(n.Child(1))
			t.args = s.terms(ends, d+1)
		}
	case "as_expression", "satisfies_expression":
		if s.adapter.unwrapCast && n.NamedChildCount() > 0 {
			return s.term(n.NamedChild(0), d+1)
		}
	case "cast_expression":
		if s.adapter.unwrapCast {
			if v := field(n, "value"); v != nil {
				return s.term(v, d+1)
			}
		}
	case "non_null_expression":
		if n.NamedChildCount() == 1 {
			return s.term(n.NamedChild(0), d+1)
		}
	case "await_expression", "try_expression":
		if expr := field(n, "expr"); expr != nil {
			inner := s.term(expr, d+1)
			if kind(n) == "await_expression" {
				inner.awaited = true
			}
			return inner
		}
		t.kind = "call"
		t.name = map[string]string{"await_expression": "await", "try_expression": "?"}[kind(n)]
		t.args = s.terms(children(n), d+1)
		if kind(n) == "await_expression" && len(t.args) == 1 {
			t.args[0].awaited = true
		}
	case "pair", "keyed_element", "field_initializer":
		t.kind = "pair"
		t.args = s.terms(children(n), d+1)
		if len(t.args) > 0 {
			t.name = trim(t.args[0].raw)
		}
	case "literal_element", "argument":
		if n.NamedChildCount() > 0 {
			return s.term(n.NamedChild(n.NamedChildCount()-1), d+1)
		}
	case "array_element_initializer":
		if n.NamedChildCount() == 1 {
			return s.term(n.NamedChild(0), d+1)
		}
		if n.NamedChildCount() >= 2 {
			t.kind = "pair"
			t.args = s.terms(children(n), d+1)
			if len(t.args) > 0 {
				t.name = trim(t.args[0].raw)
			}
		}
	case "composite_literal":
		if typ := field(n, "type"); typ != nil {
			switch kind(typ) {
			case "array_type":
				t.name = s.text(field(typ, "length"))
			case "type_identifier", "qualified_type":
				t.ctorType = s.text(typ)
			}
		}
		if body := field(n, "body"); body != nil {
			t.kind = "collection"
			t.args = s.terms(children(body), d+1)
		}
	case "array", "array_expression", "array_initializer", "array_literal", "collection_expression", "collection_literal", "initializer_expression", "initializer_list", "list", "tuple", "tuple_expression", "object", "dictionary", "dictionary_literal", "literal_value", "hash":
		t.kind = "collection"
		t.args = s.terms(children(n), d+1)
	case "array_creation_expression":
		if val := field(n, "value"); val != nil {
			return s.term(val, d+1)
		}
		t.kind = "collection"
		t.args = s.terms(children(n), d+1)
	case "object_creation_expression":
		t.kind = "call"
		if typ := field(n, "type"); typ != nil {
			t.name = "new " + s.text(typ)
			t.ctorType = s.text(typ)
			t.args = s.terms(children(field(n, "arguments")), d+1)
		} else if n.NamedChildCount() > 0 {
			t.name = "new " + s.text(n.NamedChild(0))
			t.ctorType = s.text(n.NamedChild(0))
			t.args = s.terms(phpCallArgs(n), d+1)
		}
		if s.adapter.stdType != nil && t.ctorType != "" {
			t.stdKind = s.adapter.stdType(s, n, t.ctorType)
		}
	case "implicit_object_creation_expression":
		t.kind = "call"
		t.name = "new"
		for _, c := range children(n) {
			if kind(c) == "argument_list" {
				t.args = s.terms(children(c), d+1)
				break
			}
		}
	case "struct_expression":
		if name := field(n, "name"); name != nil {
			t.ctorType = s.text(name)
		}
		if body := field(n, "body"); body != nil {
			t.kind = "collection"
			t.args = s.terms(children(body), d+1)
		}
	case "list_comprehension":
		t.kind = "expression"
		t.typ = "collection"
		t.args = s.terms(children(n), d+1)
	case "binary_expression", "binary", "unary_expression", "unary", "unary_op_expression", "prefix_unary_expression", "unary_operator", "not_operator", "subscript", "subscript_expression", "index_expression", "array_access", "element_access_expression", "element_reference", "comparison_operator", "boolean_operator", "reference_expression", "equality_expression", "comparison_expression", "conjunction_expression", "disjunction_expression", "prefix_expression", "additive_expression", "multiplicative_expression":
		t.kind = "expression"
		t.name = exprOperatorText(s, n)
		if t.name == "" && (kind(n) == "comparison_operator" || kind(n) == "binary_expression") && n.ChildCount() == 3 {
			t.name = s.text(n.Child(1))
		}
		if t.name == "" && kind(n) == "unary_expression" && n.ChildCount() == 2 && !n.Child(0).IsNamed() {
			t.name = s.text(n.Child(0))
		}
		if s.adapter.isSliceSubscript != nil && s.adapter.isSliceSubscript(n) {
			t.name = "slice"
		}
		if kind(n) == "subscript_expression" {
			t.name = "index"
			if obj := field(n, "object"); obj != nil {
				t.args = s.terms([]*node{obj, field(n, "index")}, d+1)
			} else if arg := field(n, "argument"); arg != nil {
				t.args = s.terms([]*node{arg, field(n, "indices")}, d+1)
			} else if args := children(n); len(args) >= 1 && len(args) <= 2 {
				t.args = s.terms(args, d+1)
			}
			break
		}
		if kind(n) == "array_access" {
			t.name = "index"
			t.args = s.terms([]*node{field(n, "array"), field(n, "index")}, d+1)
			break
		}
		if kind(n) == "element_reference" {
			t.name = "index"
			t.args = s.terms(children(n), d+1)
			break
		}
		if kind(n) == "element_access_expression" {
			t.name = "index"
			idxArgs := []*node{field(n, "expression")}
			if sub := field(n, "subscript"); sub != nil {
				idxArgs = append(idxArgs, children(sub)...)
			}
			t.args = s.terms(idxArgs, d+1)
			break
		}
		if (kind(n) == "subscript" || kind(n) == "index_expression") && t.name == "" {
			if args := children(n); len(args) == 2 && kind(args[1]) != "range_expression" && kind(args[1]) != "slice" {
				t.name = "index"
			}
		}
		var exprArgs []*node
		for _, c := range children(n) {
			if kind(c) == "custom_operator" || kind(c) == "bang" {
				continue
			}
			exprArgs = append(exprArgs, c)
		}
		t.args = s.terms(exprArgs, d+1)
		if kind(n) == "unary_expression" && t.name == "&" && len(t.args) == 1 && t.args[0].ctorType != "" {
			t.ctorType = t.args[0].ctorType
		}
	case "ternary_expression":
		if s.adapter.ternaryPath != nil {
			if p, ok := s.adapter.ternaryPath(s, n, d); ok {
				return p
			}
		}
	case "member_access_expression":
		obj, mem := field(n, "expression"), field(n, "name")
		if obj == nil {
			obj = field(n, "object")
		}
		if obj == nil && n.NamedChildCount() >= 2 {
			obj = n.NamedChild(0)
			mem = n.NamedChild(n.NamedChildCount() - 1)
		}
		if obj == nil || mem == nil {
			return t
		}
		t.kind = "member"
		t.args = []term{s.term(obj, d+1)}
		t.name = s.text(mem)
		if kind(obj) == "identifier" || kind(obj) == "this" || kind(obj) == "variable_name" {
			t.receiver = s.text(obj)
			if s.receiver != "" && s.targetReceiver != "" && t.receiver == s.receiver && s.receiver != s.targetReceiver && t.name != "" {
				t.receiver = s.targetReceiver
				t.raw = s.targetReceiver + "." + t.name
				if len(t.args) == 1 {
					t.args[0].raw = s.targetReceiver
				}
			}
		}
	case "selector_expression", "member_expression", "field_expression", "field_access", "nullsafe_member_access_expression":
		if n.NamedChildCount() < 2 {
			return t
		}
		if t.raw == "import.meta.dirname" && kind(n.NamedChild(0)) == "meta_property" {
			t.kind, t.name = "path", "__dirname"
			break
		}
		if t.raw == "import.meta.url" && kind(n.NamedChild(0)) == "meta_property" {
			t.kind, t.name = "path", "__file__"
			break
		}
		t.kind = "member"
		t.args = []term{s.term(n.NamedChild(0), d+1)}
		t.name = s.text(n.NamedChild(n.NamedChildCount() - 1))
		if obj := n.NamedChild(0); kind(obj) == "identifier" || kind(obj) == "this" || kind(obj) == "this_expression" || kind(obj) == "variable_name" {
			t.receiver = s.text(obj)
			if kind(obj) == "this" && kind(n) == "field_expression" && t.name != "" {
				t.raw = "this." + t.name
			}
			if s.receiver != "" && s.targetReceiver != "" && t.receiver == s.receiver && s.receiver != s.targetReceiver && t.name != "" {
				t.receiver = s.targetReceiver
				t.raw = s.targetReceiver + "." + t.name
				if len(t.args) == 1 {
					t.args[0].raw = s.targetReceiver
				}
			}
		}
		if s.adapter.normalizeMember != nil {
			s.adapter.normalizeMember(s, n, &t)
		}
	case "navigation_expression":
		if target := field(n, "target"); target != nil {
			suf := field(n, "suffix")
			if suf == nil {
				return t
			}
			member := field(suf, "suffix")
			if member == nil {
				return t
			}
			t.kind = "member"
			t.args = []term{s.term(target, d+1)}
			t.name = s.text(member)
			if kind(target) == "simple_identifier" || kind(target) == "self_expression" {
				t.receiver = s.text(target)
				if s.receiver != "" && s.targetReceiver != "" && t.receiver == s.receiver && s.receiver != s.targetReceiver && t.name != "" {
					t.receiver = s.targetReceiver
					t.raw = s.targetReceiver + "." + t.name
					if len(t.args) == 1 {
						t.args[0].raw = s.targetReceiver
					}
				}
			}
			break
		}
		if n.NamedChildCount() < 2 {
			return t
		}
		t.kind = "member"
		t.args = []term{s.term(n.NamedChild(0), d+1)}
		t.name = s.text(n.NamedChild(n.NamedChildCount() - 1))
		if obj := n.NamedChild(0); kind(obj) == "identifier" || kind(obj) == "this" || kind(obj) == "this_expression" {
			t.receiver = s.text(obj)
			if s.receiver != "" && s.targetReceiver != "" && t.receiver == s.receiver && s.receiver != s.targetReceiver && t.name != "" {
				t.receiver = s.targetReceiver
				t.raw = s.targetReceiver + "." + t.name
				if len(t.args) == 1 {
					t.args[0].raw = s.targetReceiver
				}
			}
		}
	case "self_expression":
		t.kind = "id"
		t.raw = "self"
	case "this":
		t.kind = "id"
	case "identifier", "simple_identifier", "variable_name":
		if s.lang == "kt" {
			switch t.raw {
			case "true", "false":
				t.kind = "bool"
				return t
			case "null":
				t.kind = "null"
				return t
			}
		}
		if s.targetReceiver != "" && s.classFields[t.raw] && !s.localShadow[t.raw] {
			t.kind = "member"
			t.receiver = s.targetReceiver
			t.name = t.raw
			t.raw = s.targetReceiver + "." + t.raw
			t.args = []term{{kind: "id", raw: s.targetReceiver, at: t.at}}
			break
		}
		t.kind = "id"
		if s.adapter.pathIdent != nil && s.adapter.pathIdent(t.raw) {
			t.kind, t.name = "path", t.raw
		}
	case "attribute":
		t.kind = "member"
		t.args = []term{s.term(n.NamedChild(0), d+1)}
		t.name = s.text(n.NamedChild(n.NamedChildCount() - 1))
		if obj := n.NamedChild(0); kind(obj) == "identifier" {
			t.receiver = s.text(obj)
			if s.receiver != "" && s.targetReceiver != "" && t.receiver == s.receiver && s.receiver != s.targetReceiver && t.name != "" {
				t.receiver = s.targetReceiver
				t.raw = s.targetReceiver + "." + t.name
				if len(t.args) == 1 {
					t.args[0].raw = s.targetReceiver
				}
			}
		}
	case "binary_operator":
		t.kind = "expression"
		t.name = s.text(field(n, "operator"))
		t.args = s.terms(children(n), d+1)
		if s.adapter.binaryPath != nil {
			if p, ok := s.adapter.binaryPath(s, n, d); ok {
				return p
			}
		}
	case "instance_variable":
		if s.targetReceiver != "" {
			t.kind = "member"
			t.receiver = s.targetReceiver
			t.name = strings.TrimPrefix(t.raw, "@")
			t.raw = s.targetReceiver + "." + t.name
			t.args = []term{{kind: "id", raw: s.targetReceiver, at: t.at}}
		} else {
			t.kind = "id"
		}
	case "constant", "scope_resolution", "shorthand_property_identifier":
		t.kind = "id"
	case "simple_symbol", "hash_key_symbol", "property_identifier":
		t.kind = "text"
	case "string_literal", "verbatim_string_literal", "string", "encapsed_string", "heredoc", "nowdoc", "interpreted_string_literal", "raw_string_literal", "concatenated_string", "template_string", "line_string_literal", "multi_line_string_literal", "interpolated_string_expression":
		if interp := extractInterpolations(n); len(interp) > 0 {
			t.kind = "expression"
			t.name = "interpolate"
			t.typ = "text"
			t.args = s.terms(interp, d+1)
		} else {
			t.kind = "text"
		}
	case "int_literal", "integer", "integer_literal", "decimal_integer_literal", "number", "number_literal":
		if _, ok := ParseInt(strings.ReplaceAll(strings.TrimRight(t.raw, "uUlL"), "'", "")); ok {
			t.kind = "number"
		} else if _, err := strconv.ParseFloat(strings.ReplaceAll(strings.TrimRight(t.raw, "fFdDmM"), "_", ""), 64); err == nil {
			t.kind = "float"
		}
	case "float", "float_literal", "decimal_floating_point_literal", "real_literal":
		t.kind = "float"
	case "true", "false", "boolean", "boolean_literal":
		t.kind = "bool"
	case "nil", "nil_literal", "null", "null_literal", "none", "undefined":
		t.kind = "null"
	case "condition_clause":
		if v := field(n, "value"); v != nil {
			return s.term(v, d+1)
		}
	case "await":
		if n.NamedChildCount() >= 1 {
			inner := s.term(n.NamedChild(0), d+1)
			inner.awaited = true
			return inner
		}
	case "parenthesized_expression", "parenthesized_statements", "expression_list":
		if n.NamedChildCount() == 1 {
			return s.term(n.NamedChild(0), d+1)
		}
	case "slice_expression":
		if s.adapter.sliceExpr != nil {
			if p, ok := s.adapter.sliceExpr(s, n, d); ok {
				return p
			}
		}
	case "type_conversion_expression":
		t.kind = "call"
		t.name = s.text(field(n, "type"))
		t.args = []term{s.term(field(n, "operand"), d+1)}
	case "invocation_expression":
		fn := field(n, "function")
		t.kind = "call"
		t.args = s.terms(children(field(n, "arguments")), d+1)
		if kind(fn) == "member_access_expression" {
			obj := field(fn, "expression")
			method, _ := csharpSplitName(s, field(fn, "name"))
			t.memberCall = true
			t.name = s.text(obj) + "." + method
			if kind(obj) == "identifier" || kind(obj) == "this" {
				t.receiver = s.text(obj)
			}
			if method == "Contains" {
				t.name = ".contains"
				t.args = append([]term{s.term(obj, d+1)}, t.args...)
			}
		} else {
			t.name, _ = csharpSplitName(s, fn)
		}
	case "method_invocation":
		t.kind = "call"
		obj := field(n, "object")
		method := s.text(field(n, "name"))
		t.args = s.terms(children(field(n, "arguments")), d+1)
		if obj != nil {
			t.memberCall = true
			t.name = s.text(obj) + "." + method
			if kind(obj) == "identifier" || kind(obj) == "this" {
				t.receiver = s.text(obj)
			}
			if s.adapter.normalizeCall != nil {
				s.adapter.normalizeCall(s, n, field(n, "name"), &t, d)
			}
			if method == "contains" {
				t.name = ".contains"
				t.args = append([]term{s.term(obj, d+1)}, t.args...)
			}
		} else {
			t.name = method
			if s.adapter.normalizeCall != nil {
				s.adapter.normalizeCall(s, n, field(n, "name"), &t, d)
			}
		}
	case "function_call_expression":
		t.kind = "call"
		t.name = s.text(field(n, "function"))
		t.args = s.terms(phpCallArgs(n), d+1)
	case "member_call_expression", "nullsafe_member_call_expression":
		t.kind = "call"
		obj := field(n, "object")
		method := s.text(field(n, "name"))
		t.memberCall = true
		t.name = s.text(obj) + "->" + method
		if kind(obj) == "variable_name" || kind(obj) == "identifier" {
			t.receiver = s.text(obj)
		}
		t.args = s.terms(phpCallArgs(n), d+1)
	case "scoped_call_expression":
		t.kind = "call"
		scope := field(n, "scope")
		method := s.text(field(n, "name"))
		t.memberCall = true
		t.name = s.text(scope) + "::" + method
		t.args = s.terms(phpCallArgs(n), d+1)
	case "infix_expression":
		if s.lang == "kt" {
			if n.NamedChildCount() == 3 {
				t.kind = "call"
				t.name = kotlinUnwrapName(s.text(n.NamedChild(1)))
				t.args = s.terms([]*node{n.NamedChild(0), n.NamedChild(2)}, d+1)
			}
			break
		}
		t.kind = "expression"
		t.name = s.text(field(n, "operator"))
		if t.name == "" {
			t.name = s.text(field(n, "op"))
		}
		if t.name == "" {
			t.name = s.text(field(n, "operation"))
		}
		var exprArgs []*node
		for _, c := range children(n) {
			if kind(c) == "custom_operator" || kind(c) == "bang" {
				continue
			}
			exprArgs = append(exprArgs, c)
		}
		t.args = s.terms(exprArgs, d+1)
		if kind(n) == "unary_expression" && t.name == "&" && len(t.args) == 1 && t.args[0].ctorType != "" {
			t.ctorType = t.args[0].ctorType
		}
	case "macro_invocation":
		if s.lang == "rs" {
			name := strings.TrimPrefix(s.text(field(n, "macro")), "::")
			if name == "dbg" || name == "std::dbg" {
				if args, ok := s.rustMacroArgs(n); ok && len(args) == 1 {
					return args[0]
				}
			}
		}
	case "new_expression":
		t.kind = "new"
		t.name = s.text(field(n, "constructor"))
		t.ctorType = t.name
		t.args = s.terms(children(field(n, "arguments")), d+1)
		if s.adapter.stdType != nil && t.ctorType != "" {
			t.stdKind = s.adapter.stdType(s, n, t.ctorType)
		}
	case "call", "call_expression":
		fn := field(n, "function")
		if fn == nil && n.NamedChildCount() >= 2 && kind(n.NamedChild(1)) == "call_suffix" {
			callee := n.NamedChild(0)
			suf := n.NamedChild(1)
			allArgs, _ := swiftCallArgs(s, suf)
			argNodes := make([]*node, 0, len(allArgs))
			for _, a := range allArgs {
				argNodes = append(argNodes, a.value)
			}
			if swiftIsSubscriptCall(s, n) {
				t.kind = "expression"
				t.name = "index"
				t.args = append([]term{s.term(callee, d+1)}, s.terms(argNodes, d+1)...)
				break
			}
			t.kind = "call"
			t.name = s.text(callee)
			t.args = s.terms(argNodes, d+1)
			if kind(callee) == "navigation_expression" {
				t.memberCall = true
				target := field(callee, "target")
				if kind(target) == "simple_identifier" || kind(target) == "self_expression" {
					t.receiver = s.text(target)
				}
				if m := s.text(field(field(callee, "suffix"), "suffix")); m == "contains" {
					t.name = ".contains"
					t.args = append([]term{s.term(target, d+1)}, t.args...)
				}
			}
			break
		}
		if fn == nil && field(n, "method") != nil {
			t.kind = "call"
			recv := field(n, "receiver")
			method := s.text(field(n, "method"))
			t.args = s.terms(children(field(n, "arguments")), d+1)
			if recv != nil {
				t.memberCall = true
				t.name = s.text(recv) + "." + method
				if kind(recv) == "identifier" || kind(recv) == "self" || kind(recv) == "constant" {
					t.receiver = s.text(recv)
				}
				if s.adapter.normalizeCall != nil {
					s.adapter.normalizeCall(s, n, field(n, "method"), &t, d)
				}
				if method == "include?" {
					t.name = ".includes"
					t.args = append([]term{s.term(recv, d+1)}, t.args...)
				}
			} else {
				t.name = method
				if s.adapter.normalizeCall != nil {
					s.adapter.normalizeCall(s, n, field(n, "method"), &t, d)
				}
			}
			break
		}
		if q, ok := s.quantifier(n, fn, d); ok {
			return q
		}
		t.kind = "call"
		t.name = s.text(fn)
		switch kind(fn) {
		case "selector_expression", "member_expression", "attribute", "field_expression":
			t.memberCall = true
			if obj := fn.NamedChild(0); kind(obj) == "identifier" {
				t.receiver = s.text(obj)
			}
		}
		t.args = s.terms(children(field(n, "arguments")), d+1)
		if s.adapter.normalizeCall != nil {
			s.adapter.normalizeCall(s, n, fn, &t, d)
		}
		if kind(fn) == "member_expression" || kind(fn) == "attribute" || kind(fn) == "field_expression" {
			obj := fn.NamedChild(0)
			method := s.text(fn.NamedChild(fn.NamedChildCount() - 1))
			switch method {
			case "contains", "includes", "is_some", "is_ok", "read_text", "read_bytes":
				t.name = "." + method
				t.args = append([]term{s.term(obj, d+1)}, t.args...)
			}
		}
	}
	return t
}
func collectionAlwaysTruthy(lang string, n *node) bool {
	if lang != "py" {
		return n.NamedChildCount() > 0
	}
	for _, c := range children(n) {
		if c.IsError() || c.IsMissing() || kind(c) == "list_splat" {
			continue
		}
		return true
	}
	return false
}
func (s source) predicate(n *node, neg bool) event {
	plain := event{op: "check", name: "condition"}
	if n == nil {
		return plain
	}
	plain.expr = s.text(n)
	for n != nil {
		if kind(n) == "parenthesized_expression" || kind(n) == "parenthesized_statements" {
			n = n.NamedChild(0)
			continue
		}
		if kind(n) == "unary_expression" || kind(n) == "unary" || kind(n) == "unary_op_expression" || kind(n) == "prefix_unary_expression" || kind(n) == "unary_operator" || kind(n) == "not_operator" {
			switch s.text(n.Child(0)) {
			case "!", "not":
				neg = !neg
				n = n.NamedChild(0)
				continue
			}
		}
		if kind(n) == "prefix_expression" && strings.TrimSpace(s.text(field(n, "operation"))) == "!" {
			neg = !neg
			n = field(n, "target")
			continue
		}
		break
	}
	if n == nil {
		return plain
	}
	switch kind(n) {
	case "tuple", "list", "array", "array_expression", "array_literal":
		if collectionAlwaysTruthy(s.lang, n) {
			plain.name = "constant"
			plain.variant = "always_true"
			if neg {
				plain.variant = "negated"
			}
			plain.args = []term{s.term(n, 0)}
		}
	case "string", "string_literal", "encapsed_string", "template_string":
		if isTruthyConditionLang(s.lang) {
			t := s.term(n, 0)
			if str, ok := unquoteSimpleString(t.raw); ok && str != "" {
				plain.name = "constant"
				plain.variant = "always_true"
				if neg {
					plain.variant = "negated"
				}
				plain.args = []term{t}
			}
		}
	case "integer", "float", "number", "integer_literal", "float_literal":
		if isTruthyConditionLang(s.lang) {
			t := s.term(n, 0)
			if isNonZeroNumber(t.raw) {
				plain.name = "constant"
				plain.variant = "always_true"
				if neg {
					plain.variant = "negated"
				}
				plain.args = []term{t}
			}
		}
	case "boolean_operator", "disjunction_expression", "conjunction_expression", "binary_expression", "binary", "comparison_operator", "equality_expression", "comparison_expression", "infix_expression":
		var operands []*node
		if lhs, rhs := field(n, "lhs"), field(n, "rhs"); lhs != nil && rhs != nil {
			operands = []*node{lhs, rhs}
		} else {
			operands = children(n)
		}
		if len(operands) != 2 {
			return plain
		}
		op := s.text(field(n, "operator"))
		if op == "" {
			op = strings.TrimSpace(s.text(field(n, "op")))
		}
		if op == "" && n.ChildCount() == 3 {
			op = s.text(n.Child(1))
		}
		a, b := s.term(operands[0], 0), s.term(operands[1], 0)
		isTrue := func(t term) bool { return t.kind == "bool" && strings.ToLower(t.raw) == "true" }
		if (op == "or" || op == "||") && (isTrue(a) || isTrue(b)) {
			plain.name = "constant"
			plain.variant = "always_true"
			if neg {
				plain.variant = "negated"
			}
			plain.args = []term{s.term(n, 0)}
			return plain
		}
		if (op == "and" || op == "&&") && isTrue(a) && isTrue(b) {
			plain.name = "constant"
			plain.variant = "always_true"
			if neg {
				plain.variant = "negated"
			}
			plain.args = []term{s.term(n, 0)}
			return plain
		}
		switch {
		case op == "<" || op == ">" || op == "<=" || op == ">=":
			plain.name = map[string]string{"<": "lt", ">": "gt", "<=": "le", ">=": "ge"}[op]
			if neg {
				plain.name = map[string]string{"lt": "ge", "le": "gt", "ge": "lt", "gt": "le"}[plain.name]
			}
			plain.args = []term{a, b}
		case op == "not in" || op == "in":
			plain.name = "contains"
			if (op == "not in") != neg {
				plain.name = "excludes"
			}
			plain.args = []term{b, a}
		case op == "instanceof":
			return typeCheck(a, b, neg)
		case op == "==" || op == "===" || op == "!=" || op == "!==" || op == "is" || op == "is not":
			negative := (op == "!=" || op == "!==" || op == "is not") != neg
			if c, ok := s.projectedType(operands[0], operands[1], negative); ok {
				return c
			}
			plain.name = "equal"
			if negative {
				plain.name = "not_equal"
			}
			if (op == "is" || op == "is not") && a.kind != "null" && b.kind != "null" {
				plain.name = "identity"
				if negative {
					plain.name = "nonidentity"
				}
			}
			if op == "===" || op == "!==" {
				plain.variant = "reference"
			}
			plain.args = []term{a, b}
			if negative {
				plain.nullExclusion()
			}
		}
	case "instanceof_expression":
		return typeCheck(s.term(field(n, "left"), 0), s.term(field(n, "right"), 0), neg)
	case "check_expression":
		return typeCheck(s.term(field(n, "target"), 0), s.term(field(n, "name"), 0), neg)
	case "is_expression":
		isNeg := neg
		for i := uint(0); i < n.ChildCount(); i++ {
			c := n.Child(i)
			if !c.IsNamed() && s.text(c) == "!is" {
				isNeg = !isNeg
				break
			}
		}
		return typeCheck(s.term(field(n, "left"), 0), s.term(field(n, "right"), 0), isNeg)
	case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
		v := s.term(n, 0)
		if s.adapter.predicateCall != nil {
			if c, ok := s.adapter.predicateCall(s, n, v, neg); ok {
				return c
			}
		}
		plain.args = []term{v}
		if !neg {
			plain.name = "truthy"
		}
		if neg && v.kind == "call" {
			plain.name = "falsy"
		}
		if v.kind == "quantifier" {
			if neg {
				plain.name = "falsy"
			}
			return plain
		}
		if boundary, ok := s.textBoundary(v, neg); ok {
			return boundary
		}
		switch v.name {
		case "strings.Contains", "bytes.Contains", ".contains", ".includes":
			if len(v.args) == 2 {
				plain.name = "contains"
				if neg {
					plain.name = "excludes"
				}
				plain.args = v.args
				if v.name == "strings.Contains" {
					plain.args[0].typ = "text"
				}
				if v.name == "bytes.Contains" {
					plain.args[0].typ = "collection"
				}
			}
		}
	case "true", "false", "boolean", "boolean_literal":
		if neg {
			plain.variant = "negated"
		}
		plain.name = "constant"
		plain.args = []term{s.term(n, 0)}
	case "identifier", "simple_identifier", "variable_name", "instance_variable", "attribute", "member_expression", "field_expression", "field_access", "member_access_expression", "nullsafe_member_access_expression", "navigation_expression", "selector_expression":
		if s.lang == "kt" && kind(n) == "identifier" {
			if txt := s.text(n); txt == "true" || txt == "false" {
				if (txt == "true") != neg {
					plain.variant = "true"
				} else {
					plain.variant = "false"
				}
				plain.name = "constant"
				plain.args = []term{s.term(n, 0)}
				return plain
			}
		}
		if neg {
			plain.name = "falsy"
		}
		plain.args = []term{s.term(n, 0)}
		if !neg {
			plain.name = "truthy"
			plain.args = []term{s.term(n, 0)}
		}
	}
	if plain.name == "condition" && len(plain.args) == 0 {
		plain.args = []term{s.term(n, 0)}
	}
	return plain
}

func isTruthyConditionLang(lang string) bool {
	switch lang {
	case "py", "js", "ts", "tsx", "rb", "php":
		return true
	}
	return false
}

func unquoteSimpleString(raw string) (string, bool) {
	if len(raw) < 2 {
		return "", false
	}
	q := raw[0]
	if (q != '"' && q != '\'' && q != '`') || raw[len(raw)-1] != q {
		return "", false
	}
	body := raw[1 : len(raw)-1]
	if strings.Contains(body, "${") || strings.Contains(body, "#{") {
		return "", false
	}
	return body, true
}

// Separate conjuncts only when every operand must hold for success.
// A failure on (A || B) requires both !A and !B to pass.
func (s source) predicates(n *node, neg bool, add func(event)) {
	if kind(n) == "parenthesized_expression" || kind(n) == "parenthesized_statements" {
		s.predicates(n.NamedChild(0), neg, add)
		return
	}
	if kind(n) == "binary_expression" || kind(n) == "binary" || kind(n) == "boolean_operator" {
		op := s.text(field(n, "operator"))
		if neg && (op == "||" || op == "or") || !neg && (op == "&&" || op == "and") {
			s.predicates(field(n, "left"), neg, add)
			s.predicates(field(n, "right"), neg, add)
			return
		}
	}
	if (kind(n) == "conjunction_expression" && !neg) || (kind(n) == "disjunction_expression" && neg) {
		s.predicates(field(n, "lhs"), neg, add)
		s.predicates(field(n, "rhs"), neg, add)
		return
	}
	add(s.predicate(n, neg))
}
