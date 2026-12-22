package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// phpAssertionLowerer lowers PHPUnit, Pest, and Mockery assertion calls.
type phpAssertionLowerer struct {
	b *builder
}

func (pl phpAssertionLowerer) phpIsLocalMethod(n *node, name string) bool {
	b := pl.b
	if b.phpClasses == nil {
		return false
	}
	cls := phpEnclosingClass(n)
	if cls == nil {
		return false
	}
	if info := b.phpClasses.byID[cls.Id()]; info != nil && info.methods[name] {
		return true
	}
	return false
}

func (pl phpAssertionLowerer) phpApplyEntry(u *unit, n *node, entry fw.Entry, args []*node, add func(event)) bool {
	b := pl.b
	switch entry.Effect {
	case fw.Check, fw.Interaction:
		check := b.apply(entry, args)
		check.at = b.span(n)
		check.expr = b.text(n)
		add(check)
		return true
	case fw.Failure:
		add(failureEvent(b.span(n), entry))
		return true
	case fw.Skip:
		u.skipped = true
		add(event{op: "skip", at: b.span(n)})
		return true
	case fw.ExpectedFailure:
		name := "phpunit.expectException"
		if entry.Variant == "detail" {
			name = "phpunit.expectExceptionDetail"
		}
		add(event{op: "framework", name: name, at: b.span(n), expr: b.text(n), args: b.terms(args, 0)})
		return true
	case fw.None:
		return true
	}
	return false
}

func (pl phpAssertionLowerer) phpLowerCall(u *unit, n *node, add func(event)) bool {
	b := pl.b
	if b.phpImports == nil {
		return false
	}
	switch kind(n) {
	case "member_call_expression", "nullsafe_member_call_expression":
		if pl.phpLowerPestExpect(n, add) {
			return true
		}
		if pl.phpLowerMockInteraction(u, n, add) {
			return true
		}
		obj := field(n, "object")
		if obj == nil || b.text(obj) != "$this" {
			return false
		}
		cls := phpEnclosingClass(n)
		inPHPUnit := (cls != nil && b.phpIsTestCaseClass(cls)) || (cls == nil && u.test)
		if !inPHPUnit {
			return false
		}
		method := b.text(field(n, "name"))
		if pl.phpIsLocalMethod(n, method) {
			return false
		}
		t, _, ok := b.fw.Bound(b.lang, fw.Receiver, "$this")
		if !ok {
			return false
		}
		entry, listed := t.Names[method]
		if !listed {
			return false
		}
		return pl.phpApplyEntry(u, n, entry, phpCallArgs(n), add)

	case "scoped_call_expression":
		scope := field(n, "scope")
		if scope == nil {
			return false
		}
		scopeText := b.text(scope)
		method := b.text(field(n, "name"))
		if strings.EqualFold(scopeText, "self") || strings.EqualFold(scopeText, "static") {
			cls := phpEnclosingClass(n)
			if cls == nil || !b.phpIsTestCaseClass(cls) || pl.phpIsLocalMethod(n, method) {
				return false
			}
			t, _, ok := b.fw.Bound(b.lang, fw.Receiver, "$this")
			if !ok {
				return false
			}
			entry, listed := t.Names[method]
			if !listed {
				return false
			}
			return pl.phpApplyEntry(u, n, entry, phpCallArgs(n), add)
		}
		_, _, entry, ok := b.phpImports.resolveStaticCall(b.source, scopeText, method)
		if !ok {
			return false
		}
		return pl.phpApplyEntry(u, n, entry, phpCallArgs(n), add)

	case "function_call_expression":
		fn := b.text(field(n, "function"))
		if b.phpImports.localFuncs[fn] {
			return false
		}
		if fqn, ok := b.phpImports.funcs[fn]; ok && fqn != "" {
			if ns, member := phpNamespaceOf(fqn); ns == `PHPUnit\Framework` {
				if t, _, bound := b.fw.Bound(b.lang, fw.Import, `PHPUnit\Framework\Assert`); bound {
					if entry, listed := t.Names[member]; listed {
						return pl.phpApplyEntry(u, n, entry, phpCallArgs(n), add)
					}
				}
			}
		}
	}
	return false
}

