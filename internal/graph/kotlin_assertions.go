package graph

import (
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func kotlinArgValue(arg *node) *node {
	if kind(arg) != "value_argument" {
		return arg
	}
	switch arg.NamedChildCount() {
	case 1:
		return arg.NamedChild(0)
	case 2:
		return arg.NamedChild(1)
	}
	return arg
}

func kotlinUnpackCall(n *node) (callee *node, typeArgs []*node, args []*node, trailingLambda *node) {
	if n == nil || kind(n) != "call_expression" {
		return nil, nil, nil, nil
	}
	ch := children(n)
	if len(ch) == 0 {
		return nil, nil, nil, nil
	}
	// Trailing lambda on an argumented call parses as nested call_expression:
	// (call_expression (call_expression callee value_arguments) (annotated_lambda (lambda_literal)))
	if kind(ch[0]) == "call_expression" && len(ch) == 2 && kind(ch[1]) == "annotated_lambda" {
		callee, typeArgs, args, _ = kotlinUnpackCall(ch[0])
		for _, lc := range children(ch[1]) {
			if kind(lc) == "lambda_literal" {
				trailingLambda = lc
				break
			}
		}
		return callee, typeArgs, args, trailingLambda
	}
	callee = ch[0]
	for _, c := range ch[1:] {
		switch kind(c) {
		case "type_arguments":
			for _, tp := range children(c) {
				if kind(tp) == "type_projection" && tp.NamedChildCount() > 0 {
					typeArgs = append(typeArgs, tp.NamedChild(0))
				} else {
					typeArgs = append(typeArgs, tp)
				}
			}
		case "value_arguments":
			args = append(args, children(c)...)
		case "annotated_lambda":
			for _, lc := range children(c) {
				if kind(lc) == "lambda_literal" {
					trailingLambda = lc
					break
				}
			}
		}
	}
	return callee, typeArgs, args, trailingLambda
}

// kotlinNestedAngleBinary reports whether tree-sitter-kotlin parsed a nested
// `(binary_expression (binary_expression ... "<" ...) ">" ...)` shape, which is
// ambiguous with generic type-argument syntax and is kept conservative rather
// than treated as a discarded comparison.
func (s source) kotlinNestedAngleBinary(n *node) bool {
	if kind(n) != "binary_expression" || n.ChildCount() != 3 || s.text(n.Child(1)) != ">" {
		return false
	}
	left := field(n, "left")
	return kind(left) == "binary_expression" && left.ChildCount() == 3 && s.text(left.Child(1)) == "<"
}

// kotlinUnpackGenericTrailingLambda recognizes `callee<Type> { ... }`, which
// tree-sitter-kotlin parses as `(binary_expression (binary_expression callee "<" Type) ">" lambda_literal)`.
func (s source) kotlinUnpackGenericTrailingLambda(n *node) (callee *node, typeArg *node, lambda *node, ok bool) {
	if !s.kotlinNestedAngleBinary(n) {
		return nil, nil, nil, false
	}
	right := field(n, "right")
	if kind(right) != "lambda_literal" {
		return nil, nil, nil, false
	}
	left := field(n, "left")
	return field(left, "left"), field(left, "right"), right, true
}

func (b *builder) kotlinIsLocalMethod(n *node, name string) bool {
	if b.kotlinClasses == nil {
		return false
	}
	for cls := kotlinEnclosingClass(n); cls != nil; cls = kotlinEnclosingClass(cls) {
		if info := b.kotlinClasses.byID[cls.Id()]; info != nil && info.methods[name] {
			return true
		}
	}
	return false
}

func (b *builder) kotlinShadowed(n *node, obj, method string) bool {
	if obj == "" {
		return b.shadow[method] || b.kotlinIsLocalMethod(n, method)
	}
	return b.shadow[obj]
}

func (s source) kotlinCalleeParts(callee *node) (objNode *node, objText, method string, ok bool) {
	switch kind(callee) {
	case "identifier":
		return nil, "", kotlinUnwrapName(s.text(callee)), true
	case "navigation_expression":
		if callee.NamedChildCount() < 2 {
			return nil, "", "", false
		}
		objNode = callee.NamedChild(0)
		method = kotlinUnwrapName(s.text(callee.NamedChild(callee.NamedChildCount() - 1)))
		if kotlinIsStaticReceiver(objNode) {
			objText = s.text(objNode)
		}
		return objNode, objText, method, true
	}
	return nil, "", "", false
}

func kotlinIsStaticReceiver(n *node) bool {
	switch kind(n) {
	case "identifier":
		return true
	case "navigation_expression":
		if n.NamedChildCount() < 2 {
			return false
		}
		return kotlinIsStaticReceiver(n.NamedChild(0)) && kind(n.NamedChild(n.NamedChildCount()-1)) == "identifier"
	}
	return false
}

// kotlinLabeledArgs keeps argument names; a trailing lambda is the last argument.
func kotlinLabeledArgs(s source, rawArgs []*node, trailingLambda *node) []callArg {
	out := make([]callArg, 0, len(rawArgs)+1)
	for _, a := range rawArgs {
		arg := callArg{value: kotlinArgValue(a)}
		if kind(a) == "value_argument" && a.NamedChildCount() == 2 {
			arg.label = kotlinUnwrapName(s.text(a.NamedChild(0)))
		}
		out = append(out, arg)
	}
	if trailingLambda != nil {
		out = append(out, callArg{value: trailingLambda})
	}
	return out
}

// kotlinTypeSyntax reads declared types of properties and parameters.
var kotlinTypeSyntax = &typeSyntax{
	call: "call_expression", toText: ".toString()",
	literals: map[string]string{
		"string_literal": fw.Text, "multiline_string_literal": fw.Text,
		"number_literal": fw.Integer, "float_literal": fw.Real, "lambda_literal": fw.Callable,
	},
	types: map[string]string{
		"String": fw.Text, "String?": fw.Text, "() -> String": fw.Callable,
		"Double": fw.Real, "Float": fw.Real, "Int": fw.Integer, "Long": fw.Integer,
	},
	declares: func(s source, n *node, name string) (string, *node, bool) {
		// A declaration is a name followed by an optional type.
		named := func(d *node) (typ string, ok bool) {
			parts := children(d)
			for i, c := range parts {
				if kind(c) == "identifier" {
					if i+1 < len(parts) {
						typ = s.text(parts[i+1])
					}
					return typ, kotlinUnwrapName(s.text(c)) == name
				}
			}
			return "", false
		}
		switch kind(n) {
		case "property_declaration":
			parts := children(n)
			for i, c := range parts {
				if kind(c) != "variable_declaration" {
					continue
				}
				typ, ok := named(c)
				if ok && typ == "" && i+1 < len(parts) {
					return "", parts[i+1], true
				}
				return typ, nil, ok
			}
		case "variable_declaration":
			typ, ok := named(n)
			return typ, nil, ok
		case "function_value_parameters", "lambda_parameters", "class_parameters":
			for _, c := range children(n) {
				if typ, ok := named(c); ok {
					return typ, nil, true
				}
			}
		case "primary_constructor":
			for _, c := range children(n) {
				for _, p := range children(c) {
					if typ, ok := named(p); ok && kind(p) == "class_parameter" {
						return typ, nil, true
					}
				}
			}
		}
		return "", nil, false
	},
}

// kotlinInfixMatcher applies a matcher built by an infix function, such as a
// value with a tolerance, in place of the expected value.
func (b *builder) kotlinInfixMatcher(e fw.Entry, actual, matcher *node) (event, bool) {
	for kind(matcher) == "parenthesized_expression" && matcher.NamedChildCount() == 1 {
		matcher = matcher.NamedChild(0)
	}
	if kind(matcher) != "infix_expression" || matcher.NamedChildCount() != 3 {
		return event{}, false
	}
	op := kotlinUnwrapName(b.text(matcher.NamedChild(1)))
	if b.kotlinShadowed(matcher, "", op) {
		return event{}, false
	}
	_, _, m, _, ok := b.kotlinImports.resolveCall(b.source, "", op)
	if !ok || m.Effect != fw.Check {
		return event{}, false
	}
	if e.Kind != "equal" {
		return unmodeledCheck(b.source, e, []*node{actual, matcher}), true
	}
	return b.apply(m, []*node{actual, matcher.NamedChild(0), matcher.NamedChild(2)}), true
}

func (b *builder) kotlinLowerCall(u *unit, n *node, add func(event)) bool {
	if b.kotlinImports == nil {
		return false
	}

	switch kind(n) {
	case "infix_expression":
		if n.NamedChildCount() != 3 {
			return false
		}
		left, opNode, right := n.NamedChild(0), n.NamedChild(1), n.NamedChild(2)
		op := kotlinUnwrapName(b.text(opNode))
		if b.kotlinShadowed(n, "", op) {
			return false
		}
		_, _, entry, _, ok := b.kotlinImports.resolveCall(b.source, "", op)
		if !ok || entry.Kind == "allclose" { // builds a matcher, asserts nothing
			return false
		}
		if entry.Effect == fw.Check || entry.Effect == fw.Interaction {
			check, matched := b.kotlinInfixMatcher(entry, left, right)
			if !matched {
				check = b.apply(entry, []*node{left, right})
			}
			check.at = b.span(n)
			check.expr = b.text(n)
			add(check)
			return true
		}
		return false

	case "binary_expression":
		callee, typeArg, lambda, ok := b.kotlinUnpackGenericTrailingLambda(n)
		if !ok {
			return false
		}
		_, objText, method, partsOK := b.kotlinCalleeParts(callee)
		if !partsOK || b.kotlinShadowed(n, objText, method) {
			return false
		}
		_, _, entry, _, resolved := b.kotlinImports.resolveCall(b.source, objText, method)
		if !resolved {
			return false
		}
		if entry.Effect == fw.Check || entry.Effect == fw.Interaction {
			check := b.apply(entry, []*node{typeArg, lambda})
			check.at = b.span(n)
			check.expr = b.text(n)
			add(check)
			return true
		}
		return false

	case "call_expression":
		return b.kotlinLowerCallExpr(u, n, add)
	}
	return false
}

func (b *builder) kotlinLowerCallExpr(u *unit, n *node, add func(event)) bool {
	callee, typeArgs, rawArgs, trailingLambda := kotlinUnpackCall(n)
	if callee == nil {
		return false
	}

	// Fluent assertion or Mockito verification chains:
	// assertThat(x).isEqualTo(3), verify(m, times(1)).run(), etc.
	if kind(callee) == "navigation_expression" && callee.NamedChildCount() >= 2 && kind(callee.NamedChild(0)) == "call_expression" {
		var chain []*node
		for cur := n; kind(cur) == "call_expression"; {
			chain = append(chain, cur)
			c, _, _, _ := kotlinUnpackCall(cur)
			if kind(c) == "navigation_expression" && c.NamedChildCount() >= 2 && kind(c.NamedChild(0)) == "call_expression" {
				cur = c.NamedChild(0)
				continue
			}
			break
		}
		for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
			chain[i], chain[j] = chain[j], chain[i]
		}
		root := chain[0]
		rootCallee, _, _, _ := kotlinUnpackCall(root)
		_, rootObj, rootMethod, ok := b.kotlinCalleeParts(rootCallee)
		if ok && !b.kotlinShadowed(root, rootObj, rootMethod) {
			if t, _, _, role, resolved := b.kotlinImports.resolveCall(b.source, rootObj, rootMethod); resolved && role != "" {
				return b.kotlinLowerFluent(t, role, chain, n, add)
			}
		}
	}

	objNode, objText, method, partsOK := b.kotlinCalleeParts(callee)
	if !partsOK {
		return false
	}

	// Kotest dot-called extension matchers: f(1).shouldBe(3), x.shouldNotBeNull(), etc.
	if objNode != nil && !b.kotlinShadowed(n, "", method) {
		if t, _, entry, _, ok := b.kotlinImports.resolveCall(b.source, "", method); ok && t.Framework == "kotest" {
			if entry.Effect == fw.Check || entry.Effect == fw.Interaction {
				vals := make([]*node, 0, len(rawArgs)+2)
				vals = append(vals, objNode)
				for _, a := range rawArgs {
					vals = append(vals, kotlinArgValue(a))
				}
				if trailingLambda != nil {
					vals = append(vals, trailingLambda)
				}
				if entry.Kind == "type" && len(typeArgs) > 0 && len(vals) == 1 {
					vals = append(vals, typeArgs[0])
				}
				var check event
				matched := false
				if len(vals) == 2 {
					check, matched = b.kotlinInfixMatcher(entry, vals[0], vals[1])
				}
				if !matched {
					check = b.apply(entry, vals)
				}
				check.at = b.span(n)
				check.expr = b.text(n)
				add(check)
				return true
			}
		}
	}

	// Class-qualified or top-level imported framework calls.
	if objNode != nil && objText == "" {
		return false
	}
	if b.kotlinShadowed(n, objText, method) {
		return false
	}
	t, bind, entry, role, ok := b.kotlinImports.resolveCall(b.source, objText, method)
	if !ok {
		return false
	}

	if role == "hamcrest" {
		vals := make([]*node, 0, len(rawArgs))
		for _, a := range rawArgs {
			vals = append(vals, kotlinArgValue(a))
		}
		return b.kotlinLowerHamcrest(t, n, vals, add)
	}

	switch entry.Effect {
	case fw.Check, fw.Interaction:
		args := kotlinLabeledArgs(b.source, rawArgs, trailingLambda)
		if entry.Kind == "type" && len(typeArgs) > 0 && len(args) >= 1 {
			args = []callArg{args[0], {value: typeArgs[0]}}
		}
		check := applyBound(b.source, bind, entry, args, b.span(n), add)
		check.at = b.span(n)
		check.expr = b.text(n)
		add(check)
		return true
	case fw.Failure:
		if entry.Fatal {
			add(event{op: "fail", at: b.span(n)})
		} else {
			add(event{op: "nonfatal", at: b.span(n)})
		}
		return true
	case fw.Skip:
		u.skipped = true
		add(event{op: "skip", at: b.span(n)})
		return true
	case fw.None:
		return true
	}
	return false
}

