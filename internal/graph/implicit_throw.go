package graph

import "slices"

// throwSyntax decides whether evaluating parsed syntax is proven not to raise
// a catchable exception. Every node kind outside the listed ones may throw, so
// indexing, division, attribute access, iteration, construction and imports
// stay uncertain without a table of each language's failure modes.
type throwSyntax struct {
	source
	// bound reports whether a name is a local binding of the scanned scope.
	bound func(string) bool
	// calls admits call syntax because its Operation accounts for the callee.
	calls bool
}

// raisesOnlyByCall reports surfaces whose expressions cannot raise a value
// that a modeled handler catches. Index and overflow failures there abort or
// panic past every catch clause.
func raisesOnlyByCall(lang string) bool {
	return lang == "go" || lang == "rs" || lang == "swift"
}

// dynamicNames reports surfaces where reading an unbound name raises.
func dynamicNames(lang string) bool {
	switch lang {
	case "py", "rb", "php", "js", "ts", "tsx":
		return true
	}
	return false
}

func (ts throwSyntax) allInert(ns []*node) bool {
	return !slices.ContainsFunc(ns, func(n *node) bool { return !ts.inert(n) })
}

// inert reports whether evaluating n is proven not to throw.
func (ts throwSyntax) inert(n *node) bool {
	if n == nil {
		return true
	}
	switch kind(n) {
	case "comment", "line_comment", "block_comment",
		"true", "false", "none", "null", "nil", "undefined", "boolean", "boolean_literal", "null_literal", "nil_literal",
		"integer", "float", "number", "integer_literal", "real_literal", "float_literal", "number_literal", "int_literal",
		"decimal_integer_literal", "hex_integer_literal", "decimal_floating_point_literal", "character_literal", "char_literal",
		"pass_statement", "empty_statement", "break_statement", "continue_statement",
		"arrow_function", "function_expression", "func_literal", "lambda_literal", "anonymous_function",
		"function_definition", "function_declaration":
		return true
	case "string", "string_literal", "template_string", "encapsed_string", "line_string_literal":
		return len(extractInterpolations(n)) == 0
	case "identifier", "simple_identifier", "variable_name":
		return !dynamicNames(ts.lang) || ts.bound(ts.text(n))
	case "parenthesized_expression", "expression_statement", "return_statement", "argument_list", "arguments", "argument",
		"value_argument", "value_arguments", "expression_list", "list", "tuple", "array", "conditional_expression", "ternary_expression",
		"block", "statement_block", "statement_list", "compound_statement", "body_statement", "function_body",
		"lexical_declaration", "boolean_operator", "not_operator":
		return ts.allInert(children(n))
	case "unary_expression", "prefix_expression":
		return ts.unaryNot(n) && ts.allInert(children(n))
	case "binary_expression":
		return ts.inertOperator(exprOperatorText(ts.source, n)) && ts.allInert(children(n))
	case "object":
		return !slices.ContainsFunc(children(n), func(c *node) bool {
			return kind(c) != "pair" || kind(field(c, "key")) == "computed_property_name" || !ts.inert(field(c, "value"))
		})
	case "assignment", "assignment_expression":
		return field(n, "right") != nil && ts.simpleTarget(field(n, "left")) && ts.inert(field(n, "right"))
	case "variable_declarator":
		value := field(n, "value")
		if value == nil && n.NamedChildCount() == 2 {
			value = n.NamedChild(1)
		}
		return ts.simpleTarget(firstNode(field(n, "name"), n.NamedChild(0))) && ts.inert(value)
	case "local_variable_declaration":
		return !slices.ContainsFunc(children(n), func(c *node) bool { return kind(c) == "variable_declarator" && !ts.inert(c) })
	case "init_declarator":
		return kind(field(n.Parent(), "type")) == "primitive_type" && ts.simpleTarget(field(n, "declarator")) && ts.inert(field(n, "value"))
	case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression", "scoped_call_expression":
		return ts.calls && ts.inertCall(n)
	}
	return false
}

func (ts throwSyntax) unaryNot(n *node) bool {
	return n.ChildCount() == 2 && ts.text(n.Child(0)) == "!"
}

func (ts throwSyntax) inertOperator(op string) bool {
	switch op {
	case "&&", "||", "===", "!==":
		return true
	case "==", "!=":
		return ts.lang == "java"
	}
	return false
}

func (ts throwSyntax) simpleTarget(n *node) bool {
	switch kind(n) {
	case "identifier", "simple_identifier", "variable_name":
		return true
	}
	return false
}