func (pl phpAssertionLowerer) phpLowerPestExpect(outer *node, add func(event)) bool {
	b := pl.b
	var steps []*node
	cur := outer
	for cur != nil {
		k := kind(cur)
		if k != "member_call_expression" && k != "nullsafe_member_call_expression" && k != "member_access_expression" {
			break
		}
		steps = append(steps, cur)
		cur = field(cur, "object")
	}
	if kind(cur) != "function_call_expression" {
		return false
	}
	fn := b.text(field(cur, "function"))
	if b.phpImports.localFuncs[fn] || b.shadow["$"+fn] {
		return false
	}
	if b.fw.Export(b.lang, fw.Global, fn, fn) != "pest-expect" {
		return false
	}
	t, _, ok := b.fw.Role(b.lang, "pest-expect")
	if !ok {
		return false
	}
	rootArgs := phpCallArgs(cur)
	if len(rootArgs) == 0 {
		add(event{op: "unknown", at: b.span(outer), name: "missing assertion operand"})
		return true
	}
	slices.Reverse(steps)
	actual := rootArgs[0]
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
	neg := false
	emitted := false

	for idx, step := range steps {
		name := b.text(field(step, "name"))
		if kind(step) == "member_access_expression" {
			switch name {
			case "not":
				neg = !neg
			default:
				add(event{
					op:   "check",
					name: "condition",
					at:   b.span(step),
					expr: b.text(outer),
					args: []term{actualTerm()},
				})
				emitted = true
				if name == "each" {
					return true
				}
			}
			continue
		}
		stepArgs := phpCallArgs(step)
		if name == "not" && len(stepArgs) == 0 {
			neg = !neg
			continue
		}
		if name == "each" {
			add(event{
				op:   "check",
				name: "condition",
				at:   b.span(step),
				expr: b.text(outer),
				args: append([]term{actualTerm()}, b.terms(stepArgs, 0)...),
			})
			return true
		}
		if name == "and" && len(stepArgs) >= 1 {
			actual = stepArgs[0]
			if len(steps)-idx-1 > 1 {
				bt := bindChainSubject(&b.count, b.span(actual), b.term(actual, 0), add)
				boundActual = &bt
			} else {
				boundActual = nil
			}
			neg = false
			continue
		}
		entry, listed := t.Names[name]
		if !listed {
			// Pest custom expectation or unlisted matcher: stay unresolved while reaching operands.
			add(event{
				op:   "check",
				name: "condition",
				at:   b.span(step),
				expr: b.text(outer),
				args: append([]term{actualTerm()}, b.terms(stepArgs, 0)...),
			})
			neg = false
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
			if neg {
				phpNegateCheck(&check)
				neg = false
			}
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

func (pl phpAssertionLowerer) phpLowerMockInteraction(u *unit, outer *node, add func(event)) bool {
	b := pl.b
	cls := phpEnclosingClass(outer)
	inPHPUnit := (cls != nil && b.phpIsTestCaseClass(cls)) || (cls == nil && u.test)
	if !inPHPUnit {
		return false
	}
	var chain []*node
	hasExpects := false
	hasMethod := false
	for cur := outer; kind(cur) == "member_call_expression" || kind(cur) == "nullsafe_member_call_expression"; cur = field(cur, "object") {
		chain = append(chain, cur)
		switch b.text(field(cur, "name")) {
		case "expects":
			hasExpects = true
		case "method":
			hasMethod = true
		}
	}
	if !hasExpects || !hasMethod {
		return false
	}
	slices.Reverse(chain)
	var allArgs []*node
	if rootObj := field(chain[0], "object"); rootObj != nil {
		allArgs = append(allArgs, rootObj)
	}
	var withArgs, metaArgs []*node
	for _, step := range chain {
		stepArgs := phpCallArgs(step)
		if b.text(field(step, "name")) == "with" {
			withArgs = append(withArgs, stepArgs...)
		} else {
			metaArgs = append(metaArgs, stepArgs...)
		}
	}
	if len(withArgs) > 0 {
		for _, meta := range metaArgs {
			add(event{op: "eval", at: b.span(meta), args: []term{b.term(meta, 0)}})
		}
		allArgs = append(allArgs, withArgs...)
	} else {
		allArgs = append(allArgs, metaArgs...)
	}
	add(event{
		op:   "check",
		name: "interaction",
		at:   b.span(outer),
		expr: b.text(outer),
		args: b.terms(allArgs, 0),
	})
	return true
}

func phpNegateCheck(check *event) {
	switch check.name {
	case "equal":
		if len(check.args) == 2 && check.args[1].kind == "null" {
			check.name = "present"
			check.args = check.args[:1]
			return
		}
		check.name = "not_equal"
		check.nullExclusion()
	case "not_equal":
		check.name = "equal"
	case "identity":
		check.name = "nonidentity"
		check.nullExclusion()
	case "nonidentity":
		check.name = "identity"
	case "truthy":
		check.name = "falsy"
	case "falsy":
		check.name = "truthy"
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

func phpCountCallsInTerm(t term, calls *[]term) {
	if t.kind == "call" {
		*calls = append(*calls, t)
	}
	for _, a := range t.args {
		phpCountCallsInTerm(a, calls)
	}
}

// phpPostLowerTest turns the expected failures that a framework evaluates
// around the test into checks. Pest's throws modifier covers the whole test,
// so an early return in the body cannot bypass it.
func (pl phpAssertionLowerer) phpPostLowerTest(_ *unit, n *node, _ *[]event, bodyEvents []event) []event {
	b := pl.b
	if _, _, chain, ok := b.phpPestTestChain(n); ok {
		var contract []event
		for _, step := range chain {
			if b.text(field(step, "name")) == "throws" {
				contract = append(contract, event{
					op:    "check",
					name:  "throws",
					fatal: true,
					at:    b.span(step),
					expr:  b.text(step),
					args:  b.terms(phpCallArgs(step), 0),
				})
			}
		}
		return append(contract, bodyEvents...)
	}
	out, _ := phpExpectException(bodyEvents, nil)
	return out
}

func phpExpectsException(e event) bool {
	return e.op == "framework" && (e.name == "phpunit.expectException" || e.name == "phpunit.expectExceptionDetail")
}

// phpExpectException replaces PHPUnit's expectException calls with one check.
// The expectation covers everything that runs after it: the rest of its block
// and the events in after. It reports whether events held an expectation.
func phpExpectException(events, after []event) ([]event, bool) {
	for i, e := range events {
		if phpExpectsException(e) {
			rest := slices.DeleteFunc(slices.Clone(events[i+1:]), phpExpectsException)
			check := phpExceptionCheck(e, append(slices.Clone(rest), after...))
			return append(append(slices.Clone(events[:i]), check), rest...), true
		}
		if !phpHoldsExpectation(e) {
			continue
		}
		out := slices.Clone(events)
		if e.op == "try" && e.name == "" && !slices.ContainsFunc(e.cleanup, phpHoldsExpectation) {
			// Without a catch clause the exception still leaves the block.
			following := append(slices.Clone(e.cleanup), events[i+1:]...)
			out[i].body, _ = phpExpectException(e.body, append(following, after...))
			return out, true
		}
		return slices.Insert(out, i, event{op: "unknown", at: e.at, name: "ambiguous expected exception"}), true
	}
	return events, false
}

func phpHoldsExpectation(e event) bool {
	found := false
	eachEvent([]event{e}, func(x event) { found = found || phpExpectsException(x) })
	return found
}

func phpExceptionCheck(expectation event, following []event) event {
	var calls []term
	ambiguous := false
	for _, e := range following {
		switch e.op {
		case "eval", "bind", "write", "return":
			for _, a := range e.args {
				phpCountCallsInTerm(a, &calls)
			}
		case "if", "loop", "try", "check", "fail", "unknown":
			ambiguous = true
		}
	}
	if ambiguous || len(calls) > 1 {
		return event{op: "unknown", at: expectation.at, name: "ambiguous expected exception"}
	}
	return event{
		op:    "check",
		name:  "throws",
		fatal: true,
		at:    expectation.at,
		expr:  expectation.expr,
		args:  append(slices.Clone(expectation.args), calls...),
	}
}
