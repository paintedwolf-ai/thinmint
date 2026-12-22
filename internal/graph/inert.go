package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func isComparisonOp(op string) bool {
	switch strings.TrimSpace(op) {
	case "==", "===", "!=", "!==", "<", ">", "<=", ">=", "in", "not in", "is", "is not":
		return true
	}
	return false
}

func isPureLiteralTerm(t term) bool {
	switch t.kind {
	case "number", "float", "bool", "null", "text":
		return true
	}
	return false
}

func allOutputEvents(events []event) bool {
	if len(events) == 0 {
		return false
	}
	for _, ev := range events {
		if ev.op != "output" {
			return false
		}
	}
	return true
}

// inertLowerer lowers discarded comparisons, uncompleted check builders, and
// short-circuit failure expressions into inert or failure check events.
type inertLowerer struct {
	b *builder
}

func (il inertLowerer) comparisonOperands(n *node) ([]term, bool) {
	b := il.b
	for kind(n) == "parenthesized_expression" || kind(n) == "parenthesized_statements" {
		n = n.NamedChild(0)
	}
	if n == nil {
		return nil, false
	}
	if il.b.lang == "kt" && il.b.kotlinIsGenericCallBinary(n) {
		return nil, false
	}
	switch kind(n) {
	case "binary_expression", "binary", "comparison_operator", "equality_expression", "comparison_expression":
		var operands []*node
		if lhs, rhs := field(n, "lhs"), field(n, "rhs"); lhs != nil && rhs != nil {
			operands = []*node{lhs, rhs}
		} else {
			operands = children(n)
		}
		if len(operands) != 2 {
			return nil, false
		}
		op := b.text(field(n, "operator"))
		if op == "" {
			op = strings.TrimSpace(b.text(field(n, "op")))
		}
		if op == "" && n.ChildCount() == 3 {
			op = b.text(n.Child(1))
		}
		if !isComparisonOp(op) {
			return nil, false
		}
		x, y := b.term(operands[0], 0), b.term(operands[1], 0)
		if isPureLiteralTerm(x) && isPureLiteralTerm(y) {
			return nil, false
		}
		return []term{x, y}, true
	}
	return nil, false
}

// inertStatementEvents handles expression statements that may be inert
// comparisons or uncompleted check builders. When a resolved, unshadowed
// framework builder wraps an active check (such as expect(expect(x).toBe(false))),
// it preserves all lowered argument events (inner active checks and any
// additional arguments/effects) instead of reporting the outer expression as inert.
func (il inertLowerer) inertStatementEvents(u *unit, n *node, depth int) ([]event, bool) {
	b := il.b
	if !u.test || b.inExpectedFailure || n == nil {
		return nil, false
	}
	expr := n
	for kind(expr) == "parenthesized_expression" || kind(expr) == "parenthesized_statements" {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return nil, false
	}
	if args := il.boundUncompletedBuilderArgs(expr); len(args) > 0 {
		var allInner []event
		for _, arg := range args {
			allInner = append(allInner, b.block(u, arg, depth+1)...)
		}
		if hasActiveCheck(allInner) {
			return allInner, true
		}
	}
	if ev, ok := il.inertExpression(u, expr); ok {
		return []event{ev}, true
	}
	return nil, false
}

// inertBlockChild handles statement-level discarded comparisons in Kotlin and
// Swift, where statements appear directly under function_body, block, or
// statements rather than expression_statement. Walking up only through those
// containers to function_declaration guarantees trailing expressions consumed
// as implicit returns or predicates in lambdas, closures, or branch expressions
// are never treated as inert.
func (il inertLowerer) inertBlockChild(u *unit, parent, child *node, depth int) ([]event, bool) {
	if parent == nil || (il.b.lang != "kt" && il.b.lang != "swift") {
		return nil, false
	}
	if il.b.lang == "kt" && il.b.kotlinIsGenericCallBinary(child) {
		return nil, false
	}
	pk := kind(parent)
	if pk != "statements" && pk != "function_body" && pk != "block" {
		return nil, false
	}
	for p := parent; p != nil; p = p.Parent() {
		switch kind(p) {
		case "statements", "block", "function_body":
			continue
		case "function_declaration":
			return il.inertStatementEvents(u, child, depth)
		default:
			return nil, false
		}
	}
	return nil, false
}