func (b *builder) kotlinCallArgs(n *node) []*node {
	_, _, rawArgs, lambda := kotlinUnpackCall(n)
	vals := make([]*node, 0, len(rawArgs)+1)
	for _, a := range rawArgs {
		vals = append(vals, kotlinArgValue(a))
	}
	if lambda != nil {
		vals = append(vals, lambda)
	}
	return vals
}

func (b *builder) kotlinStepMethod(step *node) string {
	callee, _, _, _ := kotlinUnpackCall(step)
	if kind(callee) == "navigation_expression" && callee.NamedChildCount() >= 2 {
		return kotlinUnwrapName(b.text(callee.NamedChild(callee.NamedChildCount() - 1)))
	}
	return ""
}

func (b *builder) kotlinLowerFluent(t *fw.Table, role string, chain []*node, outer *node, add func(event)) bool {
	rootArgs := b.kotlinCallArgs(chain[0])

	switch role {
	case "mockito-verify":
		allArgs := append([]*node{}, rootArgs...)
		for _, step := range chain[1:] {
			allArgs = append(allArgs, b.kotlinCallArgs(step)...)
		}
		add(event{
			op:   "check",
			name: "interaction",
			at:   b.span(outer),
			expr: b.text(outer),
			args: b.terms(allArgs, 0),
		})
		return true

	case "assertj-throws":
		allArgs := append([]*node{}, rootArgs...)
		for _, step := range chain[1:] {
			allArgs = append(allArgs, b.kotlinCallArgs(step)...)
		}
		add(event{
			op:    "check",
			name:  "throws",
			at:    b.span(outer),
			expr:  b.text(outer),
			fatal: true,
			args:  b.terms(allArgs, 0),
		})
		return true

	case "truth-msg":
		if len(chain) < 3 {
			add(event{op: "check", name: "condition", at: b.span(outer), expr: b.text(outer), args: b.terms(rootArgs, 0)})
			return true
		}
		thatArgs := b.kotlinCallArgs(chain[1])
		if len(thatArgs) == 0 {
			add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
			return true
		}
		return b.kotlinLowerFluentSteps(t, thatArgs[0], chain[2:], outer, add)

	case "assertj", "truth":
		if len(rootArgs) == 0 {
			add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
			return true
		}
		return b.kotlinLowerFluentSteps(t, rootArgs[0], chain[1:], outer, add)
	}
	return false
}

