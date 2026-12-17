package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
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
	if depth == 0 && u.test && b.adapter.capturedFailure != nil {
		if check, ok := b.adapter.capturedFailure(b, n); ok {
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
	case "block", "statement_block", "statement_list", "statements", "function_body", "lambda_literal", "expression_statement", "lexical_declaration", "variable_declaration", "var_declaration", "local_variable_declaration", "else_clause", "finally_clause", "except_clause", "catch_clause", "await_expression", "try_expression", "parenthesized_expression":
		for _, c := range children(n) {
			if b.count > 20000 {
				break
			}
			if b.adapter.tableLoop != nil && b.adapter.tableLoop(b, c, u, events) {
				continue
			}
			probe := c
			if kind(c) == "expression_statement" {
				probe = c.NamedChild(0)
			}
			if b.adapter.subtestInBlock {
				if name, body, test := b.function(probe); test && kind(probe) == "call_expression" {
					var setup []event
					for _, x := range events {
						if x.op == "bind" {
							setup = append(setup, x)
						}
					}
					b.collect(probe, body, u.name+"/"+name, true, setup)
					continue
				}
			}
			events = append(events, sub(c)...)
		}
		return events
	case "update_expression", "inc_statement", "dec_statement":
		e.op = "write"
		e.args = []term{b.term(n.NamedChild(0), 0)}
	case "const_item", "short_var_declaration", "assignment_statement", "assignment", "assignment_expression", "variable_declarator", "var_spec", "let_declaration", "property_declaration", "augmented_assignment":
		l, r := field(n, "left"), field(n, "right")
		if l == nil {
			l = field(n, "name")
			if l == nil {
				l = field(n, "pattern")
			}
			r = field(n, "value")
		}
		if l == nil {
			l = field(n, "target")
			r = field(n, "result")
			if kind(l) == "directly_assignable_expression" && l.NamedChildCount() == 1 {
				l = l.NamedChild(0)
			}
		}
		if kind(l) == "pattern" {
			if id := field(l, "bound_identifier"); id != nil {
				l = id
			}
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
		if kind(n) == "augmented_assignment" || ((kind(n) == "assignment_statement" || kind(n) == "assignment_expression" || kind(n) == "assignment") && b.text(field(n, "operator")) != "=" && b.text(field(n, "operator")) != "") {
			e.op = "write"
			e.args = []term{b.term(l, 0)}
			break
		}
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
		if kind(n) == "variable_declarator" && kind(l) == "object_pattern" {
			b.webObjectPattern(l, r, add)
			return events
		}
		if b.swiftImports != nil && r != nil {
			if unwrapped, ok := b.swiftUnwrapRHS(u, r, add); ok {
				r = unwrapped
			}
		}
		e.op = "bind"
		e.declare = kind(n) == "const_item" || kind(n) == "short_var_declaration" || kind(n) == "variable_declarator" || kind(n) == "let_declaration" || kind(n) == "var_spec" || kind(n) == "property_declaration"
		for _, lhs := range unpack(l) {
			if kind(lhs) == "identifier" || kind(lhs) == "simple_identifier" {
				name := b.text(lhs)
				if !e.declare && b.targetReceiver != "" && b.classFields[name] && !b.shadow[name] {
					e.names = append(e.names, b.targetReceiver+"."+name)
					continue
				}
				if u.handle() != "" && name == u.handle() {
					u.rebound = true
				}
				e.names = append(e.names, name)
				b.shadow[name] = true
				continue
			}
			if b.receiver != "" && b.targetReceiver != "" {
				if lt := b.term(lhs, 0); lt.kind == "member" && lt.receiver == b.targetReceiver && lt.name != "" {
					e.names = append(e.names, lt.raw)
					continue
				}
			}
			e.op = "write"
			e.args = []term{b.term(lhs, 0), b.term(r, 0)}
			return []event{e}
		}
		e.args = b.terms(unpack(r), 0)
		if u.test && b.bindings != nil && b.bindings.web != nil && kind(r) == "call_expression" {
			if b.webRole(field(r, "function"), 0) == "render" && len(e.names) == 1 {
				add(e)
				add(event{op: "bind", declare: true, names: []string{renderedView}, args: []term{b.term(l, 0)}})
				return events
			}
			if match, ok := b.webExpect(r); ok && match.op == "unknown" {
				add(match)
			}
		}
		typ := strings.TrimSpace(strings.TrimPrefix(b.text(field(n, "type")), ":"))
		if len(e.args) == 1 && (typ == "string" || typ == "str" || typ == "String") {
			e.args[0].typ = "text"
		}
	case "if_statement", "if_expression", "elif_clause":
		cond, cons, alt := field(n, "condition"), field(n, "consequence"), field(n, "alternative")
		init := field(n, "initializer")
		if cons == nil {
			// Swift if_statement uses positional statements/else/if_statement children.
			seenElse := false
			for _, c := range children(n) {
				if kind(c) == "else" {
					seenElse = true
					continue
				}
				if kind(c) == "statements" || (seenElse && kind(c) == "if_statement") {
					if !seenElse && cons == nil {
						cons = c
					} else if alt == nil {
						alt = c
					}
				}
			}
		}
		if b.adapter.lowerIfGuard != nil && b.adapter.lowerIfGuard(b, u, init, cond, cons, alt, sub, add) {
			return events
		}
		if init != nil {
			events = append(events, sub(init)...)
		}
		e.op = "if"
		e.args = []term{b.term(cond, 0)}
		e.body = sub(cons)
		e.other = sub(alt)
		if b.adapter.lowerIfCond != nil {
			b.adapter.lowerIfCond(b, u, cond, add, &e.other)
		}
	case "guard_statement":
		var cond *node
		var boundID string
		var elseBody *node
		seenElse := false
		for _, c := range children(n) {
			if kind(c) == "else" {
				seenElse = true
				continue
			}
			if seenElse {
				if kind(c) == "statements" {
					elseBody = c
				}
				continue
			}
			switch kind(c) {
			case "value_binding_pattern":
				continue
			case "simple_identifier":
				if boundID == "" && field(n, "bound_identifier") != nil && c.Id() == field(n, "bound_identifier").Id() {
					boundID = b.text(c)
					continue
				}
			}
			if cond == nil {
				cond = c
			}
		}
		e.op = "if"
		e.args = []term{b.term(cond, 0)}
		if boundID != "" && cond != nil {
			b.shadow[boundID] = true
			e.body = []event{{op: "bind", declare: true, at: at, names: []string{boundID}, args: []term{b.term(cond, 0)}}}
		}
		e.other = sub(elseBody)
	case "for_statement", "for_in_statement", "enhanced_for_statement", "for_expression", "while_statement", "while_expression", "repeat_while_statement":
		if kind(n) == "for_statement" {
			for i := uint(0); i < n.ChildCount(); i++ {
				c := n.Child(i)
				if !c.IsNamed() && b.text(c) == "await" {
					add(event{op: "unknown", at: at, name: "async sequence"})
					break
				}
			}
		}
		e.op = "loop"
		var left, right *node
		if b.adapter.loopParts != nil {
			left, right = b.adapter.loopParts(b, n)
		} else {
			left, right = field(n, "left"), field(n, "right")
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
		if b.adapter.enrichLoopInput != nil {
			b.adapter.enrichLoopInput(b, n, right, &input)
		}
		e.args = []term{input}
		loopBody := field(n, "body")
		if loopBody == nil {
			for _, c := range children(n) {
				if kind(c) == "statements" {
					loopBody = c
					break
				}
			}
		}
		e.body = sub(loopBody)
	case "do_statement":
		e.op = "try"
		for _, c := range children(n) {
			switch kind(c) {
			case "statements":
				if e.body == nil {
					e.body = sub(c)
				}
			case "catch_block":
				e.name = "catch"
				for _, cc := range children(c) {
					if kind(cc) == "statements" {
						e.other = append(e.other, sub(cc)...)
					}
				}
			}
		}
	case "try_statement", "try_with_resources_statement":
		if res := field(n, "resources"); res != nil {
			for _, c := range children(res) {
				if kind(c) == "resource" {
					if name := field(c, "name"); kind(name) == "identifier" {
						id := b.text(name)
						b.shadow[id] = true
						add(event{op: "bind", declare: true, at: b.span(c), names: []string{id}, args: []term{b.term(field(c, "value"), 0)}})
					} else if val := field(c, "value"); val != nil {
						add(event{op: "eval", at: b.span(c), args: []term{b.term(val, 0)}})
					}
				}
			}
		}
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
		if b.adapter.broadContext != nil {
			if check, ok := b.adapter.broadContext(b, n); ok {
				add(check)
				return events
			}
		}
		if n.NamedChildCount() > 0 {
			traverse(n.NamedChild(0), func(c *node) bool {
				fn := b.text(field(c, "function"))
				if b.expectedFailure(fn) {
					add(event{op: "check", name: "throws", expr: b.text(c)})
					return false
				}
				return true
			})
		}
		// An unknown manager may bind the iterator and suppress errors on exit.
		if len(events) == 0 || n.NamedChildCount() == 0 || len(children(n.NamedChild(0))) != 1 {
			add(event{op: "unknown", name: "context manager"})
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
		if u.test && b.bindings != nil && b.bindings.web != nil && n.NamedChildCount() == 1 {
			result := n.NamedChild(0)
			for kind(result) == "await_expression" || kind(result) == "parenthesized_expression" {
				result = result.NamedChild(0)
			}
			if check, ok := b.webExpect(result); ok {
				add(check)
				add(event{op: "return"})
				return events
			}
		}
		e.op = "return"
		e.args = b.terms(children(n), 0)
		if len(e.args) == 1 && kind(n.NamedChild(0)) == "expression_list" {
			e.args = b.terms(children(n.NamedChild(0)), 0)
		}
	case "raise_statement", "throw_statement":
		e.op = "throw"
	case "control_transfer_statement":
		kw := ""
		if n.ChildCount() > 0 {
			kw = b.text(n.Child(0))
		}
		switch kw {
		case "return":
			e.op = "return"
			e.args = b.terms(children(n), 0)
		case "throw":
			e.op = "throw"
		case "break":
			e.op = "break"
		case "continue":
			e.op = "continue"
		default:
			return nil
		}
	case "assert_statement":
		if chain, ok := b.comparisonChain(n.NamedChild(0)); ok {
			add(chain)
			return events
		}
		b.predicates(n.NamedChild(0), false, add)
		return events
	case "macro_invocation":
		if b.adapter.lowerCall != nil && b.adapter.lowerCall(b, u, n, add) {
			return events
		}
		name := b.text(field(n, "macro"))
		if w, found := b.wrappers[name]; found {
			if w.target != "" && w.end <= n.StartByte() {
				if _, shadowed := b.wrappers[w.target]; !shadowed {
					e, _ := b.macro(w.target)
					add(b.rustOperands(n, e, w.arity))
					return events
				}
			}
			return []event{{at: at, op: "unknown", name: "macro expansion"}}
		}
		if entry, ok := b.macro(name); ok && entry.Effect == fw.Check {
			c := b.rustCheck(n, entry)
			if _, shadowed := b.wrappers["matches"]; shadowed && c.name == "variant" {
				c = event{op: "unknown", name: "macro expansion"}
			}
			add(c)
			return events
		}
		switch name {
		case "panic", "unreachable":
			e.op = "throw"
		default:
			e.op = "unknown"
			e.name = "macro expansion"
		}
	case "call", "call_expression":
		if b.adapter.lowerCall != nil && b.adapter.lowerCall(b, u, n, add) {
			return events
		}
		fn := field(n, "function")
		name := b.text(fn)
		if b.bindings != nil && b.bindings.web != nil {
			if check, ok := b.tapeCall(n); ok {
				add(check)
				return events
			}
			if check, ok := b.webExpect(n); ok {
				add(check)
				return events
			}
			if b.webRole(fn, 0) == "render" {
				add(event{op: "bind", declare: true, names: []string{renderedView}, args: []term{b.term(n, 0)}})
				return events
			}
		}

		if b.adapter.importedCall != nil {
			if check, ok := b.adapter.importedCall(b, u, n, name); ok {
				if check.op != "" {
					add(check)
				}
				return events
			}
		}
		if title, body, test := b.function(n); test {
			b.collect(n, body, u.name+"/"+title, true, nil)
			return nil
		}
		if base, method, ok := strings.Cut(name, "."); ok && base != "" && base == u.testingParam {
			args := children(field(n, "arguments"))
			if entry, ok := b.handleMethod(method); ok && entry.Effect == fw.ScopedState && (entry.Arity < 0 || entry.Arity == len(args)) {
				add(event{op: "framework", name: name, args: b.terms(args, 0)})
				return events
			}
		}
		entry, _ := b.named(u, name)
		switch {
		case entry.Effect == fw.Skip:
			u.skipped = true
			e.op = "skip"
		case entry.Effect == fw.Failure && !entry.Fatal:
			e.op = "nonfatal"
		case entry.Effect == fw.Failure:
			e.op = "fail"
		case u.testMethod(name) == "panic":
			e.op = "throw"
		case entry.Effect == fw.None:
			return nil
		case entry.Effect == fw.Teardown:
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
			if b.adapter.mockCall != nil {
				if mockEv, ok := b.adapter.mockCall(b, n, fn); ok {
					mockEv.at = at
					e = mockEv
					break
				}
			}
			e.op = "eval"
			e.args = []term{b.term(n, 0)}
		}
	case "method_invocation":
		if b.adapter.lowerCall != nil && b.adapter.lowerCall(b, u, n, add) {
			return events
		}
		if b.adapter.mockCall != nil {
			if mockEv, ok := b.adapter.mockCall(b, n, field(n, "name")); ok {
				mockEv.at = at
				e = mockEv
				break
			}
		}
		e.op = "eval"
		e.args = []term{b.term(n, 0)}
	case "switch_statement", "switch_expression", "expression_switch_statement", "type_switch_statement", "match_expression", "select_statement", "go_statement":
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	default:
		return nil
	}
	add(e)
	return events
}
