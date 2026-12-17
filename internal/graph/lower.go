package graph

import (
	"fmt"
	"slices"
	"strconv"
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
	case "const_item", "short_var_declaration", "assignment_statement", "assignment", "assignment_expression", "variable_declarator", "var_spec", "let_declaration", "augmented_assignment":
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
		e.op = "bind"
		e.declare = kind(n) == "const_item" || kind(n) == "short_var_declaration" || kind(n) == "variable_declarator" || kind(n) == "let_declaration" || kind(n) == "var_spec"
		for _, lhs := range unpack(l) {
			if kind(lhs) != "identifier" {
				e.op = "write"
				e.args = []term{b.term(lhs, 0), b.term(r, 0)}
				return []event{e}
			}
			name := b.text(lhs)
			if b.lang == "go" && name == u.handle() {
				u.rebound = true
			}
			e.names = append(e.names, name)
			b.shadow[name] = true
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
		if b.lang == "go" && alt == nil {
			stmts := children(cons)
			if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
				stmts = children(stmts[0])
			}
			if len(stmts) == 1 && kind(stmts[0]) == "expression_statement" {
				fn := b.text(field(stmts[0].NamedChild(0), "function"))
				if entry, ok := b.named(u, fn); ok && entry.Effect == fw.Failure {
					if guard, ok := b.goTypeGuard(init, cond); ok {
						add(guard)
						return events
					}
					if init != nil {
						events = append(events, sub(init)...)
					}
					if check, ok := b.goComparison(cond); ok {
						add(check)
					} else {
						b.predicates(cond, true, add)
					}
					return events
				}
			}
		}
		if init != nil {
			events = append(events, sub(init)...)
		}
		e.op = "if"
		e.args = []term{b.term(cond, 0)}
		e.body = sub(cons)
		e.other = sub(alt)
		// A Testify assertion used as a condition checks before it branches,
		// and its false branch has already failed the test.
		if b.lang == "go" && kind(cond) == "call_expression" {
			if check, ok := b.goImported(u, cond, b.text(field(cond, "function"))); ok && check.op == "check" {
				add(check)
				failure := event{op: "nonfatal", at: b.span(cond)}
				if check.fatal {
					failure.op = "fail"
				}
				e.other = append([]event{failure}, e.other...)
			}
		}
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
				if kind(c) == "except_clause" {
					if c.NamedChildCount() > 1 {
						first := c.NamedChild(0)
						typ := b.text(first)
						if kind(first) == "as_pattern" && first.NamedChildCount() >= 2 {
							typ = b.text(first.NamedChild(0))
							e.expr = b.text(first.NamedChild(1))
						}
						if !slices.Contains([]string{"AssertionError", "Exception", "BaseException"}, typ) {
							e.variant = "unknown"
						}
					}
				} else if param := field(c, "parameter"); param != nil {
					e.expr = b.text(param)
				}
				e.other = sub(c)
				e.name = "catch"
			case "finally_clause":
				e.cleanup = sub(c)
			}
		}
	case "with_statement":
		return b.lowerWith(u, n, at, sub)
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
	case "yield":
		if b.lang == "py" {
			e.op = "yield"
		}
	case "raise_statement", "throw_statement":
		e.op = "throw"
		e.args = b.terms(children(n), 0)
	case "assert_statement":
		if chain, ok := b.comparisonChain(n.NamedChild(0)); ok {
			add(chain)
			return events
		}
		b.predicates(n.NamedChild(0), false, add)
		return events
	case "macro_invocation":
		name := b.text(field(n, "macro"))
		unknownMacro := func(crateLocal string) []event {
			if args, ok := b.rustMacroArgs(n); ok {
				return []event{{at: at, op: "eval", expr: b.text(n), name: crateLocal, args: []term{{at: at, kind: "call", raw: b.text(n), name: name + "!", args: args}}}}
			}
			return []event{{at: at, op: "unknown", name: "macro expansion"}}
		}
		applyMacro := func(entry fw.Entry, arity int) []event {
			switch entry.Effect {
			case fw.Check:
				c := b.rustOperands(n, entry, arity)
				if _, shadowed := b.wrappers["matches"]; shadowed && entry.Kind == "predicate" && c.name == "variant" {
					return unknownMacro("")
				}
				add(c)
				return events
			case fw.Output:
				if args, ok := b.rustMacroArgs(n); ok && (arity == 0 || len(args) == arity) {
					add(event{at: at, op: "output", args: args})
					return events
				}
				return []event{{at: at, op: "unknown", name: "macro expansion"}}
			case fw.Failure:
				if entry.Fatal {
					add(event{at: at, op: "throw"})
				} else {
					add(event{at: at, op: "nonfatal"})
				}
				return events
			}
			return unknownMacro("")
		}
		if w, found := b.wrappers[name]; found && !strings.Contains(name, "::") {
			if w.target != "" && w.end <= n.StartByte() {
				if _, shadowed := b.wrappers[w.target]; !shadowed {
					if entry, ok := b.macro(w.target); ok {
						return applyMacro(entry, w.arity)
					}
				}
			}
			return unknownMacro("")
		}
		if entry, crateLocal, ok := b.rustMacroResolve(n, name); ok {
			return applyMacro(entry, 0)
		} else {
			return unknownMacro(crateLocal)
		}
	case "call", "call_expression":
		fn := field(n, "function")
		name := b.text(fn)
		if b.bindings != nil && b.bindings.web != nil {
			if b.webExpectTypeOf(n) {
				return nil
			}
			if check, ok := b.tapeCall(n); ok {
				add(check)
				return events
			}
			if check, ok := b.webAssert(n); ok {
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

		if b.lang == "go" {
			if check, ok := b.goImported(u, n, name); ok {
				add(check)
				return events
			}
		}
		if b.lang == "py" {
			if entry, ok := b.pythonImportEntry(name); ok {
				switch entry.Effect {
				case fw.Check:
					add(b.apply(entry, children(field(n, "arguments"))))
					return events
				case fw.Skip:
					u.skipped = true
					add(event{op: "skip", at: at})
					return events
				case fw.None:
					return nil
				}
			}
		}
		if title, body, test := b.function(n); test {
			b.collect(n, body, u.name+"/"+title, true, nil)
			return nil
		}
		if base, method, ok := strings.Cut(name, "."); ok && base != "" && base == u.handle() {
			args := children(field(n, "arguments"))
			if entry, ok := b.handleMethod(method); ok && entry.Effect == fw.ScopedState && (entry.Arity < 0 || entry.Arity == len(args)) {
				add(event{op: "framework", name: name, args: b.terms(args, 0)})
				return events
			}
		}
		entry, _ := b.named(u, name)
		if entry.Effect == fw.Output && b.bindings != nil && b.bindings.web != nil && kind(fn) == "member_expression" {
			if obj := field(fn, "object"); kind(obj) == "identifier" {
				if _, _, shadowed := b.webLookup(obj); shadowed {
					entry = fw.Entry{}
				}
			}
		}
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
		case entry.Effect == fw.Output:
			e.op = "output"
			e.args = b.terms(children(field(n, "arguments")), 0)
		case entry.Effect == fw.Teardown:
			args := children(field(n, "arguments"))
			if len(args) == 1 && kind(args[0]) == "func_literal" && field(args[0], "body") != nil {
				e.op = "defer"
				e.body = sub(field(args[0], "body"))
			} else {
				e.op = "unknown"
				e.name = "opaque cleanup"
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
			if b.lang == "py" && !b.shadow[base] && b.pyImports[base] != "" {
				args := children(field(n, "arguments"))
				e.name = name
				e.expr = b.text(n)
				e.variant = strconv.Itoa(leadingPositional(args))
				if len(args) >= 1 {
					e.other = []event{b.predicate(args[0], false)}
				}
			}
		}
	case "match_expression":
		if b.lang == "rs" {
			if lowered, ok := b.rustMatch(u, n, depth); ok {
				return lowered
			}
		}
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	case "expression_switch_statement":
		if b.lang == "go" {
			return b.goSwitch(u, n, depth)
		}
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	case "switch_statement", "type_switch_statement", "select_statement", "go_statement":
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	default:
		return nil
	}
	add(e)
	return events
}

