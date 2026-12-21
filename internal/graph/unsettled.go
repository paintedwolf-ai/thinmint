package graph

import "strings"

func (b *builder) webUnsettledThen(u *unit, n *node, sub func(*node) []event) ([]event, bool) {
	if !u.test || b.bindings == nil || b.bindings.web == nil || len(u.params) > 0 {
		return nil, false
	}
	fn := field(n, "function")
	if kind(fn) != "member_expression" {
		return nil, false
	}
	prop := b.text(field(fn, "property"))
	if prop != "then" && prop != "catch" && prop != "finally" {
		return nil, false
	}
	p := n.Parent()
	for kind(p) == "parenthesized_expression" {
		p = p.Parent()
	}
	if kind(p) != "expression_statement" {
		return nil, false
	}
	var out []event
	for _, arg := range children(field(n, "arguments")) {
		if kind(arg) == "arrow_function" || kind(arg) == "function_expression" || kind(arg) == "function" {
			if body := field(arg, "body"); body != nil {
				if lowered := sub(body); len(lowered) > 0 {
					out = append(out, event{
						op:      "region",
						expr:    "detached",
						variant: "promise_callback",
						at:      b.span(arg),
						body:    lowered,
					})
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func hasAnyCheckEvent(events []event) bool {
	for _, e := range events {
		if e.op == "check" || hasAnyCheckEvent(e.body) || hasAnyCheckEvent(e.other) || hasAnyCheckEvent(e.cleanup) {
			return true
		}
	}
	return false
}

func (b *builder) goUnsettledGo(n *node, sub func(*node) []event) ([]event, bool) {
	if b.lang != "go" || n.NamedChildCount() != 1 {
		return nil, false
	}
	call := n.NamedChild(0)
	if kind(call) != "call_expression" {
		return nil, false
	}
	fn := field(call, "function")
	if kind(fn) != "func_literal" {
		return nil, false
	}
	body := field(fn, "body")
	if body == nil {
		return nil, false
	}
	ev := sub(body)
	if !hasAnyCheckEvent(ev) {
		return nil, false
	}
	return []event{{
		op:      "region",
		expr:    "detached",
		variant: "goroutine",
		at:      b.span(n),
		body:    ev,
	}}, true
}

func isGoSettleEvent(e event) bool {
	if e.op == "eval" || e.op == "bind" || e.op == "write" {
		for _, a := range e.args {
			if strings.HasSuffix(a.name, ".Wait") || a.name == "Wait" || strings.HasPrefix(strings.TrimSpace(a.raw), "<-") {
				return true
			}
		}
	}
	return false
}
