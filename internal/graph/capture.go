package graph

import (
	"maps"
	"slices"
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
	case "lambda_expression", "anonymous_method_expression", "anonymous_function", "do_block",
		"function_definition", "function_declaration", "generator_function", "generator_function_declaration",
		"local_function_statement", "method_definition", "method_declaration":
		return true
	}
	return false
}

// nestedFunction lowers a function declared inside a body. One that a test
// never names keeps its checks as uninvoked. Any other can write the bindings
// it captures whenever it runs.
func (ci captureInvalidator) nestedFunction(u *unit, n *node, depth int, add func(event)) {
	b := ci.b
	name := b.text(field(n, "name"))
	if name == "" {
		return
	}
	if u.test && b.usedLocals != nil && !b.usedLocals[name] {
		for _, e := range b.collectIdleChecks(u, functionBody(n), depth) {
			add(e)
		}
		return
	}
	if u.test {
		ci.walkCapturedWrites(n, nil, captureScope{}, add)
	}
	add(event{op: "bind", declare: true, names: []string{name}, args: []term{{at: b.span(n), kind: "closure", raw: name}}})
}

// opensScope adds the closure forms whose node kind means something else on
// other surfaces.
func (ci captureInvalidator) opensScope(n *node) bool {
	return isClosureScope(n) || ci.b.lang == "rb" && kind(n) == "block"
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
			} else {
				addIdent(p.NamedChild(0))
			}
		case "variable_declaration", "lambda_function_type", "lambda_function_type_parameters":
			for _, ch := range children(p) {
				walkParam(ch)
			}
		case "lambda_parameter":
			addIdent(field(p, "name"))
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
		case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters", "function_value_parameters", "closure_parameters", "tuple_pattern", "array_pattern", "object_pattern", "pair_pattern":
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
		case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters",
			"function_value_parameters", "parameter", "lambda_function_type":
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
		for _, ch := range children(n) {
			if kind(ch) == "variable_declaration" {
				l = ch.NamedChild(0)
			}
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
	if ci.opensScope(n) {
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
			case "formal_parameters", "parameter_list", "lambda_parameters", "implicit_parameter_list", "block_parameters", "parameters", "function_value_parameters", "parameter", "lambda_function_type", "anonymous_function_use_clause":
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
		} else if (kind(n) == "variable_declarator" || kind(n) == "property_declaration") && n.NamedChildCount() >= 2 {
			ci.walkCapturedWrites(n.NamedChild(n.NamedChildCount()-1), shadowed, capScope, add)
		}
		if shadowed != nil {
			ci.collectDeclNames(n, shadowed)
		}
		return
	case "assignment":
		ci.assign(n, shadowed, capScope, add)
	case "update_expression", "inc_statement", "dec_statement", "augmented_assignment", "augmented_assignment_expression", "compound_assignment_expr", "assignment_expression", "assignment_statement", "operator_assignment":
		if n.NamedChildCount() > 0 {
			ci.emitInvalidateIfUnshadowed(n.NamedChild(0), shadowed, capScope, add)
		}
	case "postfix_unary_expression", "prefix_unary_expression", "unary_expression":
		if ci.hasIncDecToken(n) && n.NamedChildCount() > 0 {
			ci.emitInvalidateIfUnshadowed(n.NamedChild(0), shadowed, capScope, add)
		}
	}
	for _, ch := range children(n) {
		ci.walkCapturedWrites(ch, shadowed, capScope, add)
	}
}

// assign handles the plain assignment of surfaces that spell it without a
// declaration. A Ruby block that assigns a name its test has not bound creates
// a local of its own.
func (ci captureInvalidator) assign(n *node, shadowed map[string]bool, capScope captureScope, add func(event)) {
	for _, lhs := range unpack(n.NamedChild(0)) {
		if kind(lhs) == "directly_assignable_expression" && lhs.NamedChildCount() == 1 {
			lhs = lhs.NamedChild(0)
		}
		if name := ci.b.text(lhs); ci.b.lang == "rb" && kind(lhs) == "identifier" && !ci.b.shadow[name] {
			if shadowed != nil {
				shadowed[name] = true
			}
			continue
		}
		ci.emitInvalidateIfUnshadowed(lhs, shadowed, capScope, add)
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
		if ci.opensScope(c) {
			ci.walkCapturedWrites(c, nil, captureScope{}, add)
			return false
		}
		return true
	})
}

// hoistedWrites invalidates the bindings written by functions that stmt names
// before their declaration appears later in the same block.
func (ci captureInvalidator) hoistedWrites(stmt *node, later []*node, add func(event)) {
	if ci.b.bindings == nil || ci.b.bindings.web == nil {
		return
	}
	var hoisted map[string]*node
	for _, n := range later {
		if kind(n) == "function_declaration" || kind(n) == "generator_function_declaration" {
			if hoisted == nil {
				hoisted = map[string]*node{}
			}
			hoisted[ci.b.text(field(n, "name"))] = n
		}
	}
	if hoisted == nil {
		return
	}
	traverse(stmt, func(n *node) bool {
		if kind(n) == "identifier" || kind(n) == "shorthand_property_identifier" {
			name := ci.b.text(n)
			ci.walkCapturedWrites(hoisted[name], nil, captureScope{}, add)
			delete(hoisted, name)
		}
		return len(hoisted) > 0
	})
}

// pythonClosureCapture reports the bindings a nested def can rebind. Python
// makes every other assigned name local to the def.
func pythonClosureCapture(b *builder, fn *node, outer captureScope) captureScope {
	if kind(fn) != "function_definition" {
		return outer
	}
	nonlocal := map[string]bool{}
	traverse(field(fn, "body"), func(n *node) bool {
		if kind(n) == "nonlocal_statement" {
			for _, name := range children(n) {
				nonlocal[b.text(name)] = true
			}
		}
		return !isClosureScope(n)
	})
	return captureScope{restrictByRef: true, byRef: nonlocal}
}

// escapeIndex finds functions whose verification the lowered events omit.
type escapeIndex struct {
	b *builder
}

// finish completes the events of a test body. It reports the callbacks that
// the body hands away, because the code that receives one decides whether it
// runs.
func (x escapeIndex) finish(u *unit, body *node, events []event) []event {
	return append(x.verifyingCallbacks(u, body, events), detachStaticChecks(events)...)
}

func (x escapeIndex) verifyingCallbacks(u *unit, body *node, events []event) []event {
	b := x.b
	var lowered, unknown []Span
	eachEvent(events, func(e event) {
		lowered = append(lowered, e.at)
		if e.op == "unknown" {
			unknown = append(unknown, e.at)
		}
	})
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
		modeled := slices.ContainsFunc(lowered, func(s Span) bool { return s.Start >= at.Start && s.End <= at.End }) ||
			slices.ContainsFunc(unknown, func(s Span) bool { return s.Start <= at.Start && at.End <= s.End })
		if !modeled && x.verifies(u, fn) {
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
	events := b.block(&probe, body, 1)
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