func (b *builder) rustMatch(u *unit, n *node, depth int) ([]event, bool) {
	val, body := field(n, "value"), field(n, "body")
	if val == nil || body == nil || kind(body) != "match_block" {
		return nil, false
	}
	var arms []*node
	for _, c := range children(body) {
		if kind(c) != "match_arm" {
			return nil, false
		}
		arms = append(arms, c)
	}
	if len(arms) == 0 || len(arms) > 16 {
		return nil, false
	}
	var preamble []event
	var scrutinee term
	if kind(val) == "identifier" {
		scrutinee = b.term(val, 0)
	} else {
		name := "$match_" + strconv.Itoa(int(n.StartByte()))
		preamble = []event{{at: b.span(val), op: "bind", declare: true, names: []string{name}, args: []term{b.term(val, 0)}}}
		scrutinee = term{at: b.span(val), kind: "id", raw: name}
	}
	armBodies := make([][]event, len(arms))
	for i, arm := range arms {
		pat, armBody := field(arm, "pattern"), field(arm, "value")
		if pat == nil || armBody == nil {
			return nil, false
		}
		bindName, ok := b.rustMatchPattern(pat)
		if !ok {
			return nil, false
		}
		var bodyEvents []event
		switch kind(armBody) {
		case "unit_expression":
		case "block", "macro_invocation", "call_expression", "return_expression", "break_expression", "continue_expression", "if_expression", "for_expression", "while_expression", "assignment_expression", "match_expression":
			bodyEvents = b.block(u, armBody, depth+1)
		default:
			return nil, false
		}
		if bindName != "" {
			bind := event{at: b.span(pat), op: "bind", declare: true, names: []string{bindName}, args: []term{scrutinee}}
			bodyEvents = append([]event{bind}, bodyEvents...)
		}
		armBodies[i] = bodyEvents
	}
	if len(arms) == 1 {
		return append(preamble, armBodies[0]...), true
	}
	chain := armBodies[len(arms)-1]
	for i := len(arms) - 2; i >= 0; i-- {
		guard := term{at: b.span(arms[i]), kind: "expression", name: "match", raw: b.text(field(arms[i], "pattern")), args: []term{scrutinee}}
		chain = []event{{at: b.span(arms[i]), op: "if", args: []term{guard}, body: armBodies[i], other: chain}}
	}
	return append(preamble, chain...), true
}

