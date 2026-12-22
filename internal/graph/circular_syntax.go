package graph

func isLoopVarIdent(n *node) bool {
	switch kind(n) {
	case "identifier", "simple_identifier", "variable_name":
		return true
	}
	return false
}

func (s source) itemIterationKind(n, left *node) string {
	if s.adapter.loopIteratesItems == nil || !s.adapter.loopIteratesItems(s, n) {
		return ""
	}
	names := unpack(left)
	if s.adapter.rangeSingleVarIsKey {
		if len(names) == 1 && isLoopVarIdent(names[0]) {
			return "keys"
		}
		if len(names) == 2 && isLoopVarIdent(names[1]) {
			return "items"
		}
		return ""
	}
	if len(names) == 1 && isLoopVarIdent(names[0]) {
		return "items"
	}
	return ""
}

func statements(block *node) []*node {
	nodes := children(block)
	if len(nodes) == 1 && kind(nodes[0]) == "statement_list" {
		return children(nodes[0])
	}
	return nodes
}

func singleBodyExpr(body *node) *node {
	expr := body
	if kind(body) == "block" || kind(body) == "statement_block" {
		list := statements(body)
		if len(list) != 1 {
			return nil
		}
		expr = list[0]
		if kind(expr) == "return_statement" || kind(expr) == "return_expression" {
			if expr.NamedChildCount() != 1 {
				return nil
			}
			expr = expr.NamedChild(0)
		}
	}
	return expr
}

func (s source) membershipProbe(u *unit, body *node) *probe {
	if u.loss != nil || u.test || len(u.params) != 1 || body.EndByte()-body.StartByte() > 8192 {
		return nil
	}
	if s.adapter.membershipProbe == nil {
		return nil
	}
	return s.adapter.membershipProbe(s, body, u.params[0])
}

// Accept the comma-ok bit when returned directly or used to select a true
// return. A normalized key still originates in the formal argument.
func (s source) goProbe(body *node, arg string) *probe {
	list := statements(body)
	for i, stmt := range list {
		if kind(stmt) == "assignment_statement" && i == 0 {
			rhs := unpack(field(stmt, "right"))
			if s.text(field(stmt, "left")) != arg || len(rhs) != 1 || kind(rhs[0]) != "call_expression" {
				return nil
			}
			params := children(field(rhs[0], "arguments"))
			if len(params) != 1 || kind(params[0]) != "identifier" || s.text(params[0]) != arg {
				return nil
			}
			continue
		}
		init := stmt
		var result string
		switch kind(stmt) {
		case "if_statement":
			init = field(stmt, "initializer")
			then := statements(field(stmt, "consequence"))
			if len(then) != 1 || kind(then[0]) != "return_statement" || then[0].NamedChildCount() != 1 || field(stmt, "alternative") != nil {
				return nil
			}
			ret := kind(then[0].NamedChild(0))
			if ret != "expression_list" {
				return nil
			}
			value := s.text(then[0].NamedChild(0))
			if init == nil && value == "false" {
				continue
			}
			if value != "true" || kind(field(stmt, "condition")) != "identifier" {
				return nil
			}
			result = s.text(field(stmt, "condition"))
		case "short_var_declaration":
			if i+2 != len(list) || kind(list[i+1]) != "return_statement" || list[i+1].NamedChildCount() != 1 {
				return nil
			}
			result = s.text(list[i+1].NamedChild(0))
		default:
			return nil
		}
		if kind(init) != "short_var_declaration" {
			return nil
		}
		names := unpack(field(init, "left"))
		rhs := unpack(field(init, "right"))
		if len(names) != 2 || len(rhs) != 1 || kind(rhs[0]) != "index_expression" || s.text(names[1]) != result || result == "_" || s.text(field(rhs[0], "index")) != arg {
			return nil
		}
		obj := field(rhs[0], "operand")
		if kind(obj) != "identifier" || s.text(obj) == arg {
			return nil
		}
		return &probe{s.text(obj), s.span(rhs[0])}
	}
	return nil
}