func hasActiveCheck(evs []event) bool {
	for _, ev := range evs {
		if ev.op == "check" && ev.name != "inert" {
			return true
		}
		if hasActiveCheck(ev.body) || hasActiveCheck(ev.other) {
			return true
		}
	}
	return false
}

// boundUncompletedBuilderArgs returns the argument nodes when n is a resolved,
// unshadowed framework check builder with no completed matcher (or an uncalled
// web matcher on a bound expect). User-defined or shadowed calls return nil.
func (il inertLowerer) boundUncompletedBuilderArgs(n *node) []*node {
	b := il.b
	switch kind(n) {
	case "call_expression", "call", "method_invocation", "invocation_expression", "function_call_expression":
		// JS/TS/TSX bare expect(x) resolved via web bindings (checks imports/shadowing).
		if b.bindings != nil && b.bindings.web != nil && kind(n) == "call_expression" {
			if (webBindingIndex{b.source}).role(field(n, "function"), 0) == "expect" {
				if args := children(field(n, "arguments")); len(args) >= 1 {
					return args
				}
			}
		}
		// PHP Pest bare expect(x) resolved via framework binding table (checks localFuncs/shadowing).
		if b.phpImports != nil && kind(n) == "function_call_expression" {
			fn := b.text(field(n, "function"))
			if !b.phpImports.localFuncs[fn] && !b.shadow["$"+fn] && b.fw.Export(b.lang, fw.Global, fn, fn) == "pest-expect" {
				if _, _, ok := b.fw.Role(b.lang, "pest-expect"); ok {
					if args := phpCallArgs(n); len(args) >= 1 {
						return args
					}
				}
			}
		}
		// Java bare assertThat(x) resolved via javaImports (AssertJ/Truth, checks shadowing).
		if b.javaImports != nil && kind(n) == "method_invocation" {
			obj := field(n, "object")
			objText := ""
			if obj != nil {
				switch kind(obj) {
				case "identifier", "field_access", "scoped_identifier":
					objText = b.text(obj)
				default:
					return nil
				}
			}
			method := b.text(field(n, "name"))
			if !b.javaShadowed(n, objText, method) {
				if _, _, _, role, ok := b.javaImports.resolveCall(b.source, objText, method); ok && (role == "assertj" || role == "truth") {
					if args := children(field(n, "arguments")); len(args) == 1 {
						return args
					}
				}
			}
		}
		// Kotlin bare assertThat(x) resolved via kotlinImports (AssertJ/Truth, checks shadowing).
		if b.kotlinImports != nil && kind(n) == "call_expression" {
			callee, _, rawArgs, _ := kotlinUnpackCall(n)
			if callee != nil && len(rawArgs) == 1 {
				var objText, method string
				switch kind(callee) {
				case "identifier", "simple_identifier":
					method = b.text(callee)
				case "navigation_expression":
					if callee.NamedChildCount() >= 2 {
						objText = b.text(callee.NamedChild(0))
						method = strings.TrimPrefix(b.text(callee.NamedChild(callee.NamedChildCount()-1)), ".")
					}
				}
				if method != "" && !b.kotlinShadowed(n, objText, method) {
					if _, _, _, role, ok := b.kotlinImports.resolveCall(b.source, objText, method); ok && (role == "assertj" || role == "truth") {
						return []*node{kotlinArgValue(rawArgs[0])}
					}
				}
			}
		}
	case "member_expression":
		if b.bindings == nil || b.bindings.web == nil {
			return nil
		}
		if _, ok := (webAssertionLowerer{b.source}).webExpect(n); ok {
			return nil
		}
		prop := b.text(field(n, "property"))
		if prop == "" {
			return nil
		}
		cur := field(n, "object")
		for kind(cur) == "member_expression" {
			cur = field(cur, "object")
		}
		if kind(cur) == "call_expression" && (webBindingIndex{b.source}).role(field(cur, "function"), 0) == "expect" {
			if t, _, ok := b.fw.Bound(b.lang, "global", "expect"); ok {
				if _, listed := t.Names[prop]; listed && !slices.Contains([]string{"not", "resolves", "rejects"}, prop) {
					if args := children(field(cur, "arguments")); len(args) >= 1 {
						return args
					}
				}
			}
		}
	}
	return nil
}

