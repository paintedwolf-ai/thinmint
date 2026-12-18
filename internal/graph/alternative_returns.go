package graph

func singleReturnExpr(body *node, allowExprStmt bool) *node {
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
		if kind(stmt) != "return_statement" && !(allowExprStmt && kind(stmt) == "expression_statement") {
			return nil
		}
		expr = single(stmt)
	}
	return expr
}

// Normalize an exhaustive conditional expression to the same two return
// events as a statement guard. Each arm must be just one expression.
func (s source) conditionalReturn(u *unit, body *node) *transfer {
	if u.test || u.loss != nil || u.helper || s.adapter.conditionalExpr == nil {
		return nil
	}
	cond, yes, no, expr := s.adapter.conditionalExpr(s, body)
	if cond == nil || yes == nil || no == nil || expr == nil {
		return nil
	}
	arm := func(n *node) []event { return []event{{op: "return", at: s.span(n), args: []term{s.term(n, 0)}}} }
	e := event{op: "if", at: s.span(expr), args: []term{s.term(cond, 0)}, body: arm(yes), other: arm(no)}
	// Leave complex alternatives to normal lowering, including path expressions.
	return compileTransfer(u.lang, u.params, []event{e})
}
