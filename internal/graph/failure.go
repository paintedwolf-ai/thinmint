package graph

import "slices"

// GoResult returns the declared kind of this exact result position. A
// non-nil assertion on its own cannot distinguish an error from a pointer.
func GoResult(v *Value) string {
	if v == nil || v.Origin == nil {
		return ""
	}
	o := v.Origin
	i := slices.Index(o.Results, v)
	if i < 0 || i >= len(o.goResults) {
		return ""
	}
	return o.goResults[i]
}

func (s source) goResults(n *node) []string {
	if s.lang != "go" {
		return nil
	}
	result := field(n, "result")
	if result == nil || result.HasError() {
		return nil
	}
	classify := func(n *node) string {
		switch kind(n) {
		case "slice_type":
			return "slice"
		case "pointer_type":
			return "pointer"
		case "type_identifier":
			if s.text(n) == "error" {
				return "error"
			}
		}
		return ""
	}
	if kind(result) != "parameter_list" {
		return []string{classify(result)}
	}
	var out []string
	for _, p := range children(result) {
		if kind(p) != "parameter_declaration" {
			return nil
		}
		typ := field(p, "type")
		count := max(len(children(p))-1, 1)
		if len(out)+count > 64 {
			return nil
		}
		for range count {
			out = append(out, classify(typ))
		}
	}
	return out
}

// Model the exceptional exit inspected by the matcher. A callback's body
// is not an assertion about the particular exception it can throw.
func (s source) failureExit(n *node) event {
	return event{op: "check", name: "throws", variant: "any", args: []term{{at: s.span(n), kind: "exception", raw: s.text(n)}}}
}

// Only a single call inside one unrestricted exception context qualifies.
// An as-binding, match parameter, second context or extra statement can
// introduce independent observations.
func (b *builder) broadContext(n *node) (event, bool) {
	if b.lang != "py" || n.NamedChildCount() != 2 {
		return event{}, false
	}
	clause := n.NamedChild(0)
	if clause.NamedChildCount() != 1 {
		return event{}, false
	}
	item := clause.NamedChild(0)
	if kind(item) != "with_item" || item.NamedChildCount() != 1 {
		return event{}, false
	}
	ctx := item.NamedChild(0)
	if kind(ctx) != "call" {
		return event{}, false
	}
	fn := b.text(field(ctx, "function"))
	if fn != "pytest.raises" && fn != "self.assertRaises" {
		return event{}, false
	}
	args := children(field(ctx, "arguments"))
	if len(args) != 1 || kind(args[0]) != "identifier" || !slices.Contains([]string{"Exception", "BaseException"}, b.text(args[0])) || b.shadow[b.text(args[0])] {
		return event{}, false
	}
	body := statements(field(n, "body"))
	if len(body) != 1 || kind(body[0]) != "expression_statement" || body[0].NamedChildCount() != 1 || kind(body[0].NamedChild(0)) != "call" {
		return event{}, false
	}
	return b.failureExit(body[0].NamedChild(0)), true
}

// Recover an explicit catch binding only when the entire test consists of
// an empty local, a protected call, and an assertion on the captured value.
func (b *builder) capturedFailure(n *node) (event, bool) {
	if b.lang != "js" && b.lang != "ts" && b.lang != "tsx" || kind(n) != "statement_block" || n.NamedChildCount() > 16 || b.shadow["assert"] {
		return event{}, false
	}
	xs := children(n)
	if len(xs) != 3 || kind(xs[0]) != "lexical_declaration" || kind(xs[1]) != "try_statement" || field(xs[1], "finalizer") != nil {
		return event{}, false
	}
	single := func(nodeValue *node) *node {
		items := children(nodeValue)
		if len(items) != 1 {
			return nil
		}
		return items[0]
	}
	bind := single(xs[0])
	id := field(bind, "name")
	if kind(id) != "identifier" || field(bind, "value") != nil || b.text(id) == "assert" {
		return event{}, false
	}
	name := b.text(id)
	call := single(single(field(xs[1], "body")))
	clause := field(xs[1], "handler")
	param := field(clause, "parameter")
	assign := single(single(field(clause, "body")))
	if kind(call) != "call_expression" || kind(param) != "identifier" || b.text(param) == name || kind(assign) != "assignment_expression" || b.text(field(assign, "left")) != name || b.text(field(assign, "right")) != b.text(param) {
		return event{}, false
	}
	if kind(field(call, "function")) != "identifier" || b.text(field(call, "function")) == name || b.text(field(call, "function")) == "assert" {
		return event{}, false
	}
	for _, arg := range children(field(call, "arguments")) {
		switch kind(arg) {
		case "string", "number", "true", "false", "null":
		default:
			return event{}, false
		}
	}
	assertion := single(xs[2])
	if kind(assertion) != "call_expression" || b.text(field(assertion, "function")) != "assert" {
		return event{}, false
	}
	args := children(field(assertion, "arguments"))
	if len(args) < 1 || len(args) > 2 || b.text(args[0]) != name || len(args) == 2 && kind(args[1]) != "string" {
		return event{}, false
	}
	out := b.failureExit(call)
	out.at = b.span(assertion)
	out.expr = b.text(assertion)
	return out, true
}