// inertExpression returns an inert check event when an expression statement
// evaluates a comparison or uncompleted check builder whose outcome cannot
// fail the test.
func (il inertLowerer) inertExpression(u *unit, n *node) (event, bool) {
	b := il.b
	if !u.test || b.inExpectedFailure || n == nil {
		return event{}, false
	}
	expr := n
	for kind(expr) == "parenthesized_expression" || kind(expr) == "parenthesized_statements" {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return event{}, false
	}
	if ev, ok := il.shortCircuitFailure(u, expr); ok {
		return ev, true
	}
	if args, ok := il.comparisonOperands(expr); ok {
		return event{at: b.span(expr), op: "check", name: "inert", variant: "discarded", expr: b.text(expr), args: args}, true
	}
	switch kind(expr) {
	case "call_expression", "call", "method_invocation", "invocation_expression", "function_call_expression":
		if ev, ok := il.inertComparisonCall(expr); ok {
			return ev, true
		}
		if ev, ok := il.inertUncompletedBuilder(expr); ok {
			return ev, true
		}
	case "member_expression":
		if ev, ok := il.inertUncalledWebMatcher(expr); ok {
			return ev, true
		}
	}
	return event{}, false
}

func (il inertLowerer) inertComparisonCall(n *node) (event, bool) {
	b := il.b
	v := b.term(n, 0)
	if v.kind != "call" {
		return event{}, false
	}
	switch v.name {
	case "reflect.DeepEqual", "bytes.Equal", "slices.Equal", "maps.Equal", "Objects.equals", "Object.Equals":
		if len(v.args) == 2 && (!isPureLiteralTerm(v.args[0]) || !isPureLiteralTerm(v.args[1])) {
			return event{at: b.span(n), op: "check", name: "inert", variant: "discarded", expr: b.text(n), args: v.args}, true
		}
	}
	if strings.HasSuffix(v.name, ".equals") && len(v.args) == 1 && !isPureLiteralTerm(v.args[0]) {
		return event{at: b.span(n), op: "check", name: "inert", variant: "discarded", expr: b.text(n), args: v.args}, true
	}
	return event{}, false
}

func (il inertLowerer) inertUncompletedBuilder(n *node) (event, bool) {
	b := il.b
	if args := il.boundUncompletedBuilderArgs(n); len(args) >= 1 {
		return event{at: b.span(n), op: "check", name: "inert", variant: "uncompleted", expr: b.text(n), args: []term{b.term(args[0], 0)}}, true
	}
	return event{}, false
}

func (il inertLowerer) inertUncalledWebMatcher(n *node) (event, bool) {
	b := il.b
	if b.bindings == nil || b.bindings.web == nil {
		return event{}, false
	}
	// If webExpect already recognizes this as a property-style matcher (e.g. Chai .to.be.true), it's a real check.
	if _, ok := (webAssertionLowerer{b.source}).webExpect(n); ok {
		return event{}, false
	}
	prop := b.text(field(n, "property"))
	if prop == "" {
		return event{}, false
	}
	// Walk receiver chain to see if it starts at a bound expect(...) call.
	cur := field(n, "object")
	for kind(cur) == "member_expression" {
		cur = field(cur, "object")
	}
	if kind(cur) != "call_expression" || (webBindingIndex{b.source}).role(field(cur, "function"), 0) != "expect" {
		return event{}, false
	}
	// Only treat as uncalled matcher if prop is a known callable matcher in the bound expect table.
	if t, _, ok := b.fw.Bound(b.lang, "global", "expect"); ok {
		if _, listed := t.Names[prop]; listed && !slices.Contains([]string{"not", "resolves", "rejects"}, prop) {
			args := children(field(cur, "arguments"))
			var outArgs []term
			if len(args) >= 1 {
				outArgs = []term{b.term(args[0], 0)}
			}
			return event{at: b.span(n), op: "check", name: "inert", variant: "uncompleted", expr: b.text(n), args: outArgs}, true
		}
	}
	return event{}, false
}

