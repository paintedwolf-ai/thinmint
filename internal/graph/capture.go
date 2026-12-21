package graph

import (
	"maps"
	"strings"
)

// captureInvalidator walks closure bodies to invalidate outer lexical bindings
// written inside callbacks or lambdas without crossing shadowed parameters.
type captureInvalidator struct {
	b *builder
}

func (ci captureInvalidator) hasIncDecToken(n *node) bool {
	b := ci.b
	for i := uint(0); i < n.ChildCount(); i++ {
		ch := n.Child(i)
		if !ch.IsNamed() {
			if tok := b.text(ch); tok == "++" || tok == "--" {
				return true
			}
		}
	}
	return false
}

func isClosureScope(n *node) bool {
	if isClosureLiteral(n) {
		return true
	}
	switch kind(n) {
	case "lambda_expression", "anonymous_method_expression", "anonymous_function", "do_block", "function_definition", "function_declaration":
		return true
	}
	return false
}

// captureScope describes which outer bindings a closure may mutate. The zero
// value allows all unshadowed outer bindings to be mutated directly or through
// member writes (default lexical capture).
type captureScope struct {
	restrictByRef bool
	byRef         map[string]bool
	restrictByVal bool
	byVal         map[string]bool
}

func (c captureScope) allowsDirect(name string) bool {
	if !c.restrictByRef {
		return true
	}
	return name != "" && c.byRef[name]
}

func (c captureScope) allowsMember(name string) bool {
	if !c.restrictByRef || !c.restrictByVal {
		return true
	}
	return name != "" && (c.byRef[name] || c.byVal[name])
}

func (ci captureInvalidator) walkClosureParams(n *node, inner map[string]bool, capScope captureScope, add func(event)) {
	b := ci.b
	if n == nil {
		return
	}
	addIdent := func(id *node) {
		if id == nil {
			return
		}
		switch kind(id) {
		case "identifier", "simple_identifier", "variable_name":
			if name := b.text(id); name != "" {
				inner[name] = true
			}
		}
	}
	var walkParam func(*node)
	walkParam = func(p *node) {
		if p == nil {
			return
		}
		switch kind(p) {
		case "identifier", "simple_identifier", "variable_name":
			addIdent(p)
		case "assignment_pattern":
			if def := field(p, "right"); def != nil {
				ci.walkCapturedWrites(def, inner, capScope, add)
			}
			walkParam(field(p, "left"))
		case "parameter", "required_parameter", "optional_parameter", "typed_parameter", "default_parameter", "simple_parameter", "parameter_declaration", "implicit_parameter":
			if def := field(p, "value"); def != nil {
				ci.walkCapturedWrites(def, inner, capScope, add)
			} else if def := field(p, "default_value"); def != nil {
				ci.walkCapturedWrites(def, inner, capScope, add)
			}
			if name := field(p, "name"); name != nil {
				addIdent(name)
			} else if pat := field(p, "pattern"); pat != nil {
				walkParam(pat)
			}
		case "pattern":
			if id := field(p, "bound_identifier"); id != nil {
				addIdent(id)
				return
			}
			for _, ch := range children(p) {
				walkParam(ch)
			}
		case "shorthand_property_identifier_pattern":
			if name := b.text(p); name != "" {
				inner[name] = true
			}
		case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters", "tuple_pattern", "array_pattern", "object_pattern", "pair_pattern":
			for _, ch := range children(p) {
				walkParam(ch)
			}
		}
	}
	if p := field(n, "parameter"); p != nil {
		walkParam(p)
	}
	if p := field(n, "parameters"); p != nil {
		walkParam(p)
		return
	}
	for _, ch := range children(n) {
		switch kind(ch) {
		case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters":
			walkParam(ch)
		}
	}
}

func (ci captureInvalidator) collectDeclNames(n *node, dst map[string]bool) {
	b := ci.b
	l := field(n, "left")
	if l == nil {
		l = field(n, "name")
		if l == nil {
			l = field(n, "pattern")
		}
		if l == nil {
			l = field(n, "declarator")
		}
	}
	if l == nil {
		return
	}
	for _, lhs := range unpack(l) {
		if kind(lhs) == "pattern" {
			if id := field(lhs, "bound_identifier"); id != nil {
				lhs = id
			}
		}
		if kind(n) == "init_declarator" {
			if id := cppDeclaratorIdent(lhs); id != nil {
				lhs = id
			}
		}
		switch kind(lhs) {
		case "identifier", "simple_identifier", "variable_name":
			if name := b.text(lhs); name != "" {
				dst[name] = true
			}
		}
	}
}

func (ci captureInvalidator) invalidateCapturedWrites(root *node, add func(event)) {
	ci.walkCapturedWrites(root, nil, captureScope{}, add)
}

