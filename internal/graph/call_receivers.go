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

// receiverTerm describes the receiver of a call when it is more than a name,
// as in assertThat(result).isNotNull(). The call reaches every variable that
// the receiver mentions, and the result of a call inside it.
func (b *builder) receiverTerm(call *node) (term, bool) {
	recv := callReceiverNode(call)
	if recv == nil || recv.NamedChildCount() == 0 {
		return term{}, false
	}
	t := term{at: b.span(recv), kind: "receiver", raw: b.text(recv)}
	traverse(recv, func(n *node) bool {
		switch kind(n) {
		case "identifier", "simple_identifier", "variable_name", "instance_variable":
			t.args = append(t.args, term{at: b.span(n), kind: "id", raw: b.text(n)})
			return false
		case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression",
			"member_call_expression", "nullsafe_member_call_expression", "scoped_call_expression":
			t.name = "call"
		}
		return true
	})
	return t, true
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
	for _, arg := range recv.args {
		if v := f.vars[arg.raw]; v != nil {
			touched = append(touched, v)
		}
	}
	if recv.name == "call" {
		return []*Value{f.add(&Value{Span: recv.at, Kind: "receiver", Raw: recv.raw, Deps: touched})}
	}
	return touched
}
