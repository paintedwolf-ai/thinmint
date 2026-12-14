package analyze

import "strings"

// Framework adapters select positional operands before discarding messages.
func (s source) check(name string, args []*node) event {
	x := event{op: "check", name: "condition"}
	if len(args) == 0 {
		return x
	}
	switch name {
	case "assert", "assertTrue", "True", "ok", "debug_assert":
		return s.predicate(args[0], false)
	case "assertFalse", "False":
		return s.predicate(args[0], true)
	case "Equal", "Equalf":
		if len(args) > 1 {
			x.name = "equal"
			x.args = s.terms([]*node{args[1], args[0]}, 0)
		}
	case "toBe", "toEqual", "toStrictEqual", "assertEqual", "assert_eq", "debug_assert_eq", "equal", "strictEqual", "deepStrictEqual":
		if len(args) > 1 {
			x.name = "equal"
			x.args = s.terms(args[:2], 0)
		}
	case "Contains", "Containsf", "toContain", "toHaveTextContent", "NotContains":
		if len(args) > 1 {
			x.name = "contains"
			x.args = s.terms(args[:2], 0)
		}
	case "assertIn", "assertNotIn":
		if len(args) > 1 {
			x.name = "contains"
			x.args = s.terms([]*node{args[1], args[0]}, 0)
		}
	case "toBeDefined", "assertIsNotNone", "NotNil", "NotNilf":
		x.name = "present"
		x.args = s.terms(args[:1], 0)
	case "toBeTruthy":
		x.name = "truthy"
		x.args = s.terms(args[:1], 0)
	case "toHaveBeenCalled", "toHaveBeenCalledOnce", "toHaveBeenCalledTimes", "toHaveBeenCalledWith", "assert_called", "assert_called_once", "assert_called_with", "assert_not_called":
		x.name = "interaction"
		x.bare = name == "toHaveBeenCalled" || name == "assert_called"
		x.args = s.terms(args, 0)
	}
	if name == "NotContains" || name == "assertNotIn" {
		x.name = "excludes"
	}
	return x
}
func (s source) rustCheck(n *node, name string) event {
	// Rust exposes token trees for macro bodies. Reparse operands as an argument
	// list in the Rust grammar rather than splitting on commas.
	group := n.NamedChild(n.NamedChildCount() - 1)
	raw := s.text(group)
	if len(raw) < 2 {
		return event{op: "check", name: "condition"}
	}
	data := []byte("fn thin(){observe(" + raw[1:len(raw)-1] + ");}")
	sub := source{s.path, "rs", data}
	p := parsers{}
	defer p.close()
	tree, err := p.parse(sub)
	if err != nil {
		return event{op: "check", name: "condition"}
	}
	defer tree.Close()
	var out = event{op: "check", name: "condition"}
	if !tree.RootNode().HasError() {
		traverse(tree.RootNode(), func(c *node) bool {
			if kind(c) == "call_expression" {
				out = sub.check(name, children(field(c, "arguments")))
				return false
			}
			return true
		})
	}
	return out
}
func (s source) extract(u *unit, n, body *node) bool {
	add := func(e event) {
		e.at = location{s.path, line(n)}
		if e.expr == "" {
			e.expr = s.text(n)
		}
		u.events = append(u.events, e)
	}
	switch n.Kind() {
	case "update_expression", "inc_statement", "dec_statement":
		if arg := n.NamedChild(0); kind(arg) == "identifier" {
			add(event{op: "bind", name: s.text(arg), args: []term{{}}})
		}
	case "short_var_declaration", "assignment_statement", "assignment", "assignment_expression", "variable_declarator", "var_spec", "let_declaration", "augmented_assignment":
		l, r := field(n, "left"), field(n, "right")
		if l == nil {
			l = field(n, "name")
			if l == nil {
				l = field(n, "pattern")
			}
			r = field(n, "value")
		}
		if kind(l) == "expression_list" {
			l = l.NamedChild(0)
		}
		if kind(r) == "expression_list" {
			r = r.NamedChild(0)
		}
		if kind(l) == "identifier" && r != nil {
			direct := true
			for p := n.Parent(); p != nil && p.Id() != body.Id(); p = p.Parent() {
				switch p.Kind() {
				case "statement_list", "lexical_declaration", "variable_declaration", "expression_statement", "var_declaration":
				default:
					direct = false
				}
			}
			v := s.term(r, 0)
			if !direct || n.Kind() == "augmented_assignment" {
				v = term{}
			}
			add(event{op: "bind", name: s.text(l), args: []term{v}})
		}
	case "if_statement":
		if s.lang != "go" {
			return true
		}
		block := field(n, "consequence")
		stmts := children(block)
		if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
			stmts = children(stmts[0])
		}
		for _, stmt := range stmts {
			if kind(stmt) != "expression_statement" {
				continue
			}
			fn := field(stmt.NamedChild(0), "function")
			if kind(fn) != "selector_expression" {
				continue
			}
			switch s.text(field(fn, "field")) {
			case "Fatal", "Fatalf", "Error", "Errorf", "Fail", "FailNow":
				if s.text(field(fn, "operand")) == "t" {
					s.predicates(field(n, "condition"), true, add)
					return true
				}
			}
		}
	case "assert_statement":
		s.predicates(n.NamedChild(0), false, add)
		return false
	case "macro_invocation":
		name := s.text(field(n, "macro"))
		switch name {
		case "assert", "assert_eq", "assert_ne", "debug_assert", "debug_assert_eq", "debug_assert_ne":
			add(s.rustCheck(n, name))
		default:
			u.unknown = true
		}
		return false
	case "call", "call_expression":
		fn := field(n, "function")
		name := s.text(fn)
		args := children(field(n, "arguments"))
		if kind(fn) == "member_expression" {
			obj := field(fn, "object")
			negative := kind(obj) == "member_expression" && s.text(field(obj, "property")) == "not"
			if negative {
				obj = field(obj, "object")
			}
			if kind(obj) == "call_expression" && s.text(field(obj, "function")) == "expect" {
				observed := children(field(obj, "arguments"))
				if len(observed) > 0 {
					check := s.check(s.text(field(fn, "property")), append(observed[:1], args...))
					if negative {
						if check.name == "contains" {
							check.name = "excludes"
						} else {
							check.name = "condition"
							check.args = nil
						}
					}
					add(check)
				}
				return false
			}
		}
		prefix, method, _ := strings.Cut(name, ".")
		switch {
		case s.lang == "go" && (prefix == "assert" || prefix == "require") && len(args) > 0:
			add(s.check(method, args[1:]))
			return false
		case prefix == "self" && strings.HasPrefix(method, "assert"):
			add(s.check(method, args))
			return false
		case name == "assert" || prefix == "assert" && method != "":
			if method == "" {
				method = name
			}
			add(s.check(method, args))
			return false
		case method == "assert_called" || method == "assert_called_with" || method == "assert_not_called" || method == "assert_called_once":
			add(event{op: "check", name: "interaction", bare: method == "assert_called"})
			return false
		}
		if kind(n.Parent()) == "expression_statement" || n.Id() == body.Id() {
			switch name {
			case "t.Fatal", "t.Fatalf", "t.Error", "t.Errorf", "t.Fail", "t.FailNow", "t.Helper", "t.Parallel":
				return false
			}
			if kind(fn) == "identifier" {
				add(event{op: "call", name: name, args: s.terms(args, 0)})
			} else {
				u.unknown = true
			}
		}
	case "return_statement", "return_expression":
		if n.NamedChildCount() == 1 {
			add(event{op: "return", args: []term{s.term(n.NamedChild(0), 0)}})
		}
	case "string", "raw_string_literal", "interpreted_string_literal", "string_literal", "template_string":
		return false
	}
	return true
}
