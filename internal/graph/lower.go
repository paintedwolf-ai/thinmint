package graph

import (
	"slices"
	"strconv"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph/settlement"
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

// block lowers n. Inside a try or expected-failure body it first records a
// throw that n's own syntax admits and that no operation or check represents.
func (b *builder) block(u *unit, n *node, depth int) []event {
	events := lowerStatement(b, u, n, depth)
	if n != nil && (b.inTryDepth > 0 || b.inExpectedFailure) && implicitThrow(b, n) {
		events = append([]event{{op: "may_throw", at: b.span(n)}}, events...)
	}
	if depth == 0 && u.test {
		return (escapeIndex{b}).finish(u, n, events)
	}
	return events
}

func lowerStatement(b *builder, u *unit, n *node, depth int) []event {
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
	case "function_definition", "function_declaration", "generator_function_declaration", "local_function_statement":
		(captureInvalidator{b}).nestedFunction(u, n, depth, add)
		return events
	case "decorated_definition", "class_declaration", "class_definition":
		if u.test {
			(captureInvalidator{b}).invalidateClosureWrites(n, add)
		}
		return events
	case "block", "statement_block", "statement_list", "statements", "compound_statement", "expression_statement", "lexical_declaration", "variable_declaration", "var_declaration", "local_variable_declaration", "declaration", "local_declaration_statement", "arrow_expression_clause", "using_statement", "lock_statement", "checked_statement", "fixed_statement", "unsafe_statement", "function_body", "lambda_literal", "else_clause", "finally_clause", "finally_block", "except_clause", "catch_clause", "catch_block", "await_expression", "parenthesized_expression", "body_statement", "block_body", "then", "do", "else", "ensure", "parenthesized_statements":
		if kind(n) == "expression_statement" && n.NamedChildCount() == 1 {
			if evs, ok := (inertLowerer{b}).inertStatementEvents(u, n.NamedChild(0), depth); ok {
				return append(events, evs...)
			}
		}
		if kind(n) == "declaration" && b.lang == "cpp" {
			if ev, ok := b.cppObjectDecl(n); ok {
				add(ev)
				return events
			}
		}
		leaveScopes := enterSettlementScopes(b, n, depth)
		stmts := children(n)
		for i, c := range stmts {
			if b.count > 20000 {
				break
			}
			if u.test {
				(captureInvalidator{b}).hoistedWrites(c, stmts[i+1:], add)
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
			if evs, ok := (inertLowerer{b}).inertBlockChild(u, n, c, depth); ok {
				events = append(events, evs...)
				continue
			}
			events = append(events, sub(c)...)
		}
		leaveScopes()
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
				(captureInvalidator{b}).invalidateCapturedWrites(arg, add)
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
		e.args = rhsTerms(b.source, l, r)
		if u.test && b.bindings != nil && b.bindings.web != nil && kind(r) == "call_expression" {
			if (webBindingIndex{b.source}).role(field(r, "function"), 0) == "render" && len(e.names) == 1 {
				add(e)
				add(event{op: "bind", declare: true, names: []string{renderedView}, args: []term{b.term(l, 0)}})
				return events
			}
			if match, ok := (webAssertionLowerer{b.source}).webExpect(r); ok && match.op == "unknown" {
				add(match)
			}
		}
		annotateDeclaredType(b.source, n, at, &e)
	case "if_statement", "if_expression", "elif_clause", "else_if_clause", "if", "elsif":
		return (controlLowerer{b}).lowerIf(u, n, at, sub)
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
	case "unless", "if_modifier", "unless_modifier":
		return (controlLowerer{b}).lowerUnlessOrModifier(u, n, at, sub)
	case "for_statement", "for_in_statement", "enhanced_for_statement", "for_range_loop", "foreach_statement", "for_expression", "while_statement", "while_expression", "repeat_while_statement", "for", "while", "until":
		return (controlLowerer{b}).lowerLoop(n, at, sub)
	case "while_modifier", "until_modifier":
		e.op = "loop"
		e.variant = "unknown"
		e.args = []term{{}}
		e.body = sub(field(n, "body"))
	case "do_statement":
		return (controlLowerer{b}).lowerDo(n, at, sub)
	case "begin":
		return (controlLowerer{b}).lowerBegin(n, at, sub)
	case "try_statement", "try_with_resources_statement", "try_expression":
		return (controlLowerer{b}).lowerTry(n, at, sub)
	case "labeled_statement":
		return (controlLowerer{b}).lowerLabeled(n, at, sub)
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
		return (controlLowerer{b}).lowerReturn(u, n, at)
	case "yield":
		if b.lang == "py" {
			e.op = "yield"
		}
	case "raise_statement", "throw_statement", "throw_expression":
		e.op = "throw"
		e.args = b.terms(children(n), 0)
		if n.NamedChildCount() == 0 {
			e.variant = "rethrow"
		} else if b.lang == "py" {
			if builtin, ok := (pythonExpectedFailure{b}).pythonRaiseBuiltin(n.NamedChild(0)); ok {
				e.name = builtin
			}
			if b.pythonRaiseIsExceptionSubclass(n.NamedChild(0)) {
				e.variant = "exception"
			}
		}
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
		addThrow := func(ev event) {
			if ev.op == "check" {
				ev.throws = true
			}
			add(ev)
		}
		if chain, ok := b.comparisonChain(n.NamedChild(0)); ok {
			addThrow(chain)
			return events
		}
		b.predicates(n.NamedChild(0), false, addThrow)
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
			web := webAssertionLowerer{b.source}
			if check, ok := web.webExpectTypeOf(n); ok {
				return []event{check}
			}
			if check, ok := web.webExpectAssertions(n); ok {
				add(check)
				return events
			}
			if out, ok := lowerWebUnsettledThen(b, u, n, sub); ok {
				return out
			}
			if check, ok := web.tapeCall(n); ok {
				add(check)
				return events
			}
			if check, ok := web.webAssert(n); ok {
				add(check)
				return events
			}
			if check, ok := web.webExpect(n); ok {
				add(check)
				return events
			}
			if (webBindingIndex{b.source}).role(fn, 0) == "render" {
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
				if _, _, shadowed := (webBindingIndex{b.source}).lookup(obj); shadowed {
					entry = fw.Entry{}
				}
			}
		}
		switch {
		case entry.Effect == fw.Skip:
			u.skipped = true
			e.op = "skip"
		case entry.Effect == fw.Failure:
			e = failureEvent(at, entry)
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
				(captureInvalidator{b}).invalidateClosureWrites(n, add)
			}
			e.op = "eval"
			e.args = discardedCall(b.source, n)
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
			(captureInvalidator{b}).invalidateClosureWrites(n, add)
		}
		e.op = "eval"
		e.args = discardedCall(b.source, n)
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
			return (goSwitchLowerer{b}).lower(u, n, depth)
		}
		e.op = "unknown"
		e.name = "unsupported control: " + kind(n)
	case "go_statement":
		if ev, ok := lowerGoStatement(b, n, sub); ok {
			return ev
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

func annotateDeclaredType(s source, n *node, at Span, e *event) {
	typNode := field(n, "type")
	if typNode == nil && (kind(n) == "variable_declarator" || kind(n) == "init_declarator") && n.Parent() != nil {
		typNode = field(n.Parent(), "type")
	}
	typ := strings.TrimSpace(strings.TrimPrefix(s.text(typNode), ":"))
	if len(e.args) == 0 && kind(n) == "var_spec" && typ != "" && len(e.names) > 0 {
		ctor := strings.TrimPrefix(typ, "*")
		e.args = []term{{at: at, kind: "object", raw: s.text(n), ctorType: ctor}}
	}
	if len(e.args) == 1 && kind(n) == "let_declaration" && typ != "" && e.args[0].ctorType == "" {
		if e.args[0].name == "Default::default" || e.args[0].kind == "collection" {
			e.args[0].ctorType = typ
		}
	}
	if len(e.args) == 1 && typ != "" && s.adapter.stdType != nil {
		if sk := s.adapter.stdType(s, n, typ); sk != StdNone {
			e.args[0].stdKind = sk
		}
	}
}

// throwSyntax decides whether evaluating parsed syntax is proven not to raise
// a catchable exception. Every node kind outside the listed ones may throw, so
// indexing, division, attribute access, iteration, construction and imports
// stay uncertain without a table of each language's failure modes.
type throwSyntax struct {
	source
	// bound reports whether a name is a local binding of the scanned scope.
	bound func(string) bool
	// calls admits call syntax because its Operation accounts for the callee.
	calls bool
}

// raisesOnlyByCall reports surfaces whose expressions cannot raise a value
// that a modeled handler catches. Index and overflow failures there abort or
// panic past every catch clause.
func raisesOnlyByCall(lang string) bool {
	return lang == "go" || lang == "rs" || lang == "swift"
}

// dynamicNames reports surfaces where reading an unbound name raises.
func dynamicNames(lang string) bool {
	switch lang {
	case "py", "rb", "php", "js", "ts", "tsx":
		return true
	}
	return false
}

func (ts throwSyntax) allInert(ns []*node) bool {
	return !slices.ContainsFunc(ns, func(n *node) bool { return !ts.inert(n) })
}

// inert reports whether evaluating n is proven not to throw.
func (ts throwSyntax) inert(n *node) bool {
	if n == nil {
		return true
	}
	switch kind(n) {
	case "comment", "line_comment", "block_comment",
		"true", "false", "none", "null", "nil", "undefined", "boolean", "boolean_literal", "null_literal", "nil_literal",
		"integer", "float", "number", "integer_literal", "real_literal", "float_literal", "number_literal", "int_literal",
		"decimal_integer_literal", "hex_integer_literal", "decimal_floating_point_literal", "character_literal", "char_literal",
		"pass_statement", "empty_statement", "break_statement", "continue_statement",
		"arrow_function", "function_expression", "func_literal", "lambda_literal", "anonymous_function",
		"function_definition", "function_declaration":
		return true
	case "string", "string_literal", "template_string", "encapsed_string", "line_string_literal":
		return len(extractInterpolations(n)) == 0
	case "identifier", "simple_identifier", "variable_name":
		return !dynamicNames(ts.lang) || ts.bound(ts.text(n))
	case "parenthesized_expression", "expression_statement", "return_statement", "argument_list", "arguments", "argument",
		"value_argument", "value_arguments", "expression_list", "list", "tuple", "array", "conditional_expression", "ternary_expression",
		"block", "statement_block", "statement_list", "compound_statement", "body_statement", "function_body",
		"lexical_declaration", "boolean_operator", "not_operator":
		return ts.allInert(children(n))
	case "unary_expression", "prefix_expression":
		return ts.unaryNot(n) && ts.allInert(children(n))
	case "binary_expression":
		return ts.inertOperator(exprOperatorText(ts.source, n)) && ts.allInert(children(n))
	case "object":
		return !slices.ContainsFunc(children(n), func(c *node) bool {
			return kind(c) != "pair" || kind(field(c, "key")) == "computed_property_name" || !ts.inert(field(c, "value"))
		})
	case "assignment", "assignment_expression":
		return field(n, "right") != nil && ts.simpleTarget(field(n, "left")) && ts.inert(field(n, "right"))
	case "variable_declarator":
		value := field(n, "value")
		if value == nil && n.NamedChildCount() == 2 {
			value = n.NamedChild(1)
		}
		return ts.simpleTarget(firstNode(field(n, "name"), n.NamedChild(0))) && ts.inert(value)
	case "local_variable_declaration":
		return !slices.ContainsFunc(children(n), func(c *node) bool { return kind(c) == "variable_declarator" && !ts.inert(c) })
	case "init_declarator":
		return kind(field(n.Parent(), "type")) == "primitive_type" && ts.simpleTarget(field(n, "declarator")) && ts.inert(field(n, "value"))
	case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression", "scoped_call_expression":
		return ts.calls && ts.inertCall(n)
	}
	return false
}

func (ts throwSyntax) unaryNot(n *node) bool {
	return n.ChildCount() == 2 && ts.text(n.Child(0)) == "!"
}

func (ts throwSyntax) inertOperator(op string) bool {
	switch op {
	case "&&", "||", "===", "!==":
		return true
	case "==", "!=":
		return ts.lang == "java"
	}
	return false
}

func (ts throwSyntax) simpleTarget(n *node) bool {
	switch kind(n) {
	case "identifier", "simple_identifier", "variable_name":
		return true
	}
	return false
}

// inertCall covers argument evaluation and callee lookup. A callee reached
// through anything but plain names or another call may fail before the call.
func (ts throwSyntax) inertCall(n *node) bool {
	for _, c := range children(n) {
		switch kind(c) {
		case "argument_list", "arguments", "value_arguments", "call_suffix":
			if !ts.allInert(children(c)) {
				return false
			}
		default:
			if !ts.inertCallee(c) {
				return false
			}
		}
	}
	return true
}

func (ts throwSyntax) inertCallee(n *node) bool {
	switch kind(n) {
	case "identifier", "simple_identifier", "property_identifier", "field_identifier", "variable_name", "name", "constant",
		"this", "self", "this_expression", "scope_resolution", "qualified_identifier", "qualified_name", "type_arguments":
		return true
	case "attribute", "member_expression", "member_access_expression", "field_access", "field_expression", "navigation_expression", "navigation_suffix":
		return !slices.ContainsFunc(children(n), func(c *node) bool { return !ts.inertCallee(c) })
	case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression", "scoped_call_expression":
		return ts.inertCall(n)
	}
	return false
}

// implicitThrow reports whether the statement n can raise outside the
// operations and checks that lowering records for it. Statements that own
// other statements answer only for their own header.
func implicitThrow(b *builder, n *node) bool {
	if raisesOnlyByCall(b.lang) {
		return false
	}
	ts := throwSyntax{source: b.source, bound: func(name string) bool { return b.shadow[name] }, calls: true}
	switch kind(n) {
	case "block", "statement_block", "statement_list", "statements", "compound_statement", "expression_statement",
		"lexical_declaration", "variable_declaration", "local_variable_declaration", "declaration", "local_declaration_statement",
		"parenthesized_expression", "parenthesized_statements", "function_body", "body_statement", "block_body", "then", "do", "else", "ensure",
		"else_clause", "finally_clause", "finally_block", "except_clause", "catch_clause", "catch_block",
		"try_statement", "try_with_resources_statement", "try_expression", "begin", "labeled_statement",
		"raise_statement", "throw_statement", "throw_expression", "function_definition", "function_declaration",
		"type_identifier", "integral_type", "floating_point_type", "boolean_type", "primitive_type", "predefined_type", "implicit_type",
		"generic_type", "array_type", "scoped_type_identifier", "modifiers", "modifier", "catch_formal_parameter", "catch_declaration":
		return false
	case "assert_statement":
		return !ts.allInert(children(n))
	case "if_statement", "if_expression", "elif_clause", "else_if_clause", "if", "elsif", "unless", "if_modifier", "unless_modifier",
		"while_statement", "while_expression", "while", "until", "do_statement":
		return !ts.inert(firstNode(field(n, "condition"), n.NamedChild(0)))
	}
	return !ts.inert(n)
}

// provesNoThrow reports whether every invocation of a declaration completes
// without raising. It rejects bodies that call anything, so the proof never
// depends on a callee that lowering could not resolve.
func provesNoThrow(s source, decl *node, params []string, body *node) bool {
	if kind(decl.Parent()) == "decorated_definition" || kind(decl.PrevNamedSibling()) == "decorator" {
		return false
	}
	for _, p := range children(field(decl, "parameters")) {
		// Destructuring, evaluated defaults and PHP type coercion run on entry.
		if s.lang != "py" && field(p, "value") != nil || kind(field(p, "pattern")) == "object_pattern" || kind(field(p, "pattern")) == "array_pattern" {
			return false
		}
		switch kind(p) {
		case "object_pattern", "array_pattern", "assignment_pattern", "decorator":
			return false
		}
		if s.lang == "php" && field(p, "type") != nil {
			return false
		}
	}
	if s.lang == "php" && field(decl, "return_type") != nil {
		return false
	}
	locals := slices.Clone(params)
	ts := throwSyntax{source: s, bound: func(name string) bool { return slices.Contains(locals, name) }}
	for _, st := range children(body) {
		if !ts.inert(st) {
			return false
		}
		if inner := st.NamedChild(0); kind(st) == "expression_statement" && kind(inner) == "assignment" {
			locals = append(locals, s.text(field(inner, "left")))
		} else if kind(st) == "lexical_declaration" {
			for _, d := range children(st) {
				locals = append(locals, s.text(field(d, "name")))
			}
		}
	}
	return true
}

// mayThrow reports whether the call is not proven to complete normally. A
// purity or completeness summary is no such proof, because both admit
// arithmetic and unresolved callees.
func (o *Operation) mayThrow() bool {
	if o.Summary == nil {
		return !o.Total
	}
	return o.Unknown || !o.cannotThrow
}
