package graph

import (
	"fmt"
	"maps"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/settlement"
)

func hasAnyCheckEvent(events []event) bool {
	for _, e := range events {
		if e.op == "check" || hasAnyCheckEvent(e.body) || hasAnyCheckEvent(e.other) || hasAnyCheckEvent(e.cleanup) {
			return true
		}
	}
	return false
}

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
	if b.adapter.lowerBlock != nil {
		if out, ok := b.adapter.lowerBlock(b, u, n, depth); ok {
			return out
		}
	}
	switch kind(n) {
	case "comment", "line_comment", "block_comment", "string", "string_literal", "template_string", "function_item":
		return nil
	case "function_definition", "function_declaration":
		if u.test && b.usedLocals != nil {
			if name := b.text(field(n, "name")); name != "" && !b.usedLocals[name] {
				return b.collectIdleChecks(u, field(n, "body"), depth)
			}
		}
		return nil
	case "block", "statement_block", "statement_list", "statements", "compound_statement", "expression_statement", "lexical_declaration", "variable_declaration", "var_declaration", "local_variable_declaration", "declaration", "local_declaration_statement", "arrow_expression_clause", "using_statement", "lock_statement", "checked_statement", "fixed_statement", "unsafe_statement", "function_body", "lambda_literal", "else_clause", "finally_clause", "finally_block", "except_clause", "catch_clause", "catch_block", "await_expression", "parenthesized_expression", "body_statement", "block_body", "then", "do", "else", "ensure", "parenthesized_statements":
		if kind(n) == "expression_statement" && n.NamedChildCount() == 1 {
			if ev, ok := b.inertExpression(u, n.NamedChild(0)); ok {
				add(ev)
				return events
			}
		}
		if kind(n) == "declaration" && b.lang == "cpp" {
			if ev, ok := b.cppObjectDecl(n); ok {
				add(ev)
				return events
			}
		}
		var savedGoSync settlement.GoSyncBlockScope
		if b.goSync != nil && kind(n) == "block" && depth > 0 {
			savedGoSync = b.goSync.EnterBlock()
		}
		var savedWebProm settlement.WebPromiseScope
		if b.webPromises != nil && kind(n) == "statement_block" && depth > 0 {
			savedWebProm = b.webPromises.EnterBlock()
		}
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
					u.hasSubtests = true
					b.collect(probe, body, u.name+"/"+name, true, setup)
					continue
				}
			}
			events = append(events, sub(c)...)
		}
		if savedGoSync.Active {
			b.goSync.LeaveBlock(savedGoSync)
		}
		if savedWebProm.Active {
			b.webPromises.LeaveBlock(savedWebProm)
		}
		return events
	case "update_expression", "postfix_unary_expression", "inc_statement", "dec_statement":
		e.op = "write"
		e.args = []term{b.term(n.NamedChild(0), 0)}
	case "const_item", "short_var_declaration", "assignment_statement", "assignment", "assignment_expression", "variable_declarator", "init_declarator", "var_spec", "let_declaration", "property_declaration", "augmented_assignment", "augmented_assignment_expression", "operator_assignment":
		if b.goSync.Active() {
			b.goSync.TrackDecl(n)
			if keys := b.goSync.SettleKeysFromDecl(n); len(keys) > 0 {
				e.settleKeys = keys
			}
		}
		if b.webPromises.Active() {
			b.webPromises.TrackDecl(u.params, b.shadow, n)
		}
		if kind(n) == "property_declaration" && b.lang == "kt" {
			var lhs, rhs *node
			for _, c := range children(n) {
				if kind(c) == "modifiers" {
					continue
				}
				if lhs == nil && kind(c) == "variable_declaration" {
					lhs = c
					continue
				}
				if lhs != nil && rhs == nil {
					rhs = c
					break
				}
			}
			if lhs == nil || rhs == nil {
				return nil
			}
			var nameNode *node
			for _, c := range children(lhs) {
				if kind(c) == "identifier" {
					nameNode = c
					break
				}
			}
			if nameNode == nil {
				return nil
			}
			name := kotlinUnwrapName(b.text(nameNode))
			b.shadow[name] = true
			e.op = "bind"
			e.declare = true
			e.names = []string{name}
			e.args = []term{b.term(rhs, 0)}
			break
		}
		l, r := field(n, "left"), field(n, "right")
		if l == nil {
			l = field(n, "name")
			if l == nil {
				l = field(n, "pattern")
			}
			if l == nil {
				l = field(n, "declarator")
			}
			r = field(n, "value")
			if r == nil && kind(n) == "variable_declarator" && n.NamedChildCount() >= 2 {
				r = n.NamedChild(n.NamedChildCount() - 1)
			}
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
		if kind(n) == "init_declarator" {
			if id := cppDeclaratorIdent(l); id != nil {
				l = id
			}
			if (kind(r) == "argument_list" || kind(r) == "initializer_list") && r.NamedChildCount() == 1 {
				r = r.NamedChild(0)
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
		assignOp := b.text(field(n, "operator"))
		if assignOp == "" && kind(n) == "assignment" && n.ChildCount() == 3 && !n.Child(1).IsNamed() {
			assignOp = b.text(n.Child(1))
		}
		if kind(n) == "augmented_assignment" || kind(n) == "augmented_assignment_expression" || kind(n) == "operator_assignment" || ((kind(n) == "assignment_statement" || kind(n) == "assignment_expression" || kind(n) == "assignment") && assignOp != "=" && assignOp != "") {
			e.op = "write"
			e.args = []term{b.term(l, 0)}
			break
		}
		// A captured write can happen after an arbitrary call or suspension.
		if u.test {
			for _, arg := range unpack(r) {
				b.invalidateCapturedWrites(arg, add)
			}
		}
		if u.test && b.usedLocals != nil && r != nil && isClosureLiteral(r) {
			lhsNodes := unpack(l)
			if len(lhsNodes) == 1 && (kind(lhsNodes[0]) == "identifier" || kind(lhsNodes[0]) == "simple_identifier") {
				if fnName := b.text(lhsNodes[0]); fnName != "" && !b.usedLocals[fnName] {
					return b.collectIdleChecks(u, closureBody(r), depth)
				}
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
		e.declare = kind(n) == "const_item" || kind(n) == "short_var_declaration" || kind(n) == "variable_declarator" || kind(n) == "init_declarator" || kind(n) == "let_declaration" || kind(n) == "var_spec" || kind(n) == "property_declaration"
		for _, lhs := range unpack(l) {
			if kind(lhs) == "identifier" || kind(lhs) == "simple_identifier" || kind(lhs) == "variable_name" {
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
		typNode := field(n, "type")
		if typNode == nil && (kind(n) == "variable_declarator" || kind(n) == "init_declarator") && n.Parent() != nil {
			typNode = field(n.Parent(), "type")
		}
		typ := strings.TrimSpace(strings.TrimPrefix(b.text(typNode), ":"))
		if len(e.args) == 0 && kind(n) == "var_spec" && typ != "" && len(e.names) > 0 {
			ctor := strings.TrimPrefix(typ, "*")
			e.args = []term{{at: at, kind: "object", raw: b.text(n), ctorType: ctor}}
		}
		if len(e.args) == 1 && kind(n) == "let_declaration" && typ != "" && e.args[0].ctorType == "" {
			if e.args[0].name == "Default::default" || e.args[0].kind == "collection" {
				e.args[0].ctorType = typ
			}
		}
		if len(e.args) == 1 && typ != "" && b.adapter.stdType != nil {
			if sk := b.adapter.stdType(b.source, n, typ); sk != StdNone {
				e.args[0].stdKind = sk
			}
		}
	case "if_statement", "if_expression", "elif_clause", "else_if_clause", "if", "elsif":
		cond, cons, alt := field(n, "condition"), field(n, "consequence"), field(n, "alternative")
		if cons == nil {
			cons = field(n, "body")
		}
		if cons == nil && kind(n) == "if_expression" {
			ch := children(n)
			if len(ch) >= 2 {
				cons = ch[1]
			}
			if len(ch) >= 3 {
				alt = ch[2]
			}
		}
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
		var alts []*node
		for _, c := range children(n) {
			if kind(c) == "else_if_clause" || kind(c) == "else_clause" {
				alts = append(alts, c)
			}
		}
		if len(alts) > 1 {
			var chained []event
			for i := len(alts) - 1; i >= 0; i-- {
				a := alts[i]
				if kind(a) == "else_clause" {
					chained = sub(a)
				} else {
					chained = []event{{
						op:    "if",
						at:    b.span(a),
						args:  []term{b.term(field(a, "condition"), 0)},
						body:  sub(field(a, "body")),
						other: chained,
					}}
				}
			}
			e.other = chained
		} else {
			e.other = sub(alt)
		}
		if b.adapter.lowerIfCond != nil {
			b.adapter.lowerIfCond(b, u, cond, add, &e.other)
		}
		if u.test && !b.inExpectedFailure && len(e.other) == 0 && allOutputEvents(e.body) {
			if args, ok := b.comparisonOperands(cond); ok {
				add(event{at: b.span(cond), op: "check", name: "inert", variant: "output_only", expr: b.text(cond), args: args})
			}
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
	case "unless":
		e.op = "if"
		e.args = []term{b.term(field(n, "condition"), 0)}
		e.body = sub(field(n, "alternative"))
		e.other = sub(field(n, "consequence"))
	case "if_modifier":
		e.op = "if"
		e.args = []term{b.term(field(n, "condition"), 0)}
		e.body = sub(field(n, "body"))
	case "unless_modifier":
		e.op = "if"
		e.args = []term{b.term(field(n, "condition"), 0)}
		e.other = sub(field(n, "body"))
	case "for_statement", "for_in_statement", "enhanced_for_statement", "for_range_loop", "foreach_statement", "for_expression", "while_statement", "while_expression", "repeat_while_statement", "for", "while", "until":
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
		if loopBody == nil && kind(n) == "for_statement" && n.NamedChildCount() >= 3 {
			loopBody = n.NamedChild(n.NamedChildCount() - 1)
		}
		e.body = sub(loopBody)
	case "while_modifier", "until_modifier":
		e.op = "loop"
		e.variant = "unknown"
		e.args = []term{{}}
		e.body = sub(field(n, "body"))
	case "do_statement":
		e.op = "try"
		sawCatch, anyBroad := false, false
		for _, c := range children(n) {
			switch kind(c) {
			case "statements":
				if e.body == nil {
					e.body = sub(c)
				}
			case "catch_block":
				param, broad := b.inspectCatch(c)
				if param != "" && e.expr == "" {
					e.expr = param
				}
				sawCatch = true
				if broad {
					anyBroad = true
				}
				e.name = "catch"
				for _, cc := range children(c) {
					if kind(cc) == "statements" {
						e.other = append(e.other, sub(cc)...)
					}
				}
			}
		}
		if sawCatch && !anyBroad {
			e.variant = "unknown"
		}
	case "begin":
		e.op = "try"
		sawCatch, anyBroad := false, false
		for _, c := range children(n) {
			switch kind(c) {
			case "rescue":
				param, broad := b.inspectCatch(c)
				if param != "" && e.expr == "" {
					e.expr = param
				}
				sawCatch = true
				if broad {
					anyBroad = true
				}
				e.other = append(e.other, sub(field(c, "body"))...)
				e.name = "catch"
			case "ensure":
				e.cleanup = append(e.cleanup, sub(c)...)
			case "else":
				e.body = append(e.body, sub(c)...)
			default:
				e.body = append(e.body, sub(c)...)
			}
		}
		if sawCatch && !anyBroad {
			e.variant = "unknown"
		}
	case "try_statement", "try_with_resources_statement", "try_expression":
		if kind(n) == "try_expression" && field(n, "body") == nil {
			if b.lang == "swift" {
				for _, c := range children(n) {
					events = append(events, sub(c)...)
				}
				return events
			}
			// Distinguish Kotlin try-catch expression (which has a block child) from Rust '?' try_expression.
			hasBlock := false
			for _, c := range children(n) {
				if kind(c) == "block" {
					hasBlock = true
					break
				}
			}
			if !hasBlock {
				return nil
			}
		}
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
		tryBody := field(n, "body")
		if tryBody == nil {
			for _, c := range children(n) {
				if kind(c) == "block" {
					tryBody = c
					break
				}
			}
		}
		e.body = sub(tryBody)
		sawCatch, anyBroad := false, false
		for _, c := range children(n) {
			switch kind(c) {
			case "except_clause", "catch_clause", "catch_block":
				param, broad := b.inspectCatch(c)
				if param != "" && e.expr == "" {
					e.expr = param
				}
				sawCatch = true
				if broad {
					anyBroad = true
				}
				e.other = append(e.other, sub(c)...)
				e.name = "catch"
			case "finally_clause", "finally_block":
				e.cleanup = sub(c)
			}
		}
		if sawCatch && !anyBroad {
			e.variant = "unknown"
		}
	case "with_statement":
		return b.lowerWith(u, n, at, sub)
	case "defer_statement":
		e.op = "defer"
		e.body = sub(n.NamedChild(0))
	case "break_statement", "break_expression", "break":
		e.op = "break"
	case "continue_statement", "continue_expression", "next":
		e.op = "continue"
	case "return_statement", "return_expression", "return":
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
		if len(e.args) == 1 && (kind(n.NamedChild(0)) == "expression_list" || kind(n.NamedChild(0)) == "argument_list") {
			e.args = b.terms(children(n.NamedChild(0)), 0)
		}
	case "yield":
		if b.lang == "py" {
			e.op = "yield"
		}
	case "raise_statement", "throw_statement", "throw_expression":
		e.op = "throw"
		e.args = b.terms(children(n), 0)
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
		if b.adapter.lowerCall != nil && b.adapter.lowerCall(b, u, n, add) {
			return events
		}
		fn := field(n, "function")
		name := b.text(fn)
		if b.bindings != nil && b.bindings.web != nil {
			if b.webExpectTypeOf(n) {
				return []event{{op: "check", name: "type", variant: "expect_type", at: at, expr: b.text(n)}}
			}
			if check, ok := b.webExpectAssertions(n); ok {
				add(check)
				return events
			}
			if b.webPromises != nil {
				if cbs := b.webPromises.UnsettledThenCallbacks(u.test, u.params, b.shadow, n); len(cbs) > 0 {
					var out []event
					for _, cb := range cbs {
						if lowered := sub(cb.Body); len(lowered) > 0 {
							out = append(out, event{
								op:      "region",
								expr:    "detached",
								variant: "promise_callback",
								at:      b.span(cb.Arg),
								body:    lowered,
							})
						}
					}
					if len(out) > 0 {
						return out
					}
				}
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

		if b.goSync.Active() {
			b.goSync.TrackWaitGroupAdd(n)
			if keys := b.goSync.WaitSettleKeys(n); len(keys) > 0 {
				e.settleKeys = keys
			}
		}
		if b.adapter.importedCall != nil {
			if evs, ok := b.adapter.importedCall(b, u, n, name, at); ok {
				for _, ev := range evs {
					add(ev)
				}
				return events
			}
		}
		if b.adapter.lowerCall != nil && b.adapter.lowerCall(b, u, n, add) {
			return events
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
			if b.adapter.mockCall != nil {
				if mockEv, ok := b.adapter.mockCall(b, n, fn); ok {
					mockEv.at = at
					e = mockEv
					break
				}
			}
			if u.test {
				b.invalidateClosureWrites(n, add)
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
	case "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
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
		if u.test {
			b.invalidateClosureWrites(n, add)
		}
		e.op = "eval"
		e.args = []term{b.term(n, 0)}
	case "infix_expression":
		if b.adapter.lowerCall != nil && b.adapter.lowerCall(b, u, n, add) {
			return events
		}
		e.op = "eval"
		e.args = []term{b.term(n, 0)}
	case "binary_expression":
		if b.adapter.lowerCall != nil && b.adapter.lowerCall(b, u, n, add) {
			return events
		}
		return nil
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
	case "go_statement":
		if b.goSync != nil {
			if ev, ok := settlement.LowerGoStatement(b.goSync, n, func(stmt *node) ([]event, bool) {
				lowered := sub(stmt)
				return lowered, hasAnyCheckEvent(lowered)
			}, func(body []event, keys []string, unknown bool) event {
				return event{
					op:             "region",
					expr:           "detached",
					variant:        "goroutine",
					at:             b.span(n),
					body:           body,
					settleKeys:     keys,
					settledUnknown: unknown,
				}
			}); ok {
				return ev
			}
		}
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	case "switch_statement", "switch_expression", "type_switch_statement", "when_expression", "select_statement", "case", "case_match":
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	case "unary_expression":
		if b.goSync != nil && settlement.IsGoReceiveExpr(b.data, n) {
			ev := event{op: "eval", at: at, args: []term{b.term(n, 0)}}
			if keys := b.goSync.ReceiveSettleKeys(n); len(keys) > 0 {
				ev.settleKeys = keys
			}
			return []event{ev}
		}
		return nil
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

func (b *builder) hasIncDecToken(n *node) bool {
	for i := uint(0); i < n.ChildCount(); i++ {
		ch := n.Child(i)
		if !ch.IsNamed() {
			if tok := b.text(ch); tok == "++" || tok == "--" {
				return true
			}
		}
	}
	return false
}

func isClosureScope(n *node) bool {
	if isClosureLiteral(n) {
		return true
	}
	switch kind(n) {
	case "lambda_expression", "anonymous_method_expression", "anonymous_function", "do_block", "function_definition", "function_declaration":
		return true
	}
	return false
}

// captureScope describes which outer bindings a closure may mutate. The zero
// value allows all unshadowed outer bindings to be mutated directly or through
// member writes (default lexical capture).
type captureScope struct {
	restrictByRef bool
	byRef         map[string]bool
	restrictByVal bool
	byVal         map[string]bool
}

func (c captureScope) allowsDirect(name string) bool {
	if !c.restrictByRef {
		return true
	}
	return name != "" && c.byRef[name]
}

func (c captureScope) allowsMember(name string) bool {
	if !c.restrictByRef || !c.restrictByVal {
		return true
	}
	return name != "" && (c.byRef[name] || c.byVal[name])
}

func (b *builder) walkClosureParams(n *node, inner map[string]bool, capScope captureScope, add func(event)) {
	if n == nil {
		return
	}
	addIdent := func(id *node) {
		if id == nil {
			return
		}
		switch kind(id) {
		case "identifier", "simple_identifier", "variable_name":
			if name := b.text(id); name != "" {
				inner[name] = true
			}
		}
	}
	var walkParam func(*node)
	walkParam = func(p *node) {
		if p == nil {
			return
		}
		switch kind(p) {
		case "identifier", "simple_identifier", "variable_name":
			addIdent(p)
		case "assignment_pattern":
			if def := field(p, "right"); def != nil {
				b.walkCapturedWrites(def, inner, capScope, add)
			}
			walkParam(field(p, "left"))
		case "parameter", "required_parameter", "optional_parameter", "typed_parameter", "default_parameter", "simple_parameter", "parameter_declaration", "implicit_parameter":
			if def := field(p, "value"); def != nil {
				b.walkCapturedWrites(def, inner, capScope, add)
			} else if def := field(p, "default_value"); def != nil {
				b.walkCapturedWrites(def, inner, capScope, add)
			}
			if name := field(p, "name"); name != nil {
				addIdent(name)
			} else if pat := field(p, "pattern"); pat != nil {
				walkParam(pat)
			}
		case "pattern":
			if id := field(p, "bound_identifier"); id != nil {
				addIdent(id)
				return
			}
			for _, ch := range children(p) {
				walkParam(ch)
			}
		case "shorthand_property_identifier_pattern":
			if name := b.text(p); name != "" {
				inner[name] = true
			}
		case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters", "tuple_pattern", "array_pattern", "object_pattern", "pair_pattern":
			for _, ch := range children(p) {
				walkParam(ch)
			}
		}
	}
	if p := field(n, "parameter"); p != nil {
		walkParam(p)
	}
	if p := field(n, "parameters"); p != nil {
		walkParam(p)
		return
	}
	for _, ch := range children(n) {
		switch kind(ch) {
		case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters":
			walkParam(ch)
		}
	}
}

func (b *builder) collectDeclNames(n *node, dst map[string]bool) {
	l := field(n, "left")
	if l == nil {
		l = field(n, "name")
		if l == nil {
			l = field(n, "pattern")
		}
		if l == nil {
			l = field(n, "declarator")
		}
	}
	if l == nil {
		return
	}
	for _, lhs := range unpack(l) {
		if kind(lhs) == "pattern" {
			if id := field(lhs, "bound_identifier"); id != nil {
				lhs = id
			}
		}
		if kind(n) == "init_declarator" {
			if id := cppDeclaratorIdent(lhs); id != nil {
				lhs = id
			}
		}
		switch kind(lhs) {
		case "identifier", "simple_identifier", "variable_name":
			if name := b.text(lhs); name != "" {
				dst[name] = true
			}
		}
	}
}

func (b *builder) invalidateCapturedWrites(root *node, add func(event)) {
	b.walkCapturedWrites(root, nil, captureScope{}, add)
}

func (b *builder) walkCapturedWrites(n *node, shadowed map[string]bool, capScope captureScope, add func(event)) {
	if n == nil {
		return
	}
	if isClosureScope(n) {
		inner := maps.Clone(shadowed)
		if inner == nil {
			inner = map[string]bool{}
		}
		b.walkClosureParams(n, inner, capScope, add)
		bodyCap := capScope
		if b.adapter.closureCapture != nil {
			bodyCap = b.adapter.closureCapture(b, n, capScope)
		}
		if body := field(n, "body"); body != nil {
			b.walkCapturedWrites(body, inner, bodyCap, add)
			return
		}
		for _, ch := range children(n) {
			switch kind(ch) {
			case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters", "anonymous_function_use_clause":
				continue
			}
			if p := field(n, "parameter"); p != nil && ch.Id() == p.Id() {
				continue
			}
			b.walkCapturedWrites(ch, inner, bodyCap, add)
		}
		return
	}
	switch kind(n) {
	case "block", "statement_block", "statement_list", "statements", "compound_statement", "body_statement", "block_body",
		"for_statement", "for_in_statement", "enhanced_for_statement", "for_range_loop", "foreach_statement", "for_expression",
		"while_statement", "while_expression", "catch_clause", "except_clause", "catch_block":
		inner := maps.Clone(shadowed)
		if inner == nil {
			inner = map[string]bool{}
		}
		for _, ch := range children(n) {
			b.walkCapturedWrites(ch, inner, capScope, add)
		}
		return
	case "variable_declarator", "let_declaration", "const_item", "short_var_declaration", "var_spec", "init_declarator", "property_declaration":
		if r := field(n, "value"); r != nil {
			b.walkCapturedWrites(r, shadowed, capScope, add)
		} else if r := field(n, "right"); r != nil {
			b.walkCapturedWrites(r, shadowed, capScope, add)
		} else if kind(n) == "variable_declarator" && n.NamedChildCount() >= 2 {
			b.walkCapturedWrites(n.NamedChild(n.NamedChildCount()-1), shadowed, capScope, add)
		}
		if shadowed != nil {
			b.collectDeclNames(n, shadowed)
		}
		return
	case "update_expression", "inc_statement", "dec_statement", "augmented_assignment", "augmented_assignment_expression", "assignment_expression", "assignment_statement", "operator_assignment":
		if n.NamedChildCount() > 0 {
			b.emitInvalidateIfUnshadowed(n.NamedChild(0), shadowed, capScope, add)
		}
	case "postfix_unary_expression", "prefix_unary_expression":
		if b.hasIncDecToken(n) && n.NamedChildCount() > 0 {
			b.emitInvalidateIfUnshadowed(n.NamedChild(0), shadowed, capScope, add)
		}
	}
	for _, ch := range children(n) {
		b.walkCapturedWrites(ch, shadowed, capScope, add)
	}
}

// resolveWriteTarget walks index/subscript and member chains on a write LHS to
// find its base binding and whether the write goes through a member projection.
// Subscripting a value (e.g. $arr[] = v) does not set viaMember, whereas
// mutating a property or a subscripted property (e.g. $box->items[] = v) does.
func resolveWriteTarget(t term) (rootName string, viaMember bool, ok bool) {
	cur := t
	for depth := 0; depth < 16; depth++ {
		switch cur.kind {
		case "id":
			return cur.raw, viaMember, cur.raw != ""
		case "member":
			viaMember = true
			if cur.receiver != "" {
				return cur.receiver, true, true
			}
			if len(cur.args) > 0 {
				cur = cur.args[0]
				continue
			}
			return "", true, false
		case "expression":
			if cur.name == "index" && len(cur.args) > 0 {
				cur = cur.args[0]
				continue
			}
			return "", viaMember, false
		default:
			return "", viaMember, false
		}
	}
	return "", viaMember, false
}

func (b *builder) emitInvalidateIfUnshadowed(lhs *node, shadowed map[string]bool, capScope captureScope, add func(event)) {
	if lhs == nil {
		return
	}
	t := b.term(lhs, 0)
	rootName, viaMember, resolved := resolveWriteTarget(t)
	if !resolved {
		// Unsupported write target: preserve uncertainty whenever the closure
		// can capture any outer binding, without blanket-invalidating locals.
		if !capScope.restrictByRef || len(capScope.byRef) > 0 || len(capScope.byVal) > 0 {
			add(event{op: "invalidate", args: []term{t}})
		}
		return
	}
	if shadowed != nil && shadowed[rootName] {
		return
	}
	if !viaMember {
		if !capScope.allowsDirect(rootName) {
			return
		}
	} else {
		if !capScope.allowsMember(rootName) {
			return
		}
	}
	add(event{op: "invalidate", args: []term{t}})
}

func (b *builder) invalidateClosureWrites(call *node, add func(event)) {
	traverse(call, func(c *node) bool {
		if isClosureScope(c) {
			b.walkCapturedWrites(c, nil, captureScope{}, add)
			return false
		}
		return true
	})
}
