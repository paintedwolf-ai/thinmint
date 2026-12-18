package graph

import (
	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func (b *builder) swiftIsLocalMethod(n *node, name string) bool {
	if b.swiftImports != nil && b.swiftImports.localFuncs[name] {
		return true
	}
	if b.swiftTypes == nil {
		return false
	}
	for cls := swiftEnclosingType(n); cls != nil; cls = swiftEnclosingType(cls) {
		if info := b.swiftTypes.byID[cls.Id()]; info != nil && info.methods[name] {
			return true
		}
	}
	return false
}

func (b *builder) swiftShadowed(n *node, obj, name string) bool {
	if obj == "" {
		return b.shadow[name] || b.swiftIsLocalMethod(n, name)
	}
	return b.shadow[obj]
}

// swiftCallArgs extracts value_argument children from a Swift call_suffix,
// splitting positional arguments from labeled arguments and any trailing closure.
type swiftArg struct {
	label string
	value *node
}

func swiftCallArgs(s source, suffix *node) (args []swiftArg, trailing *node) {
	if suffix == nil {
		return nil, nil
	}
	for _, c := range children(suffix) {
		switch kind(c) {
		case "value_arguments":
			for _, va := range children(c) {
				if kind(va) != "value_argument" {
					continue
				}
				lbl := ""
				if ln := field(va, "name"); ln != nil {
					lbl = s.text(ln)
				}
				if val := field(va, "value"); val != nil {
					args = append(args, swiftArg{label: lbl, value: val})
				}
			}
		case "lambda_literal":
			trailing = c
		}
	}
	return args, trailing
}

func swiftIsSubscriptCall(s source, n *node) bool {
	if kind(n) != "call_expression" || n.NamedChildCount() < 2 {
		return false
	}
	suf := n.NamedChild(1)
	if kind(suf) != "call_suffix" {
		return false
	}
	for _, c := range children(suf) {
		if kind(c) == "value_arguments" && c.ChildCount() > 0 {
			return s.text(c.Child(0)) == "["
		}
	}
	return false
}

func (b *builder) swiftLowerCall(u *unit, n *node, add func(event)) bool {
	if b.swiftImports == nil {
		return false
	}
	switch kind(n) {
	case "macro_invocation":
		return b.swiftLowerMacro(u, n, add)
	case "call_expression":
		return b.swiftLowerCallExpr(u, n, add)
	}
	return false
}

func (b *builder) swiftLowerMacro(u *unit, n *node, add func(event)) bool {
	if n.NamedChildCount() < 1 {
		return false
	}
	name := b.text(n.NamedChild(0))
	if name == "" || b.swiftShadowed(n, "", name) {
		return false
	}
	_, _, entry, ok := b.swiftImports.resolveCall(b.source, "", name)
	if !ok {
		// Unbound or user macro: fall through to unknown "macro expansion".
		return false
	}
	var suffix *node
	if n.NamedChildCount() >= 2 && kind(n.NamedChild(1)) == "call_suffix" {
		suffix = n.NamedChild(1)
	}
	allArgs, trailing := swiftCallArgs(b.source, suffix)

	// Handle #expect(throws: ...) { ... } and #require(throws: ...) { ... }.
	for _, a := range allArgs {
		if a.label == "throws" {
			checkKind := "throws"
			if b.text(a.value) == "Never.self" {
				checkKind = "condition"
			}
			var termNodes []*node
			termNodes = append(termNodes, a.value)
			if trailing != nil {
				termNodes = append(termNodes, trailing)
			}
			add(event{
				op:    "check",
				name:  checkKind,
				fatal: entry.Fatal,
				at:    b.span(n),
				expr:  b.text(n),
				args:  b.terms(termNodes, 0),
			})
			return true
		}
	}

	var pos []*node
	for _, a := range allArgs {
		if a.label == "" {
			pos = append(pos, a.value)
		}
	}
	if entry.Effect == fw.Check {
		check := b.apply(entry, pos)
		check.fatal = entry.Fatal
		check.at = b.span(n)
		check.expr = b.text(n)
		add(check)
		return true
	}
	return false
}

func (b *builder) swiftLowerCallExpr(u *unit, n *node, add func(event)) bool {
	if n.NamedChildCount() < 2 || swiftIsSubscriptCall(b.source, n) {
		return false
	}
	callee := n.NamedChild(0)
	suffix := n.NamedChild(1)
	if kind(suffix) != "call_suffix" {
		return false
	}

	var objText, method string
	switch kind(callee) {
	case "simple_identifier":
		method = b.text(callee)
	case "navigation_expression":
		target := field(callee, "target")
		suf := field(callee, "suffix")
		if target == nil || suf == nil {
			return false
		}
		if kind(target) == "self_expression" {
			// self.addTeardownBlock { ... } or self.XCTAssert*
			objText = ""
		} else {
			objText = b.text(target)
		}
		method = b.text(field(suf, "suffix"))
	default:
		return false
	}
	if method == "" || b.swiftShadowed(n, objText, method) {
		return false
	}

	_, _, entry, ok := b.swiftImports.resolveCall(b.source, objText, method)
	if !ok {
		return false
	}

	allArgs, trailing := swiftCallArgs(b.source, suffix)
	var pos []*node
	for _, a := range allArgs {
		if a.label == "" {
			pos = append(pos, a.value)
		}
	}

	switch entry.Effect {
	case fw.Check, fw.Interaction:
		check := b.apply(entry, pos)
		check.fatal = entry.Fatal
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
	case fw.Teardown:
		if trailing != nil {
			add(event{op: "defer", at: b.span(n), body: b.block(u, trailing, 1)})
			return true
		}
		return true
	case fw.ExpectedFailure:
		var termNodes []*node
		for _, a := range allArgs {
			termNodes = append(termNodes, a.value)
		}
		if trailing != nil {
			termNodes = append(termNodes, trailing)
		}
		add(event{op: "check", name: "condition", at: b.span(n), expr: b.text(n), args: b.terms(termNodes, 0)})
		return true
	case fw.None:
		return true
	}
	return false
}

// swiftUnwrapRHS checks if a property/assignment RHS is `try #require(opt)` or
// `try XCTUnwrap(opt)`. If so, it emits the fatal presence check and returns
// the unwrapped operand node so the variable binds directly to it.
func (b *builder) swiftUnwrapRHS(u *unit, rhs *node, add func(event)) (*node, bool) {
	if b.swiftImports == nil || rhs == nil {
		return nil, false
	}
	cur := rhs
	for kind(cur) == "try_expression" || kind(cur) == "await_expression" {
		if expr := field(cur, "expr"); expr != nil {
			cur = expr
		} else if cur.NamedChildCount() > 0 {
			cur = cur.NamedChild(cur.NamedChildCount() - 1)
		} else {
			break
		}
	}
	switch kind(cur) {
	case "macro_invocation":
		if cur.NamedChildCount() < 2 {
			return nil, false
		}
		name := b.text(cur.NamedChild(0))
		if b.swiftShadowed(cur, "", name) {
			return nil, false
		}
		_, _, entry, ok := b.swiftImports.resolveCall(b.source, "", name)
		if !ok || entry.Effect != fw.Check || !entry.Fatal {
			return nil, false
		}
		allArgs, _ := swiftCallArgs(b.source, cur.NamedChild(1))
		var pos []*node
		for _, a := range allArgs {
			if a.label == "" {
				pos = append(pos, a.value)
			}
		}
		if len(pos) == 0 {
			return nil, false
		}
		add(event{
			op:    "check",
			name:  "present",
			fatal: true,
			at:    b.span(cur),
			expr:  b.text(cur),
			args:  []term{b.term(pos[0], 0)},
		})
		return pos[0], true
	case "call_expression":
		if cur.NamedChildCount() < 2 || swiftIsSubscriptCall(b.source, cur) {
			return nil, false
		}
		callee := cur.NamedChild(0)
		var objText, method string
		if kind(callee) == "simple_identifier" {
			method = b.text(callee)
		} else if kind(callee) == "navigation_expression" {
			objText = b.text(field(callee, "target"))
			method = b.text(field(field(callee, "suffix"), "suffix"))
		}
		if method == "" || b.swiftShadowed(cur, objText, method) {
			return nil, false
		}
		_, _, entry, ok := b.swiftImports.resolveCall(b.source, objText, method)
		if !ok || entry.Effect != fw.Check || entry.Kind != "present" || !entry.Fatal {
			return nil, false
		}
		allArgs, _ := swiftCallArgs(b.source, cur.NamedChild(1))
		var pos []*node
		for _, a := range allArgs {
			if a.label == "" {
				pos = append(pos, a.value)
			}
		}
		if len(pos) == 0 {
			return nil, false
		}
		check := b.apply(entry, pos)
		check.fatal = true
		check.at = b.span(cur)
		check.expr = b.text(cur)
		add(check)
		return pos[0], true
	}
	return nil, false
}
