package graph

import "strings"

func typeCheck(subject, target term, negative bool) event {
	e := event{op: "check", name: "type", args: []term{subject, target}}
	if negative {
		e.variant = "negated"
	}
	return e
}

func (s source) typeToken(n *node) term {
	return term{kind: "type", raw: s.text(n), at: s.span(n)}
}

// Preserve the operand of the projection. The type token is evidence,
// never a second observation of the tested operation.
func (s source) projectedType(a, b *node, negative bool) (event, bool) {
	for _, pair := range [][2]*node{{a, b}, {b, a}} {
		x, y := pair[0], pair[1]
		fn := s.text(field(x, "function"))

		switch s.lang {
		case "py":
			if fn != "type" || s.pyShadow[fn] {
				continue
			}
			if args := children(field(x, "arguments")); len(args) == 1 && positional(args) {
				return typeCheck(s.term(args[0], 0), s.term(y, 0), negative), true
			}
		case "js", "ts", "tsx":
			if kind(x) == "unary_expression" && s.text(field(x, "operator")) == "typeof" && kind(y) == "string" {
				return typeCheck(s.term(field(x, "argument"), 0), s.term(y, 0), negative), true
			}
		case "rs":
			if strings.TrimPrefix(fn, "::") != "std::any::Any::type_id" {
				continue
			}
			if args := children(field(x, "arguments")); len(args) == 1 {
				if typ := s.rustTypeArgument(y, "std::any::TypeId::of", 0); typ != nil {
					return typeCheck(s.term(args[0], 0), s.typeToken(typ), negative), true
				}
			}
		}
	}
	return event{}, false
}

func positional(args []*node) bool {
	for _, arg := range args {
		switch kind(arg) {
		case "keyword_argument", "list_splat", "dictionary_splat", "spread_element":
			return false
		}
	}
	return true
}

func (s source) rustTypeArgument(n *node, path string, arity int) *node {
	fn := field(n, "function")
	if kind(fn) != "generic_function" || strings.TrimPrefix(s.text(field(fn, "function")), "::") != path || len(children(field(n, "arguments"))) != arity {
		return nil
	}
	types := children(field(fn, "type_arguments"))
	if len(types) != 1 {
		return nil
	}
	return types[0]
}

func (s source) goTypeGuard(init, cond *node) (event, bool) {
	if kind(init) != "short_var_declaration" {
		return event{}, false
	}
	lhs, rhs := children(field(init, "left")), children(field(init, "right"))
	if len(lhs) != 2 || s.text(lhs[0]) != "_" || len(rhs) != 1 || kind(rhs[0]) != "type_assertion_expression" {
		return event{}, false
	}
	neg := true
	if kind(cond) == "unary_expression" && s.text(field(cond, "operator")) == "!" {
		neg = false
		cond = field(cond, "operand")
	}
	if kind(cond) != "identifier" || s.text(lhs[1]) != s.text(cond) {
		return event{}, false
	}
	return typeCheck(s.term(field(rhs[0], "operand"), 0), s.typeToken(field(rhs[0], "type")), neg), true
}

func (e *event) nullExclusion() {
	if len(e.args) != 2 {
		return
	}
	for i, a := range e.args {
		if a.kind == "null" {
			e.name, e.variant = "present", ""
			if a.raw == "undefined" {
				e.variant = "defined"
			}
			e.args = []term{e.args[1-i]}
			return
		}
	}
}

// The failure branch negates the predicate, so !DeepEqual means equality.
func (b *builder) goComparison(cond *node) (event, bool) {
	n := cond
	equal := false
	for kind(n) == "parenthesized_expression" || kind(n) == "unary_expression" && b.text(field(n, "operator")) == "!" {
		if kind(n) == "unary_expression" {
			equal = !equal
		}
		n = n.NamedChild(0)
	}
	if kind(n) != "call_expression" {
		return event{}, false
	}
	alias, method, _ := strings.Cut(b.text(field(n, "function")), ".")
	if method != "DeepEqual" || b.goPackages[alias] != "reflect" || b.shadow[alias] {
		return event{}, false
	}
	args := children(field(n, "arguments"))
	if len(args) != 2 {
		return event{}, false
	}
	name := "not_equal"
	if equal {
		name = "equal"
	}
	return event{op: "check", name: name, expr: b.text(cond), args: b.terms(args, 0)}, true
}
