package graph

import "strconv"

func (s source) webExpect(n *node) (event, bool) {
	fn := field(n, "function")
	if kind(fn) != "member_expression" {
		return event{}, false
	}
	obj := field(fn, "object")
	method := s.text(field(fn, "property"))
	negative := kind(obj) == "member_expression" && s.text(field(obj, "property")) == "not"
	if negative {
		obj = field(obj, "object")
	}
	outcome := ""
	if kind(obj) == "member_expression" {
		switch prop := s.text(field(obj, "property")); prop {
		case "rejects", "resolves":
			outcome = prop
			obj = field(obj, "object")
		}
	}
	if kind(obj) != "call_expression" {
		return event{}, false
	}
	target := field(obj, "function")
	if s.webRole(target, 0) != "expect" {
		if s.text(target) == "expect" {
			return event{op: "unknown", name: "shadowed matcher"}, true
		}
		return event{}, false
	}
	observed := children(field(obj, "arguments"))
	if len(observed) == 0 {
		return event{op: "unknown", name: "missing assertion operand"}, true
	}
	actual := observed[0]
	args := children(field(n, "arguments"))
	check := s.check(method, append([]*node{actual}, args...))
	if outcome != "" {
		p := n.Parent()
		for kind(p) == "parenthesized_expression" {
			p = p.Parent()
		}
		if kind(p) != "return_statement" && kind(p) != "await_expression" && kind(p) != "arrow_function" {
			return event{op: "unknown", name: "unobserved promise assertion"}, true
		}
		// The assertion observes a settled payload. Treating the promise
		// itself as equal to the expected value loses the exit distinction.
		if len(check.args) > 0 {
			check.args[0] = term{kind: "expression", name: outcome, at: s.span(actual), raw: s.text(actual), args: []term{s.term(actual, 0)}}
		}
	}
	if negative {
		switch {
		case check.name == "interaction" || check.name == "pattern":
			check.variant = "negated"
		case method == "toBeNull" && check.name == "equal":
			check.name = "present"
			check.args = check.args[:1]
		case check.name == "equal":
			check.name = "not_equal"
		case check.name == "contains":
			check.name = "excludes"
		default:
			check.name = "condition"
			check.args = nil
		}
	}
	check.at = s.span(n)
	check.expr = s.text(n)
	return check, true
}

func (s source) tapeCall(n *node) (event, bool) {
	fn := field(n, "function")
	if kind(fn) != "member_expression" || s.webRole(field(fn, "object"), 0) != "tape-handle" {
		return event{}, false
	}
	method := s.text(field(fn, "property"))
	args := children(field(n, "arguments"))
	switch method {
	case "plan":
		if len(args) == 1 && kind(args[0]) == "number" {
			return event{op: "plan", expr: s.text(args[0])}, true
		}
	case "end":
		if len(args) == 0 {
			return event{op: "end"}, true
		}
	case "equal", "deepEqual", "notEqual", "ok", "notOk", "throws":
		if method == "deepEqual" {
			method = "equal"
		}
		if method == "notOk" {
			method = "False"
		}
		if method == "throws" && len(args) > 1 {
			// A string in the second position is a diagnostic.
			if kind(args[1]) == "string" {
				args = args[:1]
			} else {
				args = args[:2]
			}
		}
		check := s.check(method, args)
		check.op = "tape-check"
		check.expr = s.text(n)
		for p := n.Parent(); p != nil; p = p.Parent() {
			switch kind(p) {
			case "statement_block", "expression_statement", "parenthesized_expression":
				continue
			case "arrow_function", "function_expression":
				return check, true
			}
			break
		}
	}
	return event{op: "unknown", name: "unsupported Tape operation"}, true
}

// A synchronous plan constrains completion. Neither plan nor end tests
// production data. Do not count a plan as a behavioral check.
func tapeCompletion(events []event, at Span) []event {
	plan, count, ended, invalid := -1, 0, false, false
	out := events[:0]
	for _, e := range events {
		if ended {
			invalid = true
		}
		switch e.op {
		case "plan":
			n, err := strconv.Atoi(e.expr)
			if err != nil || n < 0 || plan >= 0 {
				invalid = true
			}
			plan = n
		case "end":
			ended = true
		default:
			switch e.op {
			case "tape-check":
				e.op = "check"
				count++
			case "bind":
			default:
				invalid = true
			}
			out = append(out, e)
		}
	}
	if invalid || plan >= 0 && (count != plan || ended) || plan < 0 && !ended {
		out = append([]event{{op: "unknown", at: at, name: "uncertain Tape completion"}}, out...)
	}
	return out
}

const renderedView = "#render"
