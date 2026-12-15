package graph

import (
	"slices"
	"strings"
)

func unpack(n *node) []*node {
	if n == nil {
		return nil
	}
	switch kind(n) {
	case "expression_list", "pattern_list", "tuple_pattern", "array_pattern", "tuple":
		return children(n)
	}
	return []*node{n}
}

func (b *builder) block(u *unit, n *node, depth int) []event {
	if n == nil {
		return nil
	}
	b.count++
	if b.count > 20000 || depth > 96 {
		u.unknown = true
		return nil
	}
	if depth == 0 && u.test {
		if check, ok := b.capturedFailure(n); ok {
			return []event{check}
		}
	}
	at := b.span(n)
	e := event{at: at}
	var events []event
	add := func(x event) {
		if x.at.Path == "" {
			x.at = at
		}
		if x.expr == "" && x.op == "check" {
			x.expr = b.text(n)
		}
		events = append(events, x)
	}
	sub := func(n *node) []event { return b.block(u, n, depth+1) }
	switch kind(n) {
	case "comment", "line_comment", "block_comment", "string", "string_literal", "template_string", "function_definition", "function_item":
		return nil
	case "block", "statement_block", "statement_list", "expression_statement", "lexical_declaration", "variable_declaration", "var_declaration", "else_clause", "finally_clause", "except_clause", "catch_clause", "await_expression", "parenthesized_expression":
		for _, c := range children(n) {
			if b.count > 20000 {
				break
			}
			if b.goTable(c, u, events) {
				continue
			}
			probe := c
			if kind(c) == "expression_statement" {
				probe = c.NamedChild(0)
			}
			if name, body, test := b.function(probe); test && kind(probe) == "call_expression" && b.lang == "go" {
				var setup []event
				for _, x := range events {
					if x.op == "bind" {
						setup = append(setup, x)
					}
				}
				b.collect(probe, body, u.name+"/"+name, true, setup)
				continue
			}
			events = append(events, sub(c)...)
		}
		return events
	case "update_expression", "inc_statement", "dec_statement":
		e.op = "write"
		e.args = []term{b.term(n.NamedChild(0), 0)}
	case "short_var_declaration", "assignment_statement", "assignment", "assignment_expression", "variable_declarator", "var_spec", "let_declaration", "augmented_assignment":
		l, r := field(n, "left"), field(n, "right")
		if l == nil {
			l = field(n, "name")
			if l == nil {
				l = field(n, "pattern")
			}
			r = field(n, "value")
		}
		if setup, ok := b.mockAssignment(l, r, at); ok && kind(n) != "augmented_assignment" {
			if kind(n) == "variable_declarator" {
				setup.names = []string{setup.name}
			}
			b.shadow[setup.name] = true
			e = setup
			break
		}
		if kind(n) == "assignment" && kind(l) == "attribute" && kind(field(l, "object")) == "identifier" && b.text(field(l, "attribute")) == "return_value" {
			e.op = "mock"
			e.name = b.text(field(l, "object"))
			e.args = []term{b.term(r, 0)}
			break
		}
		if kind(n) == "augmented_assignment" || (kind(n) == "assignment_statement" && b.text(field(n, "operator")) != "=" && b.text(field(n, "operator")) != "") {
			e.op = "write"
			e.args = []term{b.term(l, 0)}
			break
		}
		e.op = "bind"
		e.declare = kind(n) == "short_var_declaration" || kind(n) == "variable_declarator" || kind(n) == "let_declaration" || kind(n) == "var_spec"
		for _, lhs := range unpack(l) {
			if kind(lhs) != "identifier" {
				e.op = "write"
				e.args = []term{b.term(lhs, 0), b.term(r, 0)}
				return []event{e}
			}
			name := b.text(lhs)
			e.names = append(e.names, name)
			b.shadow[name] = true
		}
		e.args = b.terms(unpack(r), 0)
		// A captured write can happen after an arbitrary call or suspension.
		if u.test {
			for _, arg := range unpack(r) {
				traverse(arg, func(c *node) bool {
					switch kind(c) {
					case "update_expression", "inc_statement", "dec_statement", "augmented_assignment", "assignment_expression", "assignment_statement":
						if c.NamedChildCount() > 0 {
							add(event{op: "invalidate", args: []term{b.term(c.NamedChild(0), 0)}})
						}
					}
					return true
				})
			}
		}
		typ := strings.TrimSpace(strings.TrimPrefix(b.text(field(n, "type")), ":"))
		if len(e.args) == 1 && (typ == "string" || typ == "str" || typ == "String") {
			e.args[0].typ = "text"
		}
	case "if_statement", "if_expression", "elif_clause":
		cond, cons, alt := field(n, "condition"), field(n, "consequence"), field(n, "alternative")
		if init := field(n, "initializer"); init != nil {
			events = append(events, sub(init)...)
		}
		if b.lang == "go" && alt == nil {
			stmts := children(cons)
			if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
				stmts = children(stmts[0])
			}
			if len(stmts) == 1 && kind(stmts[0]) == "expression_statement" {
				fn := b.text(field(stmts[0].NamedChild(0), "function"))
				switch u.testMethod(fn) {
				case "t.Fatal", "t.Fatalf", "t.Error", "t.Errorf", "t.Fail", "t.FailNow":
					b.predicates(cond, true, add)
					return events
				}
			}
		}
		e.op = "if"
		e.args = []term{b.term(cond, 0)}
		e.body = sub(cons)
		e.other = sub(alt)
	case "for_statement", "for_in_statement", "for_expression", "while_statement", "while_expression":
		e.op = "loop"
		left, right := field(n, "left"), field(n, "right")
		if b.lang == "go" && n.NamedChildCount() > 0 && kind(n.NamedChild(0)) == "range_clause" {
			r := n.NamedChild(0)
			left, right = field(r, "left"), field(r, "right")
		}
		if b.lang == "rs" {
			left, right = field(n, "pattern"), field(n, "value")
		}
		if b.itemIteration(n, left) {
			e.expr = "items"
		}
		names := unpack(left)
		if len(names) > 0 {
			e.name = b.text(names[len(names)-1])
		}
		if right == nil {
			e.variant = "unknown"
		}
		input := b.term(right, 0)
		if input.kind == "id" && (b.lang == "js" || b.lang == "ts" || b.lang == "tsx") {
			input.name = b.enclosingBound(n, input.raw)
		}
		e.args = []term{input}
		e.body = sub(field(n, "body"))
	case "try_statement":
		e.op = "try"
		e.body = sub(field(n, "body"))
		for _, c := range children(n) {
			switch kind(c) {
			case "except_clause", "catch_clause":
				if kind(c) == "except_clause" && c.NamedChildCount() > 1 && !slices.Contains([]string{"AssertionError", "Exception", "BaseException"}, b.text(c.NamedChild(0))) {
					e.variant = "unknown"
				}
				e.other = sub(c)
				e.name = "catch"
			case "finally_clause":
				e.cleanup = sub(c)
			}
		}
	case "with_statement":
		if check, ok := b.broadContext(n); ok {
			add(check)
			return events
		}
		if n.NamedChildCount() > 0 {
			traverse(n.NamedChild(0), func(c *node) bool {
				fn := b.text(field(c, "function"))
				if fn == "pytest.raises" || fn == "self.assertRaises" {
					add(event{op: "check", name: "throws", expr: b.text(c)})
					return false
				}
				return true
			})
		}
		return append(events, sub(field(n, "body"))...)
	case "defer_statement":
		e.op = "defer"
		e.body = sub(n.NamedChild(0))
	case "break_statement", "break_expression":
		e.op = "break"
	case "continue_statement", "continue_expression":
		e.op = "continue"
	case "return_statement", "return_expression":
		e.op = "return"
		e.args = b.terms(children(n), 0)
		if len(e.args) == 1 && kind(n.NamedChild(0)) == "expression_list" {
			e.args = b.terms(children(n.NamedChild(0)), 0)
		}
	case "raise_statement", "throw_statement":
		e.op = "throw"
	case "assert_statement":
		b.predicates(n.NamedChild(0), false, add)
		return events
	case "macro_invocation":
		name := b.text(field(n, "macro"))
		switch name {
		case "assert", "assert_eq", "assert_ne", "debug_assert", "debug_assert_eq", "debug_assert_ne":
			add(b.rustCheck(n, name))
			return events
		case "panic", "unreachable":
			e.op = "throw"
		default:
			e.op = "unknown"
			e.name = "macro expansion"
		}
	case "call", "call_expression":
		fn := field(n, "function")
		name := b.text(fn)
		if title, body, test := b.function(n); test {
			b.collect(n, body, u.name+"/"+title, true, nil)
			return nil
		}
		if base, method, ok := strings.Cut(name, "."); ok && base != "" && base == u.testingParam && (method == "Parallel" || method == "Setenv") {
			args := children(field(n, "arguments"))
			if method == "Parallel" && len(args) == 0 || method == "Setenv" && len(args) == 2 {
				add(event{op: "framework", name: name, args: b.terms(args, 0)})
				return events
			}
		}
		switch u.testMethod(name) {
		case "t.Skip", "t.Skipf", "t.SkipNow", "pytest.skip", "self.skipTest":
			u.skipped = true
			e.op = "skip"
			break
		case "t.Fatal", "t.Fatalf", "t.Error", "t.Errorf", "t.Fail", "t.FailNow", "assert.fail":
			e.op = "fail"
		case "panic":
			e.op = "throw"
		case "t.Helper":
			return nil
		case "t.Cleanup":
			e.op = "defer"
			a := field(n, "arguments")
			if a != nil && a.NamedChildCount() > 0 {
				e.body = sub(field(a.NamedChild(0), "body"))
			}
		default:
			base, _, _ := strings.Cut(name, ".")
			if (b.shadow[base] && (base == "assert" || base == "require")) || (b.shadow["expect"] && strings.HasPrefix(name, "expect(")) {
				e.op = "unknown"
				e.name = "shadowed matcher"
				break
			}
			if !b.call(n, add) {
				return events
			}
			if (b.lang == "js" || b.lang == "ts" || b.lang == "tsx") && kind(fn) == "member_expression" && kind(field(fn, "object")) == "identifier" && (b.text(field(fn, "property")) == "mockReturnValue" || b.text(field(fn, "property")) == "mockResolvedValue") {
				e.variant = b.text(field(fn, "property"))
				e.op = "mock"
				e.name = b.text(field(fn, "object"))
				e.args = b.terms(children(field(n, "arguments")), 0)
				break
			}
			e.op = "eval"
			e.args = []term{b.term(n, 0)}
		}
	case "switch_statement", "expression_switch_statement", "type_switch_statement", "match_expression", "select_statement", "go_statement":
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	default:
		return nil
	}
	add(e)
	return events
}
