package graph

// discardedCall returns the operands of a call whose result is unused: the
// call itself, and its receiver when that is an expression.
func (b *builder) discardedCall(call *node) []term {
	args := []term{b.term(call, 0)}
	if recv, ok := b.receiverTerm(call); ok {
		args = append(args, recv)
	}
	return args
}

// receiverTerm describes the receiver of a call when it is the result of
// another call, as in assertThat(result).isNotNull(). The outer call reaches
// every value that the inner calls were given. A receiver built from literals
// and modules, such as a schema, holds no value under test.
func (b *builder) receiverTerm(call *node) (term, bool) {
	recv := callReceiverNode(call)
	if recv == nil {
		return term{}, false
	}
	t := term{at: b.span(recv), kind: "receiver", raw: b.text(recv)}
	calls := false
	var walk func(n *node, given bool)
	walk = func(n *node, given bool) {
		switch kind(n) {
		case "identifier", "simple_identifier", "variable_name", "instance_variable":
			t.args = append(t.args, term{at: b.span(n), kind: "id", raw: b.text(n)})
			return
		case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression",
			"member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
			calls = true
			if given {
				t.args = append(t.args, b.term(n, 0))
			}
		case "arguments", "argument_list", "value_arguments":
			given = true
		}
		for _, c := range children(n) {
			walk(c, given)
		}
	}
	walk(recv, false)
	return t, calls && len(t.args) > 0
}

func callReceiverNode(call *node) *node {
	switch kind(call) {
	case "call", "call_expression", "method_invocation", "invocation_expression", "member_call_expression", "nullsafe_member_call_expression":
	default:
		return nil
	}
	if recv := firstNode(field(call, "object"), field(call, "receiver")); recv != nil {
		return recv
	}
	callee := field(call, "function")
	if callee == nil {
		callee = call.NamedChild(0)
	}
	switch kind(callee) {
	case "member_expression", "attribute", "field_expression", "selector_expression", "member_access_expression", "navigation_expression":
		return callee.NamedChild(0)
	}
	return nil
}

// receiverReach returns the values that a discarded call can touch through a
// receiver described by receiverTerm.
func (f *frame) receiverReach(recv term) []*Value {
	var touched []*Value
	project := false
	for _, arg := range recv.args {
		if arg.kind == "call" {
			project = project || f.p.resolve(f.u, arg.name) != nil
		} else if v := f.vars[arg.raw]; v != nil {
			touched = append(touched, v)
		}
	}
	if project {
		return []*Value{f.add(&Value{Span: recv.at, Kind: "receiver", Raw: recv.raw, Deps: touched})}
	}
	return touched
}