func (b *builder) rustMatchPattern(pat *node) (string, bool) {
	if field(pat, "condition") != nil || pat.NamedChildCount() > 1 {
		return "", false
	}
	if pat.NamedChildCount() == 0 {
		return "", strings.TrimSpace(b.text(pat)) == "_"
	}
	p := pat.NamedChild(0)
	switch kind(p) {
	case "_":
		return "", true
	case "identifier":
		name := b.text(p)
		if name == "_" || name == "None" {
			return "", true
		}
		if len(name) > 0 && name[0] >= 'a' && name[0] <= 'z' {
			return name, true
		}
		return "", true
	case "scoped_identifier", "integer_literal", "string_literal", "raw_string_literal", "char_literal", "boolean_literal", "negative_literal":
		return "", true
	case "tuple_struct_pattern":
		parts := children(p)
		if len(parts) == 1 && p.ChildCount() == 4 && b.text(p.Child(2)) == "_" {
			return "", true
		}
		if len(parts) != 2 {
			return "", false
		}
		inner := parts[1]
		switch kind(inner) {
		case "_":
			return "", true
		case "identifier":
			name := b.text(inner)
			if name == "_" {
				return "", true
			}
			return name, true
		case "mut_pattern":
			if inner.NamedChildCount() == 1 && kind(inner.NamedChild(0)) == "identifier" {
				return b.text(inner.NamedChild(0)), true
			}
			return "", false
		case "integer_literal", "string_literal", "raw_string_literal", "char_literal", "boolean_literal", "negative_literal":
			return "", true
		}
	}
	return "", false
}

// goSwitch lowers a Go expression switch without fallthrough or switch-level
// break into chained if/else events, placing default as the final else branch.
func (b *builder) goSwitch(u *unit, n *node, depth int) []event {
	unsupported := false
	for _, c := range children(n) {
		if kind(c) != "expression_case" && kind(c) != "default_case" {
			continue
		}
		traverse(c, func(x *node) bool {
			switch kind(x) {
			case "fallthrough_statement", "break_statement":
				unsupported = true
				return false
			case "for_statement", "expression_switch_statement", "type_switch_statement", "select_statement", "func_literal":
				return false
			}
			return !unsupported
		})
		if unsupported {
			return []event{{at: b.span(n), op: "unknown", name: "unsupported control: expression_switch_statement"}}
		}
	}
	sub := func(x *node) []event { return b.block(u, x, depth+1) }
	var events []event
	if init := field(n, "initializer"); init != nil {
		events = append(events, sub(init)...)
	}
	val := field(n, "value")
	var scrutinee term
	if val != nil {
		if kind(val) == "identifier" {
			scrutinee = b.term(val, 0)
		} else {
			tmp := fmt.Sprintf("\x00switch%d", depth)
			events = append(events, event{at: b.span(val), op: "bind", declare: true, names: []string{tmp}, args: []term{b.term(val, 0)}})
			scrutinee = term{at: b.span(val), kind: "id", raw: tmp}
		}
	}
	type switchArm struct {
		at    Span
		guard term
		body  []event
	}
	var arms []switchArm
	var defaultBody []event
	caseBody := func(c *node) []event {
		for _, ch := range children(c) {
			if kind(ch) == "statement_list" {
				return sub(ch)
			}
		}
		return nil
	}
	for _, c := range children(n) {
		switch kind(c) {
		case "default_case":
			defaultBody = caseBody(c)
		case "expression_case":
			vals := unpack(field(c, "value"))
			if len(vals) == 0 {
				return []event{{at: b.span(n), op: "unknown", name: "unsupported control: expression_switch_statement"}}
			}
			var guard term
			for i, cv := range vals {
				var cond term
				if val == nil {
					cond = b.term(cv, 0)
				} else {
					rhs := b.term(cv, 0)
					cond = term{at: b.span(cv), kind: "expression", name: "==", args: []term{scrutinee, rhs}, raw: scrutinee.raw + " == " + rhs.raw}
				}
				if i == 0 {
					guard = cond
				} else {
					guard = term{at: b.span(c), kind: "expression", name: "||", args: []term{guard, cond}, raw: guard.raw + " || " + cond.raw}
				}
			}
			arms = append(arms, switchArm{at: b.span(c), guard: guard, body: caseBody(c)})
		}
	}
	tail := defaultBody
	for i := len(arms) - 1; i >= 0; i-- {
		tail = []event{{at: arms[i].at, op: "if", args: []term{arms[i].guard}, body: arms[i].body, other: tail}}
	}
	return append(events, tail...)
}
