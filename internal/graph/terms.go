package graph

import "strings"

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
		if (s.lang == "ts" || s.lang == "tsx") && n.NamedChildCount() > 0 {
			return s.term(n.NamedChild(0), d+1)
		}
	case "non_null_expression":
		if n.NamedChildCount() == 1 {
			return s.term(n.NamedChild(0), d+1)
		}
	case "await_expression", "try_expression":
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
	case "array", "array_expression", "list", "tuple", "object", "dictionary", "literal_value":
		t.kind = "collection"
		t.args = s.terms(children(n), d+1)
	case "struct_expression":
		if body := field(n, "body"); body != nil {
			t.kind = "collection"
			t.args = s.terms(children(body), d+1)
		}
	case "binary_expression", "unary_expression", "unary_operator", "not_operator", "subscript", "subscript_expression", "index_expression", "comparison_operator", "boolean_operator", "reference_expression", "list_comprehension":
		t.kind = "expression"
		t.name = s.text(field(n, "operator"))
		if kind(n) == "comparison_operator" && n.ChildCount() == 3 && t.name == "" {
			t.name = s.text(n.Child(1))
		}
		if kind(n) == "subscript" && s.lang == "py" && kind(field(n, "subscript")) == "slice" {
			t.name = "slice"
		}
		if kind(n) == "subscript_expression" {
			t.name = "index"
			t.args = s.terms([]*node{field(n, "object"), field(n, "index")}, d+1)
			break
		}
		if (kind(n) == "subscript" || kind(n) == "index_expression") && t.name == "" {
			if args := children(n); len(args) == 2 && kind(args[1]) != "range_expression" && kind(args[1]) != "slice" {
				t.name = "index"
			}
		}
		t.args = s.terms(children(n), d+1)
	case "ternary_expression":
		if s.lang == "js" || s.lang == "ts" || s.lang == "tsx" {
			choices := s.terms([]*node{field(n, "consequence"), field(n, "alternative")}, d+1)
			if choices[0].kind == "path" && choices[1].kind == "path" {
				t.kind, t.name, t.args = "path", "alternatives", choices
			}
		}
	case "selector_expression", "member_expression", "field_expression":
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
		if obj := n.NamedChild(0); kind(obj) == "identifier" {
			t.receiver = s.text(obj)
		}
	case "identifier":
		t.kind = "id"
		if s.lang == "py" && t.raw == "__file__" || (s.lang == "js" || s.lang == "ts" || s.lang == "tsx") && t.raw == "__dirname" {
			t.kind, t.name = "path", t.raw
		}
	case "attribute":
		t.kind = "member"
		t.args = []term{s.term(n.NamedChild(0), d+1)}
		t.name = s.text(n.NamedChild(n.NamedChildCount() - 1))
		if obj := n.NamedChild(0); kind(obj) == "identifier" {
			t.receiver = s.text(obj)
		}
	case "binary_operator":
		t.kind = "expression"
		t.name = s.text(field(n, "operator"))
		t.args = s.terms(children(n), d+1)
		if s.lang == "py" && s.text(field(n, "operator")) == "/" {
			t.kind, t.name = "path", "join"
			t.args = s.terms([]*node{field(n, "left"), field(n, "right")}, d+1)
		}
	case "string_literal", "string", "interpreted_string_literal", "raw_string_literal", "template_string":
		t.kind = "text"
	case "int_literal", "integer", "integer_literal", "number":
		if _, ok := ParseInt(t.raw); ok {
			t.kind = "number"
		}
	case "true", "false", "boolean_literal":
		t.kind = "bool"
	case "nil", "null", "none", "undefined":
		t.kind = "null"
	case "parenthesized_expression", "expression_list":
		if n.NamedChildCount() == 1 {
			return s.term(n.NamedChild(0), d+1)
		}
	case "slice_expression":
		if s.lang == "go" {
			t.kind, t.name = "expression", "slice"
			t.args = []term{s.term(field(n, "operand"), d+1)}
		}
	case "type_conversion_expression":
		t.kind = "call"
		t.name = s.text(field(n, "type"))
		t.args = []term{s.term(field(n, "operand"), d+1)}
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
		t.args = s.terms(children(field(n, "arguments")), d+1)
	case "call", "call_expression":
		fn := field(n, "function")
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
		if s.lang == "js" || s.lang == "ts" || s.lang == "tsx" {
			s.javascriptRead(n, fn, &t, d)
			t.iterSource, t.iterBound = s.jsMapSource(n)
			if t.receiver == "Object" && len(t.args) == 1 && t.args[0].kind == "id" && (t.name == "Object.entries" || t.name == "Object.keys" || t.name == "Object.values") {
				t.args[0].name = s.enclosingBound(n, t.args[0].raw)
			}
		}
		if s.lang == "rs" {
			t.iterSource, t.iterBound = s.rustIter(n)
		}
		if kind(fn) == "member_expression" || kind(fn) == "attribute" || kind(fn) == "field_expression" {
			obj := fn.NamedChild(0)
			method := s.text(fn.NamedChild(fn.NamedChildCount() - 1))
			if s.lang == "py" && len(t.args) == 0 && (kind(obj) == "dictionary" || kind(obj) == "string") && (method == "items" || method == "keys" || method == "values" || method == "split") {
				t.name = "." + method
				t.args = []term{s.term(obj, d+1)}
			}
			if s.lang == "py" && method == "resolve" && len(t.args) == 0 {
				t.kind, t.name = "path", "resolve"
				t.args = []term{s.term(obj, d+1)}
			}
			if s.lang == "py" && (method == "encode" || method == "decode") && len(t.args) == 0 {
				t.name = "." + method
				t.args = []term{s.term(obj, d+1)}
			}
			if s.boundaryMethod(method) && len(t.args) == 1 {
				t.name = "." + method
				t.args = append([]term{s.term(obj, d+1)}, t.args...)
			}
			switch method {
			case "strip", "lower", "upper", "casefold", "trim", "to_lowercase", "to_uppercase", "unwrap", "expect":
				if s.lang == "py" || s.lang == "rs" {
					t.name = "." + method
					t.args = append([]term{s.term(obj, d+1)}, t.args...)
				}
			case "is_err", "is_none", "len":
				if s.lang == "rs" && len(t.args) == 0 {
					t.name = "." + method
					t.receiver = ""
					t.args = []term{s.term(obj, d+1)}
				}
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
		break
	}
	if n == nil {
		return plain
	}
	switch kind(n) {
	case "binary_expression", "comparison_operator":
		operands := children(n)
		if len(operands) != 2 {
			return plain
		}
		op := s.text(field(n, "operator"))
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
	case "call", "call_expression":
		v := s.term(n, 0)
		if s.lang == "py" && v.name == "isinstance" && !s.pyShadow[v.name] && len(v.args) == 2 && positional(children(field(n, "arguments"))) {
			return typeCheck(v.args[0], v.args[1], neg)
		}
		if s.lang == "rs" {
			if typ := s.rustTypeArgument(n, "<dyn std::any::Any>::is", 1); typ != nil && len(v.args) == 1 {
				return typeCheck(v.args[0], s.typeToken(typ), neg)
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
		case "re.search", "re.match", "re.fullmatch":
			if s.lang == "py" && len(v.args) >= 2 {
				plain.name = "pattern"
				if neg {
					plain.variant = "negated"
				}
				plain.args = []term{v.args[1], v.args[0]}
			}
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
		case ".is_err", ".is_ok", ".is_some", ".is_none":
			if s.lang == "rs" && len(v.args) == 1 {
				plain.name = "variant"
				plain.variant = map[string]string{".is_some": "Some", ".is_none": "None", ".is_ok": "Ok", ".is_err": "Err"}[v.name]
				if neg {
					plain.variant = map[string]string{"Some": "None", "None": "Some", "Ok": "Err", "Err": "Ok"}[plain.variant]
				}
				plain.args = v.args
			}
		}
	case "true", "false":
		if neg {
			plain.variant = "negated"
		}
		plain.name = "constant"
		plain.args = []term{s.term(n, 0)}
	case "identifier", "attribute", "member_expression", "field_expression", "selector_expression":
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
	add(s.predicate(n, neg))
}