// inertCall covers argument evaluation and callee lookup. A callee reached
// through anything but plain names or another call may fail before the call.
func (ts throwSyntax) inertCall(n *node) bool {
	for _, c := range children(n) {
		switch kind(c) {
		case "argument_list", "arguments", "value_arguments", "call_suffix":
			if !ts.allInert(children(c)) {
				return false
			}
		default:
			if !ts.inertCallee(c) {
				return false
			}
		}
	}
	return true
}

func (ts throwSyntax) inertCallee(n *node) bool {
	switch kind(n) {
	case "identifier", "simple_identifier", "property_identifier", "field_identifier", "variable_name", "name", "constant",
		"this", "self", "this_expression", "scope_resolution", "qualified_identifier", "qualified_name", "type_arguments":
		return true
	case "attribute", "member_expression", "member_access_expression", "field_access", "field_expression", "navigation_expression", "navigation_suffix":
		return !slices.ContainsFunc(children(n), func(c *node) bool { return !ts.inertCallee(c) })
	case "call", "call_expression", "method_invocation", "invocation_expression", "function_call_expression", "member_call_expression", "scoped_call_expression":
		return ts.inertCall(n)
	}
	return false
}

// implicitThrow reports whether the statement n can raise outside the
// operations and checks that lowering records for it. Statements that own
// other statements answer only for their own header.
func (b *builder) implicitThrow(n *node) bool {
	if raisesOnlyByCall(b.lang) {
		return false
	}
	ts := throwSyntax{source: b.source, bound: func(name string) bool { return b.shadow[name] }, calls: true}
	switch kind(n) {
	case "block", "statement_block", "statement_list", "statements", "compound_statement", "expression_statement",
		"lexical_declaration", "variable_declaration", "local_variable_declaration", "declaration", "local_declaration_statement",
		"parenthesized_expression", "parenthesized_statements", "function_body", "body_statement", "block_body", "then", "do", "else", "ensure",
		"else_clause", "finally_clause", "finally_block", "except_clause", "catch_clause", "catch_block",
		"try_statement", "try_with_resources_statement", "try_expression", "begin", "labeled_statement",
		"raise_statement", "throw_statement", "throw_expression", "function_definition", "function_declaration",
		"type_identifier", "integral_type", "floating_point_type", "boolean_type", "primitive_type", "predefined_type", "implicit_type",
		"generic_type", "array_type", "scoped_type_identifier", "modifiers", "modifier", "catch_formal_parameter", "catch_declaration":
		return false
	case "assert_statement":
		return !ts.allInert(children(n))
	case "if_statement", "if_expression", "elif_clause", "else_if_clause", "if", "elsif", "unless", "if_modifier", "unless_modifier",
		"while_statement", "while_expression", "while", "until", "do_statement":
		return !ts.inert(firstNode(field(n, "condition"), n.NamedChild(0)))
	}
	return !ts.inert(n)
}

// provesNoThrow reports whether every invocation of a declaration completes
// without raising. It rejects bodies that call anything, so the proof never
// depends on a callee that lowering could not resolve.
func (s source) provesNoThrow(decl *node, params []string, body *node) bool {
	if kind(decl.Parent()) == "decorated_definition" || kind(decl.PrevNamedSibling()) == "decorator" {
		return false
	}
	for _, p := range children(field(decl, "parameters")) {
		// Destructuring, evaluated defaults and PHP type coercion run on entry.
		if s.lang != "py" && field(p, "value") != nil || kind(field(p, "pattern")) == "object_pattern" || kind(field(p, "pattern")) == "array_pattern" {
			return false
		}
		switch kind(p) {
		case "object_pattern", "array_pattern", "assignment_pattern", "decorator":
			return false
		}
		if s.lang == "php" && field(p, "type") != nil {
			return false
		}
	}
	if s.lang == "php" && field(decl, "return_type") != nil {
		return false
	}
	locals := slices.Clone(params)
	ts := throwSyntax{source: s, bound: func(name string) bool { return slices.Contains(locals, name) }}
	for _, st := range children(body) {
		if !ts.inert(st) {
			return false
		}
		if inner := st.NamedChild(0); kind(st) == "expression_statement" && kind(inner) == "assignment" {
			locals = append(locals, s.text(field(inner, "left")))
		} else if kind(st) == "lexical_declaration" {
			for _, d := range children(st) {
				locals = append(locals, s.text(field(d, "name")))
			}
		}
	}
	return true
}

// mayThrow reports whether the call is not proven to complete normally. A
// purity or completeness summary is no such proof, because both admit
// arithmetic and unresolved callees.
func (o *Operation) mayThrow() bool {
	if o.Summary == nil {
		return !o.Total
	}
	return o.Unknown || !o.cannotThrow
}