func (b *builder) kotlinLowerFluentSteps(t *fw.Table, actual *node, steps []*node, outer *node, add func(event)) bool {
	emitted := false
	for _, step := range steps {
		method := b.kotlinStepMethod(step)
		stepArgs := b.kotlinCallArgs(step)
		entry, listed := t.Lookup(method)
		if !listed {
			add(event{
				op:   "check",
				name: "condition",
				at:   b.span(step),
				expr: b.text(outer),
				args: b.terms(append([]*node{actual}, stepArgs...), 0),
			})
			emitted = true
			continue
		}
		if entry.Effect == fw.None {
			continue
		}
		if entry.Effect == fw.Check || entry.Effect == fw.Interaction {
			check := b.apply(entry, append([]*node{actual}, stepArgs...))
			check.at = b.span(step)
			check.expr = b.text(outer)
			add(check)
			emitted = true
		}
	}
	if !emitted {
		add(event{op: "check", name: "condition", at: b.span(outer), expr: b.text(outer), args: []term{b.term(actual, 0)}})
	}
	return true
}

func (b *builder) kotlinLowerHamcrest(t *fw.Table, n *node, args []*node, add func(event)) bool {
	var actual, matcher *node
	switch len(args) {
	case 2:
		actual, matcher = args[0], args[1]
	case 3:
		actual, matcher = args[1], args[2]
	default:
		add(event{op: "check", name: "condition", at: b.span(n), expr: b.text(n), args: b.terms(args, 0)})
		return true
	}

	neg := false
	cur := matcher
	var leafEntry fw.Entry
	var leafArgs []*node
	resolved := false

	for depth := 0; depth < 8 && kind(cur) == "call_expression"; depth++ {
		mCallee, _, _, _ := kotlinUnpackCall(cur)
		_, mObj, mName, ok := b.kotlinCalleeParts(mCallee)
		if !ok {
			break
		}
		mt, _, me, _, resolvedCall := b.kotlinImports.resolveCall(b.source, mObj, mName)
		if !resolvedCall || mt != t {
			break
		}
		mArgs := b.kotlinCallArgs(cur)
		if len(mArgs) == 1 && kind(mArgs[0]) == "call_expression" {
			innerCallee, _, _, _ := kotlinUnpackCall(mArgs[0])
			_, innerObj, innerName, innerPartsOK := b.kotlinCalleeParts(innerCallee)
			if innerPartsOK {
				if innerT, _, _, _, innerOK := b.kotlinImports.resolveCall(b.source, innerObj, innerName); innerOK && innerT == t {
					if me.Negate {
						neg = !neg
						cur = mArgs[0]
						continue
					}
					if me.Kind == "equal" {
						cur = mArgs[0]
						continue
					}
				}
			}
		}
		leafEntry = me
		leafArgs = mArgs
		resolved = true
		break
	}

	if !resolved {
		add(event{op: "check", name: "condition", at: b.span(n), expr: b.text(n), args: b.terms([]*node{actual, matcher}, 0)})
		return true
	}

	check := b.apply(leafEntry, append([]*node{actual}, leafArgs...))
	if neg {
		javaNegateCheck(&check)
	}
	check.at = b.span(n)
	check.expr = b.text(n)
	add(check)
	return true
}