func (il inertLowerer) shortCircuitFailure(u *unit, expr *node) (event, bool) {
	b := il.b
	if expr == nil {
		return event{}, false
	}
	var left, right *node
	var op string
	switch kind(expr) {
	case "boolean_operator", "binary_expression", "binary":
		left = field(expr, "left")
		right = field(expr, "right")
		if opNode := field(expr, "operator"); opNode != nil {
			op = strings.TrimSpace(b.text(opNode))
		}
		if left == nil || right == nil {
			ch := children(expr)
			if len(ch) == 2 {
				left, right = ch[0], ch[1]
			}
		}
		if op == "" && expr.ChildCount() >= 3 {
			op = strings.TrimSpace(b.text(expr.Child(1)))
		}
	case "elvis_expression":
		ch := children(expr)
		if len(ch) == 2 {
			left, right, op = ch[0], ch[1], "?:"
		}
	default:
		return event{}, false
	}
	if left == nil || right == nil || (op != "or" && op != "||" && op != "?:") {
		return event{}, false
	}
	if il.isShortCircuitFailureCall(u, right) {
		ev := b.predicate(left, false)
		ev.at = b.span(expr)
		ev.expr = b.text(expr)
		return ev, true
	}
	if args, ok := il.comparisonOperands(left); ok {
		return event{at: b.span(expr), op: "check", name: "inert", variant: "discarded", expr: b.text(expr), args: args}, true
	}
	return event{}, false
}

func (il inertLowerer) isShortCircuitFailureCall(u *unit, n *node) bool {
	b := il.b
	if n == nil {
		return false
	}
	for kind(n) == "parenthesized_expression" || kind(n) == "parenthesized_statements" {
		n = n.NamedChild(0)
	}
	if n == nil {
		return false
	}
	switch kind(n) {
	case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression":
		fn := field(n, "function")
		if fn == nil {
			fn = field(n, "name")
		}
		name := b.text(fn)
		if name == "" {
			name = b.text(n)
		}
		if b.lang == "py" {
			if e, ok := b.pythonImportEntry(name); ok && e.Effect == "failure" {
				return true
			}
		}
		if b.bindings != nil && b.bindings.web != nil {
			if e, ok := (webAssertionLowerer{b.source}).webAssert(n); ok && (e.op == "fail" || e.op == "throw") {
				return true
			}
		}
		if strings.Contains(name, "->") || strings.Contains(name, ".") {
			if i := strings.LastIndexAny(name, ">."); i >= 0 {
				method := name[i+1:]
				if _, _, e, ok := b.fw.Name(b.lang, "receiver", "$this", method); ok && e.Effect == "failure" {
					return true
				}
				if _, _, e, ok := b.fw.Name(b.lang, "receiver", "self", method); ok && e.Effect == "failure" {
					return true
				}
				if _, _, e, ok := b.fw.Name(b.lang, "qualifier", name[:i], method); ok && e.Effect == "failure" {
					return true
				}
			}
		}
		if _, _, e, ok := b.fw.Name(b.lang, "global", "", name); ok && e.Effect == "failure" {
			return true
		}
	case "macro_invocation":
		if b.text(field(n, "macro")) == "panic" {
			return true
		}
	case "identifier":
		if b.lang == "rb" {
			if _, _, e, ok := b.fw.Name("rb", "global", "", b.text(n)); ok && e.Effect == "failure" {
				return true
			}
		}
	}
	return false
}
