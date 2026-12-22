package graph

import (
	"maps"
	"slices"
)

// block lowers a statement or body. A test body also reports the callbacks it
// hands away, because the code that receives one decides whether it runs.
func (b *builder) block(u *unit, n *node, depth int) []event {
	events := b.lowerBlock(u, n, depth)
	if depth > 0 || !u.test {
		return events
	}
	return append((escapeIndex{b}).verifyingCallbacks(u, n, events), detachStaticChecks(events)...)
}

// escapeIndex finds functions whose verification the lowered events omit.
type escapeIndex struct {
	b *builder
}

func (x escapeIndex) verifyingCallbacks(u *unit, body *node, events []event) []event {
	b := x.b
	var lowered []Span
	eachEvent(events, func(e event) { lowered = append(lowered, e.at) })
	var out []event
	traverse(body, func(n *node) bool {
		if n.Id() == body.Id() {
			return true
		}
		if _, _, registered := b.function(n); registered && !isClosureScope(n) {
			return false
		}
		fn := callbackBody(b, n)
		if fn == nil {
			return true
		}
		at := b.span(fn)
		if !slices.ContainsFunc(lowered, func(s Span) bool { return s.Start >= at.Start && s.End <= at.End }) && x.verifies(u, fn) {
			out = append(out, event{op: "callback", at: b.span(n), args: []term{{at: b.span(n), kind: "closure", raw: b.text(n)}}})
		}
		return false
	})
	return out
}

// verifies lowers a callback body for inspection and discards every change
// that lowering makes to the enclosing test.
func (x escapeIndex) verifies(u *unit, body *node) bool {
	b := x.b
	probe := *u
	shadow, assigned, count, result := maps.Clone(b.shadow), maps.Clone(b.pyAssigned), b.count, len(b.result)
	events := b.lowerBlock(&probe, body, 1)
	b.shadow, b.pyAssigned, b.count, b.result = shadow, assigned, count, b.result[:result]
	found := false
	eachEvent(events, func(e event) {
		switch e.op {
		case "check":
			found = found || e.name != "inert"
		case "fail", "nonfatal", "unknown", "with_expected":
			found = true
		}
	})
	return found
}

func eachEvent(events []event, visit func(event)) {
	for _, e := range events {
		visit(e)
		eachEvent(e.body, visit)
		eachEvent(e.other, visit)
		eachEvent(e.cleanup, visit)
	}
}

// callbackBody returns the body of a function value or a nested function.
func callbackBody(b *builder, n *node) *node {
	switch {
	case isClosureLiteral(n):
	case (captureInvalidator{b}).opensScope(n):
	case b.lang == "php" && kind(n) == "anonymous_function_creation_expression":
	default:
		return nil
	}
	if body := functionBody(n); body != nil {
		return body
	}
	if n.NamedChildCount() == 0 {
		return nil
	}
	return n.NamedChild(n.NamedChildCount() - 1)
}
