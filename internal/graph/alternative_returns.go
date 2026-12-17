package graph

// Normalize an exhaustive conditional expression to the same two return
// events as a statement guard. Each arm must be just one expression.
func (s source) conditionalReturn(u *unit, body *node) *transfer {
	if u.test || u.loss != nil || u.helper || s.lang == "go" {
		return nil
	}
	single := func(n *node) *node {
		items := children(n)
		if len(items) != 1 {
			return nil
		}
		return items[0]
	}
	expr := body
	if kind(body) == "block" || kind(body) == "statement_block" {
		stmt := single(body)
		if kind(stmt) != "return_statement" && !(s.lang == "rs" && kind(stmt) == "expression_statement") {
			return nil
		}
		expr = single(stmt)
	}
	var cond, yes, no *node
	switch kind(expr) {
	case "if_expression":
		if s.lang != "rs" {
			return nil
		}
		cond = field(expr, "condition")
		alt := single(field(expr, "alternative"))
		if kind(alt) != "block" {
			return nil
		}
		yes, no = single(field(expr, "consequence")), single(alt)
	case "conditional_expression":
		args := children(expr)
		if s.lang != "py" || len(args) != 3 {
			return nil
		}
		yes, cond, no = args[0], args[1], args[2]
	case "ternary_expression":
		cond, yes, no = field(expr, "condition"), field(expr, "consequence"), field(expr, "alternative")
	default:
		return nil
	}
	if cond == nil || yes == nil || no == nil {
		return nil
	}
	arm := func(n *node) []event { return []event{{op: "return", at: s.span(n), args: []term{s.term(n, 0)}}} }
	e := event{op: "if", at: s.span(expr), args: []term{s.term(cond, 0)}, body: arm(yes), other: arm(no)}
	// Leave complex alternatives to normal lowering, including path expressions.
	return compileTransfer(u.lang, u.params, []event{e})
}
