package graph

import (
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func (b *builder) javaIsLocalMethod(n *node, name string) bool {
	if b.javaClasses == nil {
		return false
	}
	for cls := javaEnclosingClass(n); cls != nil; cls = javaEnclosingClass(cls) {
		if info := b.javaClasses.byID[cls.Id()]; info != nil && info.methods[name] {
			return true
		}
	}
	return false
}

func (b *builder) javaLowerCall(u *unit, n *node, add func(event)) bool {
	if b.javaImports == nil || kind(n) != "method_invocation" {
		return false
	}

	// Check for fluent assertion or mock verification chains:
	// assertThat(x).isEqualTo(3), verify(m, times(1)).call(a), etc.
	if kind(field(n, "object")) == "method_invocation" {
		var chain []*node
		for cur := n; kind(cur) == "method_invocation"; cur = field(cur, "object") {
			chain = append(chain, cur)
		}
		for i, j := 0, len(chain)-1; i < j; i, j = i+1, j-1 {
			chain[i], chain[j] = chain[j], chain[i]
		}
		root := chain[0]
		rootObj := b.text(field(root, "object"))
		rootMethod := b.text(field(root, "name"))
		if !b.javaShadowed(root, rootObj, rootMethod) {
			if t, _, _, role, ok := b.javaImports.resolveCall(b.source, rootObj, rootMethod); ok && role != "" {
				return b.javaLowerFluent(t, role, chain, n, add)
			}
		}
	}

	obj := field(n, "object")
	objText := ""
	if obj != nil {
		switch kind(obj) {
		case "identifier", "field_access", "scoped_identifier":
			objText = b.text(obj)
		default:
			return false
		}
	}
	method := b.text(field(n, "name"))
	if b.javaShadowed(n, objText, method) {
		return false
	}
	t, bind, entry, role, ok := b.javaImports.resolveCall(b.source, objText, method)
	if !ok {
		return false
	}
	args := children(field(n, "arguments"))

	if role == "hamcrest" {
		return b.javaLowerHamcrest(t, n, args, add)
	}

	switch entry.Effect {
	case fw.Check, fw.Interaction:
		if (javaAssertionLowerer{b}).emitMessageOrDelta(n, bind, entry, args, add) {
			return true
		}
		check := b.apply(entry, args)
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

func (b *builder) javaShadowed(n *node, obj, method string) bool {
	if obj == "" {
		return b.shadow[method] || b.javaIsLocalMethod(n, method)
	}
	return b.shadow[obj]
}

type javaAssertionLowerer struct {
	b *builder
}

func (jl javaAssertionLowerer) emitMessageOrDelta(n *node, bind fw.Binding, entry fw.Entry, args []*node, add func(event)) bool {
	b := jl.b
	if bind.MessageFirst {
		need := javaRequiredArgs(entry)
		if need == 1 && len(args) == 2 {
			check := b.apply(entry, args[1:])
			check.at = b.span(n)
			check.expr = b.text(n)
			add(check)
			return true
		}
		if need == 2 && len(args) == 3 {
			if javaIsStringExpr(args[0]) {
				check := b.apply(entry, args[1:])
				check.at = b.span(n)
				check.expr = b.text(n)
				add(check)
				return true
			}
			if entry.Kind == "equal" && javaIsNumericLiteral(args[2]) {
				add(event{op: "check", name: "allclose", at: b.span(n), expr: b.text(n), fatal: entry.Fatal, throws: entry.FailureMode == fw.FailureThrow, args: []term{b.term(args[1], 0), b.term(args[0], 0), b.term(args[2], 0)}})
				return true
			}
			add(event{op: "unknown", at: b.span(n), name: "ambiguous overload"})
			add(event{op: "check", name: "condition", at: b.span(n), expr: b.text(n), fatal: entry.Fatal, throws: entry.FailureMode == fw.FailureThrow, args: b.terms(args, 0)})
			return true
		}
		if need == 2 && len(args) == 4 && entry.Kind == "equal" {
			add(event{op: "check", name: "allclose", at: b.span(n), expr: b.text(n), fatal: entry.Fatal, throws: entry.FailureMode == fw.FailureThrow, args: []term{b.term(args[2], 0), b.term(args[1], 0), b.term(args[3], 0)}})
			return true
		}
		return false
	}
	if entry.Kind == "equal" && len(args) == 3 && javaIsNumericLiteral(args[2]) {
		actualIdx, expectedIdx := 0, 1
		if len(entry.Roles) >= 2 && entry.Roles[0] == fw.Expected && entry.Roles[1] == fw.Actual {
			expectedIdx, actualIdx = 0, 1
		}
		add(event{op: "check", name: "allclose", at: b.span(n), expr: b.text(n), fatal: entry.Fatal, throws: entry.FailureMode == fw.FailureThrow, args: []term{b.term(args[actualIdx], 0), b.term(args[expectedIdx], 0), b.term(args[2], 0)}})
		return true
	}
	return false
}

func javaIsStringExpr(n *node) bool {
	if n == nil {
		return false
	}
	switch kind(n) {
	case "string_literal", "text_block":
		return true
	case "parenthesized_expression":
		return n.NamedChildCount() == 1 && javaIsStringExpr(n.NamedChild(0))
	case "binary_expression":
		return javaIsStringExpr(field(n, "left")) || javaIsStringExpr(field(n, "right"))
	}
	return false
}

func javaIsNumericLiteral(n *node) bool {
	if n == nil {
		return false
	}
	switch kind(n) {
	case "decimal_integer_literal", "decimal_floating_point_literal", "hex_integer_literal", "octal_integer_literal", "binary_integer_literal", "hex_floating_point_literal":
		return true
	case "unary_expression":
		return n.NamedChildCount() == 1 && javaIsNumericLiteral(n.NamedChild(0))
	case "parenthesized_expression":
		return n.NamedChildCount() == 1 && javaIsNumericLiteral(n.NamedChild(0))
	}
	return false
}

func javaRequiredArgs(e fw.Entry) int {
	if e.Kind == "predicate" {
		return 1
	}
	need := 0
	for i, r := range e.Roles {
		if r == fw.Actual || r == fw.Expected {
			need = i + 1
		}
	}
	return need
}

func (b *builder) javaLowerFluent(t *fw.Table, role string, chain []*node, outer *node, add func(event)) bool {
	root := chain[0]
	rootArgs := children(field(root, "arguments"))

	switch role {
	case "mockito-verify":
		allArgs := append([]*node{}, rootArgs...)
		for _, step := range chain[1:] {
			allArgs = append(allArgs, children(field(step, "arguments"))...)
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
			allArgs = append(allArgs, children(field(step, "arguments"))...)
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
		thatArgs := children(field(chain[1], "arguments"))
		if len(thatArgs) == 0 {
			add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
			return true
		}
		return b.javaLowerFluentSteps(t, thatArgs[0], chain[2:], outer, add)

	case "assertj", "truth":
		if len(rootArgs) == 0 {
			add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
			return true
		}
		return b.javaLowerFluentSteps(t, rootArgs[0], chain[1:], outer, add)
	}
	return false
}

func (b *builder) javaLowerFluentSteps(t *fw.Table, actual *node, steps []*node, outer *node, add func(event)) bool {
	return (javaAssertionLowerer{b}).lowerFluentSteps(t, actual, steps, outer, add)
}

func (jl javaAssertionLowerer) lowerFluentSteps(t *fw.Table, actual *node, steps []*node, outer *node, add func(event)) bool {
	b := jl.b
	var boundActual *term
	if len(steps) > 1 {
		bt := bindChainSubject(&b.count, b.span(actual), b.term(actual, 0), add)
		boundActual = &bt
	}
	actualTerm := func() term {
		if boundActual != nil {
			return *boundActual
		}
		return b.term(actual, 0)
	}
	emitted := false
	for _, step := range steps {
		method := b.text(field(step, "name"))
		stepArgs := children(field(step, "arguments"))
		entry, listed := t.Lookup(method)
		if !listed {
			add(event{
				op:   "check",
				name: "condition",
				at:   b.span(step),
				expr: b.text(outer),
				args: append([]term{actualTerm()}, b.terms(stepArgs, 0)...),
			})
			emitted = true
			continue
		}
		if entry.Effect == fw.None {
			continue
		}
		if entry.Effect == fw.Check || entry.Effect == fw.Interaction {
			check := b.apply(entry, append([]*node{actual}, stepArgs...))
			if boundActual != nil {
				rebindCheckActual(&check, *boundActual)
			}
			check.at = b.span(step)
			check.expr = b.text(outer)
			add(check)
			emitted = true
		}
	}
	if !emitted {
		add(event{op: "check", name: "condition", at: b.span(outer), expr: b.text(outer), args: []term{actualTerm()}})
	}
	return true
}

func (b *builder) javaLowerHamcrest(t *fw.Table, n *node, args []*node, add func(event)) bool {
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

	for depth := 0; depth < 8 && kind(cur) == "method_invocation"; depth++ {
		mObj := b.text(field(cur, "object"))
		mName := b.text(field(cur, "name"))
		mt, _, me, _, ok := b.javaImports.resolveCall(b.source, mObj, mName)
		if !ok || mt != t {
			break
		}
		mArgs := children(field(cur, "arguments"))
		// Unwrap combinator wrappers like is(equalTo(x)) and not(nullValue()).
		if len(mArgs) == 1 && kind(mArgs[0]) == "method_invocation" {
			innerObj := b.text(field(mArgs[0], "object"))
			innerName := b.text(field(mArgs[0], "name"))
			if innerT, _, _, _, innerOK := b.javaImports.resolveCall(b.source, innerObj, innerName); innerOK && innerT == t {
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

func javaNegateCheck(check *event) {
	switch check.name {
	case "equal":
		check.name = "not_equal"
		check.nullExclusion()
	case "not_equal":
		check.name = "equal"
	case "identity":
		check.name = "nonidentity"
		check.nullExclusion()
	case "nonidentity":
		check.name = "identity"
	case "contains":
		check.name = "excludes"
	case "excludes":
		check.name = "contains"
	case "present":
		if len(check.args) == 1 {
			check.name = "equal"
			check.args = append(check.args, term{kind: "null", at: check.args[0].at})
		} else {
			check.name = "condition"
		}
	case "type", "pattern":
		check.variant = "negated"
	case "lt":
		check.name = "ge"
	case "le":
		check.name = "gt"
	case "gt":
		check.name = "le"
	case "ge":
		check.name = "lt"
	default:
		check.name = "condition"
	}
}