func (ci captureInvalidator) walkCapturedWrites(n *node, shadowed map[string]bool, capScope captureScope, add func(event)) {
	b := ci.b
	if n == nil {
		return
	}
	if isClosureScope(n) {
		inner := maps.Clone(shadowed)
		if inner == nil {
			inner = map[string]bool{}
		}
		ci.walkClosureParams(n, inner, capScope, add)
		bodyCap := capScope
		if b.adapter.closureCapture != nil {
			bodyCap = b.adapter.closureCapture(b, n, capScope)
		}
		if body := field(n, "body"); body != nil {
			ci.walkCapturedWrites(body, inner, bodyCap, add)
			return
		}
		for _, ch := range children(n) {
			switch kind(ch) {
			case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters", "anonymous_function_use_clause":
				continue
			}
			if p := field(n, "parameter"); p != nil && ch.Id() == p.Id() {
				continue
			}
			ci.walkCapturedWrites(ch, inner, bodyCap, add)
		}
		return
	}
	switch kind(n) {
	case "block", "statement_block", "statement_list", "statements", "compound_statement", "body_statement", "block_body",
		"for_statement", "for_in_statement", "enhanced_for_statement", "for_range_loop", "foreach_statement", "for_expression",
		"while_statement", "while_expression", "catch_clause", "except_clause", "catch_block":
		inner := maps.Clone(shadowed)
		if inner == nil {
			inner = map[string]bool{}
		}
		for _, ch := range children(n) {
			ci.walkCapturedWrites(ch, inner, capScope, add)
		}
		return
	case "variable_declarator", "let_declaration", "const_item", "short_var_declaration", "var_spec", "init_declarator", "property_declaration":
		if r := field(n, "value"); r != nil {
			ci.walkCapturedWrites(r, shadowed, capScope, add)
		} else if r := field(n, "right"); r != nil {
			ci.walkCapturedWrites(r, shadowed, capScope, add)
		} else if kind(n) == "variable_declarator" && n.NamedChildCount() >= 2 {
			ci.walkCapturedWrites(n.NamedChild(n.NamedChildCount()-1), shadowed, capScope, add)
		}
		if shadowed != nil {
			ci.collectDeclNames(n, shadowed)
		}
		return
	case "update_expression", "inc_statement", "dec_statement", "augmented_assignment", "augmented_assignment_expression", "assignment_expression", "assignment_statement", "operator_assignment":
		if n.NamedChildCount() > 0 {
			ci.emitInvalidateIfUnshadowed(n.NamedChild(0), shadowed, capScope, add)
		}
	case "postfix_unary_expression", "prefix_unary_expression":
		if ci.hasIncDecToken(n) && n.NamedChildCount() > 0 {
			ci.emitInvalidateIfUnshadowed(n.NamedChild(0), shadowed, capScope, add)
		}
	}
	for _, ch := range children(n) {
		ci.walkCapturedWrites(ch, shadowed, capScope, add)
	}
}

// resolveWriteTarget walks index/subscript and member chains on a write LHS to
// find its base binding and whether the write goes through a member projection.
// Subscripting a value (e.g. $arr[] = v) does not set viaMember, whereas
// mutating a property or a subscripted property (e.g. $box->items[] = v) does.
func resolveWriteTarget(t term) (rootName string, viaMember bool, ok bool) {
	cur := t
	for depth := 0; depth < 16; depth++ {
		switch cur.kind {
		case "id":
			return cur.raw, viaMember, cur.raw != ""
		case "member":
			viaMember = true
			if cur.receiver != "" {
				return cur.receiver, true, true
			}
			if len(cur.args) > 0 {
				cur = cur.args[0]
				continue
			}
			return "", true, false
		case "expression":
			if cur.name == "index" && len(cur.args) > 0 {
				cur = cur.args[0]
				continue
			}
			return "", viaMember, false
		default:
			return "", viaMember, false
		}
	}
	return "", viaMember, false
}

func (ci captureInvalidator) emitInvalidateIfUnshadowed(lhs *node, shadowed map[string]bool, capScope captureScope, add func(event)) {
	b := ci.b
	if lhs == nil {
		return
	}
	t := b.term(lhs, 0)
	rootName, viaMember, resolved := resolveWriteTarget(t)
	if !resolved {
		// Unsupported write target: preserve uncertainty whenever the closure
		// can capture any outer binding, without blanket-invalidating locals.
		if !capScope.restrictByRef || len(capScope.byRef) > 0 || len(capScope.byVal) > 0 {
			add(event{op: "invalidate", args: []term{t}})
		}
		return
	}
	if shadowed != nil && shadowed[rootName] {
		return
	}
	if !viaMember {
		if !capScope.allowsDirect(rootName) {
			return
		}
	} else {
		if !capScope.allowsMember(rootName) {
			return
		}
	}
	add(event{op: "invalidate", args: []term{t}})
}

func (ci captureInvalidator) invalidateClosureWrites(call *node, add func(event)) {
	traverse(call, func(c *node) bool {
		if isClosureScope(c) {
			ci.walkCapturedWrites(c, nil, captureScope{}, add)
			return false
		}
		return true
	})
}
