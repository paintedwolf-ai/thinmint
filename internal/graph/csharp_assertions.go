package graph

import (
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func csharpSplitName(s source, n *node) (string, []*node) {
	if n == nil {
		return "", nil
	}
	if kind(n) == "generic_name" {
		var name string
		var typeArgs []*node
		for _, c := range children(n) {
			switch kind(c) {
			case "identifier":
				if name == "" {
					name = s.text(c)
				}
			case "type_argument_list":
				typeArgs = children(c)
			}
		}
		return name, typeArgs
	}
	return s.text(n), nil
}

// csharpLabeledArgs keeps the names of a call's named arguments.
func csharpLabeledArgs(s source, n *node) []callArg {
	out := unlabeledArgs(csharpCallArgs(n))
	for i, a := range children(field(n, "arguments")) {
		if kind(a) == "argument" {
			out[i].label = s.text(field(a, "name"))
		}
	}
	return out
}

// csharpTypeSyntax reads declared types of locals, members and parameters.
var csharpTypeSyntax = &typeSyntax{
	call: "invocation_expression", toText: ".ToString()",
	literals: map[string]string{
		"string_literal": fw.Text, "verbatim_string_literal": fw.Text,
		"raw_string_literal": fw.Text, "interpolated_string_expression": fw.Text,
		"integer_literal": fw.Integer, "real_literal": fw.Real, "lambda_expression": fw.Callable,
	},
	types: map[string]string{
		"string": fw.Text, "string?": fw.Text, "String": fw.Text,
		"double": fw.Real, "float": fw.Real,
		"int": fw.Integer, "long": fw.Integer, "short": fw.Integer, "byte": fw.Integer,
	},
	declares: func(s source, n *node, name string) (string, *node, bool) {
		if kind(n) == "local_declaration_statement" || kind(n) == "field_declaration" {
			for _, c := range children(n) {
				if kind(c) == "variable_declaration" {
					n = c
				}
			}
		}
		typ := s.text(field(n, "type"))
		switch kind(n) {
		case "variable_declaration":
			for _, c := range children(n) {
				if kind(c) != "variable_declarator" || s.text(field(c, "name")) != name {
					continue
				}
				if typ == "var" && c.NamedChildCount() == 2 {
					return "", c.NamedChild(1), true
				}
				return typ, nil, true
			}
		case "property_declaration":
			return typ, nil, s.text(field(n, "name")) == name
		case "foreach_statement":
			return typ, nil, s.text(field(n, "left")) == name
		case "parameter_list":
			for _, c := range children(n) {
				if s.text(field(c, "name")) == name {
					return s.text(field(c, "type")), nil, true
				}
			}
		case "lambda_expression":
			return "", nil, s.text(field(n, "parameters")) == name
		}
		return "", nil, false
	},
}

func csharpCallArgs(n *node) []*node {
	argList := field(n, "arguments")
	if argList == nil {
		return nil
	}
	raw := children(argList)
	out := make([]*node, 0, len(raw))
	for _, a := range raw {
		if kind(a) == "argument" && a.NamedChildCount() > 0 {
			out = append(out, a.NamedChild(a.NamedChildCount()-1))
		} else {
			out = append(out, a)
		}
	}
	return out
}

func (b *builder) csharpIsLocalMethod(n *node, name string) bool {
	if b.csharpClasses == nil {
		return false
	}
	for cls := csharpEnclosingClass(n); cls != nil; cls = csharpEnclosingClass(cls) {
		if info := b.csharpClasses.byID[cls.Id()]; info != nil && info.methods[name] {
			return true
		}
	}
	return false
}

func (b *builder) csharpShadowed(n *node, obj, method string) bool {
	if obj == "" {
		return b.shadow[method] || b.csharpIsLocalMethod(n, method)
	}
	return b.shadow[obj]
}

func (b *builder) csharpLowerCall(u *unit, n *node, add func(event)) bool {
	if b.csharpImports == nil || kind(n) != "invocation_expression" {
		return false
	}

	// 1. Check FluentAssertions chains: actual.Should().Be(3), actual.Should().NotBeNull().And.Be(3).
	if actual, steps, ok := b.csharpFluentChain(n); ok {
		return b.csharpLowerFluent(actual, steps, n, add)
	}

	fn := field(n, "function")
	if fn == nil {
		return false
	}

	var (
		objNode  *node
		objText  string
		method   string
		typeArgs []*node
	)
	switch kind(fn) {
	case "member_access_expression":
		objNode = field(fn, "expression")
		method, typeArgs = csharpSplitName(b.source, field(fn, "name"))
		switch kind(objNode) {
		case "identifier", "member_access_expression", "qualified_name":
			objText = b.text(objNode)
		}
	case "identifier", "generic_name":
		method, typeArgs = csharpSplitName(b.source, fn)
	default:
		return false
	}

	args := csharpLabeledArgs(b.source, n)

	// 2. Check static / type-qualified framework calls: Assert.Equal, ClassicAssert.AreEqual,
	// Assert.That, Should.Throw, StringAssert.Contains, static imports.
	if objNode == nil || objText != "" {
		if !b.csharpShadowed(n, objText, method) {
			if t, _, entry, role, ok := b.csharpImports.resolveCall(b.source, objText, method); ok {
				if role == "nunit-that" {
					return b.csharpLowerNUnitThat(t, n, csharpCallArgs(n), add)
				}
				return b.csharpEmitEntry(u, n, entry, args, typeArgs, add)
			}
		}
	}

	// 3. Check Shouldly extension methods on any expression: actual.ShouldBe(expected), etc.
	if objNode != nil && strings.HasPrefix(method, "Should") && !b.csharpImports.localMethods[method] && !b.shadow[method] {
		if t, _, ok := b.fw.Bound(b.lang, fw.Import, "Shouldly"); ok {
			if entry, listed := t.Names[method]; listed {
				extArgs := append([]callArg{{value: objNode}}, args...)
				if entry.Kind == "type" && len(typeArgs) == 1 && len(args) == 0 {
					extArgs = []callArg{{value: objNode}, {value: typeArgs[0]}}
				}
				return b.csharpEmitEntry(u, n, entry, extArgs, nil, add)
			}
		}
	}

	// 4. Check Moq interaction verification: mock.Verify(...), mock.VerifyAll(), etc.
	if objNode != nil && b.csharpImports.hasNamespace("Moq") && !b.csharpImports.localMethods[method] && !b.shadow[method] {
		if t, _, ok := b.fw.Bound(b.lang, fw.Import, "Moq"); ok {
			if entry, listed := t.Names[method]; listed && entry.Effect == fw.Interaction {
				allArgs := append([]*node{objNode}, csharpCallArgs(n)...)
				check := b.apply(entry, allArgs)
				check.at = b.span(n)
				check.expr = b.text(n)
				add(check)
				return true
			}
		}
	}

	return false
}

func (b *builder) csharpEmitEntry(u *unit, n *node, entry fw.Entry, args []callArg, typeArgs []*node, add func(event)) bool {
	if entry.Registration == "skip" {
		u.skipped = true
		add(event{op: "skip", at: b.span(n)})
		return true
	}
	switch entry.Effect {
	case fw.Check, fw.Interaction:
		if entry.Kind == "type" && len(typeArgs) == 1 && len(args) == 1 {
			if len(entry.Roles) >= 2 && entry.Roles[0] == fw.Expected {
				args = []callArg{{value: typeArgs[0]}, args[0]}
			} else {
				args = []callArg{args[0], {value: typeArgs[0]}}
			}
		}
		check := applyCall(b.source, entry, args)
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

func (b *builder) csharpFluentChain(outer *node) (*node, []*node, bool) {
	if b.csharpImports.localMethods["Should"] || b.shadow["Should"] {
		return nil, nil, false
	}
	var steps []*node
	cur := outer
	for depth := 0; depth < 12 && cur != nil; depth++ {
		if kind(cur) != "invocation_expression" {
			break
		}
		fn := field(cur, "function")
		if kind(fn) != "member_access_expression" {
			break
		}
		expr := field(fn, "expression")
		method, _ := csharpSplitName(b.source, field(fn, "name"))
		if method == "Should" && len(csharpCallArgs(cur)) == 0 && expr != nil {
			if len(steps) == 0 {
				return nil, nil, false
			}
			for i, j := 0, len(steps)-1; i < j; i, j = i+1, j-1 {
				steps[i], steps[j] = steps[j], steps[i]
			}
			return expr, steps, true
		}
		steps = append(steps, cur)
		// Unwrap .And / .Which connectors between chained FluentAssertions steps.
		for kind(expr) == "member_access_expression" {
			prop := b.text(field(expr, "name"))
			if prop == "And" || prop == "Which" {
				expr = field(expr, "expression")
				continue
			}
			break
		}
		cur = expr
	}
	return nil, nil, false
}

type csharpAssertionLowerer struct {
	b *builder
}

func (b *builder) csharpLowerFluent(actual *node, steps []*node, outer *node, add func(event)) bool {
	return (csharpAssertionLowerer{b}).lowerFluent(actual, steps, outer, add)
}

func (cl csharpAssertionLowerer) lowerFluent(actual *node, steps []*node, outer *node, add func(event)) bool {
	b := cl.b
	t, _, ok := b.fw.Role(b.lang, "fluentassertions")
	if !ok {
		return false
	}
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
		fn := field(step, "function")
		method, typeArgs := csharpSplitName(b.source, field(fn, "name"))
		stepArgs := csharpLabeledArgs(b.source, step)
		entry, listed := t.Lookup(method)
		if !listed {
			add(event{
				op:   "check",
				name: "condition",
				at:   b.span(step),
				expr: b.text(outer),
				args: append([]term{actualTerm()}, b.terms(csharpCallArgs(step), 0)...),
			})
			emitted = true
			continue
		}
		if entry.Effect == fw.None {
			continue
		}
		if entry.Effect == fw.Check || entry.Effect == fw.Interaction {
			callArgs := append([]callArg{{value: actual}}, stepArgs...)
			if entry.Kind == "type" && len(typeArgs) == 1 && len(stepArgs) == 0 {
				callArgs = []callArg{{value: actual}, {value: typeArgs[0]}}
			}
			check := applyCall(b.source, entry, callArgs)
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

func (b *builder) csharpLowerNUnitThat(t *fw.Table, n *node, args []*node, add func(event)) bool {
	if len(args) == 0 {
		add(event{op: "unknown", at: b.span(n), name: "missing assertion operand"})
		return true
	}
	if len(args) == 1 {
		check := b.predicate(args[0], false)
		check.at = b.span(n)
		check.expr = b.text(n)
		check.fatal = true
		add(check)
		return true
	}
	actual, constraint := args[0], args[1]

	// Unwrap constraint modifiers. A tolerance widens the comparison; any other
	// modifier that changes what is compared leaves the constraint unmodeled.
	neg := false
	var tolerance *node
	meaning := fw.Absolute
	cur := constraint
	for depth := 0; depth < 8 && cur != nil; depth++ {
		if kind(cur) == "member_access_expression" {
			prop := b.text(field(cur, "name"))
			switch prop {
			case "NoClip":
				cur = field(cur, "expression")
				continue
			case "Percent":
				meaning = fw.Percent
				cur = field(cur, "expression")
				continue
			}
		}
		if kind(cur) == "invocation_expression" {
			fn := field(cur, "function")
			if kind(fn) == "member_access_expression" {
				m, _ := csharpSplitName(b.source, field(fn, "name"))
				switch m {
				case "After":
					cur = field(fn, "expression")
					continue
				case "Within":
					if within := csharpCallArgs(cur); tolerance == nil && len(within) == 1 {
						tolerance = within[0]
						cur = field(fn, "expression")
						continue
					}
				}
			}
		}
		break
	}

	// Decompose root chain: Is.Not.EqualTo(x), Is.True, Is.Not.Null, Does.Contain(x),
	// Has.Count.EqualTo(n), Throws.TypeOf<Ex>(), Throws.Exception.
	var (
		rootName  string
		leafName  string
		leafArgs  []*node
		leafTypes []*node
		hasCount  bool
		hasNone   bool
		hasSome   bool
		unlisted  bool
	)

	walkConstraint := func(c *node) bool {
		if kind(c) == "invocation_expression" {
			fn := field(c, "function")
			if kind(fn) != "member_access_expression" {
				return false
			}
			leafName, leafTypes = csharpSplitName(b.source, field(fn, "name"))
			leafArgs = csharpCallArgs(c)
			c = field(fn, "expression")
		} else if kind(c) == "member_access_expression" {
			leafName, leafTypes = csharpSplitName(b.source, field(c, "name"))
			c = field(c, "expression")
		} else {
			return false
		}
		for depth := 0; depth < 6 && c != nil; depth++ {
			switch kind(c) {
			case "member_access_expression":
				seg := b.text(field(c, "name"))
				switch seg {
				case "Not", "No":
					neg = !neg
				case "None":
					hasNone = true
				case "Count", "Length":
					hasCount = true
				case "Some":
					hasSome = true
				default:
					unlisted = true
				}
				c = field(c, "expression")
			case "identifier":
				rootName = b.text(c)
				return true
			default:
				return false
			}
		}
		return false
	}

	if !walkConstraint(cur) || (rootName != "Is" && rootName != "Does" && rootName != "Has" && rootName != "Throws") {
		add(event{op: "check", name: "condition", at: b.span(n), expr: b.text(n), fatal: true, args: b.terms([]*node{actual, constraint}, 0)})
		return true
	}

	if rootName == "Throws" {
		check := event{op: "check", name: "throws", at: b.span(n), expr: b.text(n), fatal: true, args: b.terms([]*node{actual, constraint}, 0)}
		if leafName == "Nothing" {
			check.name = "condition"
		}
		add(check)
		return true
	}

	unmodeled := func() bool {
		check := unmodeledCheck(b.source, fw.Entry{Fatal: true, FailureMode: t.FailureMode}, []*node{actual, constraint})
		check.at, check.expr = b.span(n), b.text(n)
		add(check)
		return true
	}
	scoped := hasNone || hasSome || hasCount
	if unlisted || (tolerance == nil && meaning != fw.Absolute) || (tolerance != nil && (scoped || neg || leafName != "EqualTo")) {
		return unmodeled()
	}
	if hasSome || hasCount && leafName != "EqualTo" {
		if neg || hasNone || hasCount || leafName != "EqualTo" || len(leafArgs) != 1 {
			return unmodeled()
		}
		add(event{op: "check", name: "contains", at: b.span(n), expr: b.text(n), fatal: true, throws: t.FailureMode == fw.FailureThrow, args: b.terms([]*node{actual, leafArgs[0]}, 0)})
		return true
	}

	if hasNone {
		if !neg && leafName == "EqualTo" && len(leafArgs) == 1 {
			add(event{op: "check", name: "excludes", at: b.span(n), expr: b.text(n), fatal: true, throws: t.FailureMode == fw.FailureThrow, args: b.terms([]*node{actual, leafArgs[0]}, 0)})
			return true
		}
		if !neg && leafName == "Null" && len(leafArgs) == 0 {
			add(event{op: "check", name: "excludes", at: b.span(n), expr: b.text(n), fatal: true, throws: t.FailureMode == fw.FailureThrow, args: []term{b.term(actual, 0), {kind: "null", at: b.span(n)}}})
			return true
		}
		add(event{op: "check", name: "condition", at: b.span(n), expr: b.text(n), fatal: true, throws: t.FailureMode == fw.FailureThrow, args: b.terms(append([]*node{actual}, leafArgs...), 0)})
		return true
	}

	if hasCount && leafName == "EqualTo" && len(leafArgs) == 1 {
		check := event{op: "check", name: "length", at: b.span(n), expr: b.text(n), fatal: true, args: b.terms([]*node{actual, leafArgs[0]}, 0)}
		if neg {
			csharpNegateCheck(&check)
		}
		add(check)
		return true
	}

	entry, listed := t.Lookup(leafName)
	if !listed || entry.Effect != fw.Check {
		add(event{op: "check", name: "condition", at: b.span(n), expr: b.text(n), fatal: true, args: b.terms([]*node{actual, constraint}, 0)})
		return true
	}

	callArgs := append([]*node{actual}, leafArgs...)
	if entry.Kind == "type" && len(leafTypes) == 1 && len(leafArgs) == 0 {
		callArgs = []*node{actual, leafTypes[0]}
	}
	var check event
	if tolerance != nil {
		check = applyTolerance(b.source, entry, callArgs, tolerance, meaning)
	} else {
		check = b.apply(entry, callArgs)
	}
	if neg {
		csharpNegateCheck(&check)
	}
	check.at = b.span(n)
	check.expr = b.text(n)
	add(check)
	return true
}

func csharpNegateCheck(check *event) {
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
	case "truthy":
		check.name = "falsy"
	case "falsy":
		check.name = "truthy"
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
