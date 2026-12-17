package graph

import (
	"strconv"
	"strings"
)

func trim(v string) string { return strings.Trim(strings.TrimSpace(v), "'\x22\x60") }
func children(n *node) []*node {
	var out []*node
	if n != nil {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			switch kind(c) {
			case "comment", "line_comment", "block_comment":
				continue
			}
			out = append(out, c)
		}
	}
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
	case "range_expression":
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
			return s.term(expr, d+1)
		}
		t.kind = "call"
		t.name = map[string]string{"await_expression": "await", "try_expression": "?"}[kind(n)]
		t.args = s.terms(children(n), d+1)
	case "pair", "keyed_element", "field_initializer":
		t.kind = "pair"
		t.args = s.terms(children(n), d+1)
		if len(t.args) > 0 {
			t.name = trim(t.args[0].raw)
		}
	case "literal_element":
		if n.NamedChildCount() == 1 {
			return s.term(n.NamedChild(0), d+1)
		}
	case "composite_literal":
		if typ := field(n, "type"); kind(typ) == "array_type" {
			t.name = s.text(field(typ, "length"))
		}
		if body := field(n, "body"); body != nil {
			t.kind = "collection"
			t.args = s.terms(children(body), d+1)
		}
	case "array", "array_expression", "array_initializer", "array_literal", "list", "tuple", "tuple_expression", "object", "dictionary", "dictionary_literal", "literal_value":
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
		t.name = "new " + s.text(field(n, "type"))
		t.args = s.terms(children(field(n, "arguments")), d+1)
	case "struct_expression":
		if body := field(n, "body"); body != nil {
			t.kind = "collection"
			t.args = s.terms(children(body), d+1)
		}
	case "binary_expression", "unary_expression", "unary_operator", "not_operator", "subscript", "subscript_expression", "index_expression", "array_access", "comparison_operator", "boolean_operator", "reference_expression", "list_comprehension", "equality_expression", "comparison_expression", "infix_expression", "conjunction_expression", "disjunction_expression", "prefix_expression", "additive_expression", "multiplicative_expression":
		t.kind = "expression"
		t.name = s.text(field(n, "operator"))
		if t.name == "" {
			t.name = s.text(field(n, "op"))
		}
		if t.name == "" {
			t.name = s.text(field(n, "operation"))
		}
		if kind(n) == "comparison_operator" && n.ChildCount() == 3 && t.name == "" {
			t.name = s.text(n.Child(1))
		}
		if s.adapter.isSliceSubscript != nil && s.adapter.isSliceSubscript(n) {
			t.name = "slice"
		}
		if kind(n) == "subscript_expression" {
			t.name = "index"
			t.args = s.terms([]*node{field(n, "object"), field(n, "index")}, d+1)
			break
		}
		if kind(n) == "array_access" {
			t.name = "index"
			t.args = s.terms([]*node{field(n, "array"), field(n, "index")}, d+1)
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
	case "ternary_expression":
		if s.adapter.ternaryPath != nil {
			if p, ok := s.adapter.ternaryPath(s, n, d); ok {
				return p
			}
		}
	case "selector_expression", "member_expression", "field_expression", "field_access":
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
		if obj := n.NamedChild(0); kind(obj) == "identifier" || kind(obj) == "this" {
			t.receiver = s.text(obj)
			if s.receiver != "" && s.targetReceiver != "" && t.receiver == s.receiver && s.receiver != s.targetReceiver && t.name != "" {
				t.receiver = s.targetReceiver
				t.raw = s.targetReceiver + "." + t.name
				if len(t.args) == 1 {
					t.args[0].raw = s.targetReceiver
				}
			}
		}
	case "navigation_expression":
		target := field(n, "target")
		suf := field(n, "suffix")
		if target == nil || suf == nil {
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
	case "self_expression":
		t.kind = "id"
		t.raw = "self"
	case "identifier", "simple_identifier":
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
	case "string_literal", "string", "interpreted_string_literal", "raw_string_literal", "template_string", "line_string_literal", "multi_line_string_literal":
		t.kind = "text"
	case "int_literal", "integer", "integer_literal", "decimal_integer_literal", "number":
		cleaned := strings.ReplaceAll(strings.TrimRight(t.raw, "lL"), "_", "")
		if _, err := strconv.ParseInt(cleaned, 10, 64); err == nil {
			t.kind = "number"
		}
	case "true", "false", "boolean_literal":
		t.kind = "bool"
	case "nil", "nil_literal", "null", "null_literal", "none", "undefined":
		t.kind = "null"
	case "parenthesized_expression", "expression_list":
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
func (s source) predicate(n *node, neg bool) event {
	plain := event{op: "check", name: "condition"}
	if n == nil {
		return plain
	}
	plain.expr = s.text(n)
	for n != nil {
		if kind(n) == "parenthesized_expression" {
			n = n.NamedChild(0)
			continue
		}
		if kind(n) == "unary_expression" || kind(n) == "unary_operator" || kind(n) == "not_operator" {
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
	case "binary_expression", "comparison_operator", "equality_expression", "comparison_expression", "infix_expression":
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
	case "call", "call_expression", "method_invocation":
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
	case "true", "false", "boolean_literal":
		if neg {
			plain.variant = "negated"
		}
		plain.name = "constant"
		plain.args = []term{s.term(n, 0)}
	case "identifier", "simple_identifier", "attribute", "member_expression", "field_expression", "field_access", "selector_expression", "navigation_expression":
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

// Separate conjuncts only when every operand must hold for success.
// A failure on (A || B) requires both !A and !B to pass.
func (s source) predicates(n *node, neg bool, add func(event)) {
	if kind(n) == "parenthesized_expression" {
		s.predicates(n.NamedChild(0), neg, add)
		return
	}
	if kind(n) == "binary_expression" || kind(n) == "boolean_operator" {
		op := s.text(field(n, "operator"))
		if neg && op == "||" || !neg && (op == "&&" || op == "and") {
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
