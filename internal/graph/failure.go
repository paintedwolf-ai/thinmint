package graph

import (
	"slices"
	"strings"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

// GoResult returns the declared kind of this exact result position. A
// non-nil assertion on its own cannot distinguish an error from a pointer.
func GoResult(v *Value) string {
	if v == nil || v.Origin == nil {
		return ""
	}
	o := v.Origin
	i := slices.Index(o.Results, v)
	if i < 0 || i >= len(o.ResultTypes) {
		return ""
	}
	return o.ResultTypes[i]
}

var goResultKinds = map[string]string{
	"slice_type":   "slice",
	"map_type":     "map",
	"pointer_type": "pointer",
}

func (s source) goResults(n *node) []string {
	result := field(n, "result")
	if result == nil || result.HasError() {
		return nil
	}
	classify := func(n *node) string {
		if k, ok := goResultKinds[kind(n)]; ok {
			return k
		}
		if kind(n) == "type_identifier" && s.text(n) == "error" {
			return "error"
		}
		return ""
	}
	if kind(result) != "parameter_list" {
		return []string{classify(result)}
	}
	var out []string
	for _, p := range children(result) {
		if kind(p) != "parameter_declaration" {
			return nil
		}
		typ := field(p, "type")
		count := max(len(children(p))-1, 1)
		if len(out)+count > 64 {
			return nil
		}
		for range count {
			out = append(out, classify(typ))
		}
	}
	return out
}

// Model the exceptional exit inspected by the matcher. A callback's body
// is not an assertion about the particular exception it can throw.
func (s source) failureExit(n *node) event {
	return event{op: "check", name: "throws", variant: "any", args: []term{{at: s.span(n), kind: "exception", raw: s.text(n), args: []term{s.term(n, 0)}}}}
}

// isBroadExceptionCall reports whether ctx is a single-argument call whose
// sole argument positively resolves to builtin Exception or BaseException.
func (b *builder) isBroadExceptionCall(ctx *node) bool {
	if kind(ctx) != "call" {
		return false
	}
	args := children(field(ctx, "arguments"))
	if len(args) != 1 {
		return false
	}
	return (pythonExpectedFailure{b}).pythonExpectedFailureStatus(ctx) == rootFailureTrue
}

// Recover an explicit catch binding only when the entire test consists of
// an empty local, a protected call, and an assertion on the captured value.
func (b *builder) webCapturedFailure(n *node) (event, bool) {
	if kind(n) != "statement_block" || n.NamedChildCount() > 16 || b.shadow["assert"] {
		return event{}, false
	}
	xs := children(n)
	if len(xs) != 3 || kind(xs[0]) != "lexical_declaration" || kind(xs[1]) != "try_statement" || field(xs[1], "finalizer") != nil {
		return event{}, false
	}
	single := func(nodeValue *node) *node {
		items := children(nodeValue)
		if len(items) != 1 {
			return nil
		}
		return items[0]
	}
	bind := single(xs[0])
	id := field(bind, "name")
	if kind(id) != "identifier" || field(bind, "value") != nil || b.text(id) == "assert" {
		return event{}, false
	}
	name := b.text(id)
	call := single(single(field(xs[1], "body")))
	clause := field(xs[1], "handler")
	param := field(clause, "parameter")
	assign := single(single(field(clause, "body")))
	if kind(call) != "call_expression" || kind(param) != "identifier" || b.text(param) == name || kind(assign) != "assignment_expression" || b.text(field(assign, "left")) != name || b.text(field(assign, "right")) != b.text(param) {
		return event{}, false
	}
	if kind(field(call, "function")) != "identifier" || b.text(field(call, "function")) == name || b.text(field(call, "function")) == "assert" {
		return event{}, false
	}
	for _, arg := range children(field(call, "arguments")) {
		switch kind(arg) {
		case "string", "number", "true", "false", "null":
		default:
			return event{}, false
		}
	}
	assertion := single(xs[2])
	if kind(assertion) != "call_expression" || b.text(field(assertion, "function")) != "assert" {
		return event{}, false
	}
	args := children(field(assertion, "arguments"))
	if len(args) < 1 || len(args) > 2 || b.text(args[0]) != name || len(args) == 2 && kind(args[1]) != "string" {
		return event{}, false
	}
	out := b.failureExit(call)
	out.at = b.span(assertion)
	out.expr = b.text(assertion)
	return out, true
}

// failureEvent constructs a fatal or nonfatal failure event using the framework
// entry's explicit failure_mode contract.
func failureEvent(at Span, entry fw.Entry) event {
	if !entry.Fatal {
		return event{op: "nonfatal", at: at}
	}
	return event{op: "fail", at: at, throws: entry.FailureMode == fw.FailureThrow}
}

// isPureFailureExit reports whether a branch body directly reaches an explicit
// failure or throw exit without any prior return, skip, break, continue, check,
// or nested control transfer.
func isPureFailureExit(evs []event) bool {
	for _, ev := range evs {
		switch ev.op {
		case "fail", "nonfatal", "throw":
			return true
		case "return", "skip", "break", "continue", "check", "if", "loop", "try", "region", "with", "with_expected", "unknown":
			return false
		}
	}
	return false
}

// controlLowerer lowers structured control-flow statements into event trees.
type controlLowerer struct {
	b *builder
}

func (cl controlLowerer) lowerIf(u *unit, n *node, at Span, sub func(*node) []event) []event {
	b := cl.b
	var events []event
	add := func(ev event) {
		if ev.op != "" {
			if ev.at.Line == 0 {
				ev.at = at
			}
			events = append(events, ev)
		}
	}
	cond, cons, alt := field(n, "condition"), field(n, "consequence"), field(n, "alternative")
	if cons == nil {
		cons = field(n, "body")
	}
	if cons == nil && kind(n) == "if_expression" {
		ch := children(n)
		if len(ch) >= 2 {
			cons = ch[1]
		}
		if len(ch) >= 3 {
			alt = ch[2]
		}
	}
	init := field(n, "initializer")
	if cons == nil {
		// Swift if_statement uses positional statements/else/if_statement children.
		seenElse := false
		for _, c := range children(n) {
			if kind(c) == "else" {
				seenElse = true
				continue
			}
			if kind(c) == "statements" || (seenElse && kind(c) == "if_statement") {
				if !seenElse && cons == nil {
					cons = c
				} else if alt == nil {
					alt = c
				}
			}
		}
	}
	if b.adapter.lowerIfGuard != nil && b.adapter.lowerIfGuard(b, u, init, cond, cons, alt, sub, add) {
		return events
	}
	if init != nil {
		events = append(events, sub(init)...)
	}
	e := event{at: at, op: "if", args: []term{b.term(cond, 0)}, body: sub(cons)}
	var alts []*node
	for _, c := range children(n) {
		if kind(c) == "else_if_clause" || kind(c) == "elif_clause" || kind(c) == "else_clause" {
			alts = append(alts, c)
		}
	}
	if len(alts) > 1 {
		var chained []event
		for i := len(alts) - 1; i >= 0; i-- {
			a := alts[i]
			if kind(a) == "else_clause" {
				chained = sub(a)
			} else {
				chained = []event{{
					op:    "if",
					at:    b.span(a),
					args:  []term{b.term(field(a, "condition"), 0)},
					body:  sub(firstNode(field(a, "consequence"), field(a, "body"))),
					other: chained,
				}}
			}
		}
		e.other = chained
	} else {
		e.other = sub(alt)
	}
	if b.adapter.lowerIfCond != nil {
		b.adapter.lowerIfCond(b, u, cond, add, &e.other)
	}
	cl.emitConditionalGuardCheck(u, cond, e.body, e.other, add)
	if u.test && !b.inExpectedFailure && len(e.other) == 0 && allOutputEvents(e.body) {
		if args, ok := (inertLowerer{b}).comparisonOperands(cond); ok {
			add(event{at: b.span(cond), op: "check", name: "inert", variant: "output_only", expr: b.text(cond), args: args})
		}
	}
	add(e)
	return events
}

// isElseIf reports whether the conditional n runs only after an earlier arm of
// the same chain was rejected. Its guard constrains that remainder alone.
func isElseIf(n *node) bool {
	switch kind(n) {
	case "elif_clause", "else_if_clause", "elsif":
		return true
	}
	parent := n.Parent()
	if kind(parent) == "else_clause" {
		return true
	}
	alt := field(parent, "alternative")
	return kind(parent) == kind(n) && alt != nil && alt.Id() == n.Id()
}

// runsWhenCalled reports whether evaluating the call v executes the body of u
// before the caller continues.
func (u *unit) runsWhenCalled(v *Value) bool {
	return !u.generator && (!u.async || v.Awaited)
}

// hasFailureStep reports whether a lowered body contains an explicit failure
// or throw, including one a handler inside the body may consume.
func hasFailureStep(steps []instruction) bool {
	return slices.ContainsFunc(steps, func(s instruction) bool {
		return s.op == "fail" || s.op == "nonfatal" || s.op == "throw" ||
			hasFailureStep(s.body) || hasFailureStep(s.other) || hasFailureStep(s.cleanup) ||
			slices.ContainsFunc(s.clauses, func(c catchClause) bool { return hasFailureStep(c.body) })
	})
}

func (cl controlLowerer) emitConditionalGuardCheck(u *unit, cond *node, thenBody, elseBody []event, add func(event)) {
	b := cl.b
	if !u.test || b.inExpectedFailure || b.inUninvoked || b.inTryDepth > 0 || cond == nil || isElseIf(cond.Parent()) {
		return
	}
	if len(elseBody) == 0 && isPureFailureExit(thenBody) {
		b.predicates(cond, true, add)
	} else if len(thenBody) == 0 && isPureFailureExit(elseBody) {
		b.predicates(cond, false, add)
	}
}

func (cl controlLowerer) lowerUnlessOrModifier(u *unit, n *node, at Span, sub func(*node) []event) []event {
	b := cl.b
	var events []event
	add := func(ev event) {
		if ev.op != "" {
			if ev.at.Line == 0 {
				ev.at = at
			}
			events = append(events, ev)
		}
	}
	cond := field(n, "condition")
	e := event{at: at, op: "if", args: []term{b.term(cond, 0)}}
	switch kind(n) {
	case "unless":
		e.body = sub(field(n, "alternative"))
		e.other = sub(field(n, "consequence"))
	case "if_modifier":
		e.body = sub(field(n, "body"))
	case "unless_modifier":
		e.other = sub(field(n, "body"))
	}
	cl.emitConditionalGuardCheck(u, cond, e.body, e.other, add)
	add(e)
	return events
}

func (cl controlLowerer) lowerLoop(n *node, at Span, sub func(*node) []event) []event {
	b := cl.b
	var events []event
	if kind(n) == "for_statement" {
		for i := uint(0); i < n.ChildCount(); i++ {
			c := n.Child(i)
			if !c.IsNamed() && b.text(c) == "await" {
				events = append(events, event{op: "unknown", at: at, name: "async sequence"})
				break
			}
		}
	}
	e := event{at: at, op: "loop"}
	var left, right *node
	if b.adapter.loopParts != nil {
		left, right = b.adapter.loopParts(b, n)
	} else {
		left, right = field(n, "left"), field(n, "right")
	}
	if k := b.itemIterationKind(n, left); k != "" {
		e.expr = k
	}
	names := unpack(left)
	if len(names) > 0 {
		e.name = b.text(names[len(names)-1])
	}
	if right == nil {
		e.variant = "unknown"
	}
	input := b.term(right, 0)
	if b.adapter.enrichLoopInput != nil {
		b.adapter.enrichLoopInput(b, n, right, &input)
	}
	e.args = []term{input}
	loopBody := field(n, "body")
	if loopBody == nil {
		for _, c := range children(n) {
			if kind(c) == "statements" {
				loopBody = c
				break
			}
		}
	}
	if loopBody == nil && kind(n) == "for_statement" && n.NamedChildCount() >= 3 {
		loopBody = n.NamedChild(n.NamedChildCount() - 1)
	}
	e.body = sub(loopBody)
	events = append(events, e)
	for _, c := range children(n) {
		if kind(c) == "else_clause" {
			events = append(events, event{op: "unknown", at: b.span(c), name: "unsupported control: loop_else"})
			events = append(events, sub(c)...)
		}
	}
	return events
}

func (cl controlLowerer) lowerDo(n *node, at Span, sub func(*node) []event) []event {
	b := cl.b
	if b.lang != "swift" {
		// JS/Java/C#/C++/PHP do_statement is a do...while loop, not Swift do/catch.
		return []event{
			{at: at, op: "loop", variant: "unknown", args: []term{{}}, body: sub(field(n, "body"))},
		}
	}
	hasCatch := false
	for _, c := range children(n) {
		if kind(c) == "catch_block" {
			hasCatch = true
			break
		}
	}
	e := event{at: at, op: "try"}
	for _, c := range children(n) {
		switch kind(c) {
		case "statements":
			if e.body == nil {
				if hasCatch {
					b.inTryDepth++
				}
				e.body = sub(c)
				if hasCatch {
					b.inTryDepth--
				}
			}
		case "catch_block":
			param, scope := b.inspectCatch(c)
			var body []event
			for _, cc := range children(c) {
				if kind(cc) == "statements" {
					body = append(body, sub(cc)...)
				}
			}
			e.other = append(e.other, event{
				op:      "catch",
				at:      b.span(c),
				expr:    param,
				variant: catchScopeVariant(scope),
				body:    body,
			})
			e.name = "catch"
		}
	}
	return []event{e}
}

func (cl controlLowerer) lowerBegin(n *node, at Span, sub func(*node) []event) []event {
	b := cl.b
	hasRescue := false
	for _, c := range children(n) {
		if kind(c) == "rescue" {
			hasRescue = true
			break
		}
	}
	e := event{at: at, op: "try"}
	var extra []event
	for _, c := range children(n) {
		switch kind(c) {
		case "rescue":
			param, scope := b.inspectCatch(c)
			e.other = append(e.other, event{
				op:      "catch",
				at:      b.span(c),
				expr:    param,
				variant: catchScopeVariant(scope),
				body:    sub(field(c, "body")),
			})
			e.name = "catch"
		case "ensure":
			e.cleanup = append(e.cleanup, sub(c)...)
		case "else":
			extra = append(extra, event{op: "unknown", at: b.span(c), name: "unsupported control: try_else"})
			extra = append(extra, sub(c)...)
		default:
			if hasRescue {
				b.inTryDepth++
			}
			e.body = append(e.body, sub(c)...)
			if hasRescue {
				b.inTryDepth--
			}
		}
	}
	return append([]event{e}, extra...)
}

func (cl controlLowerer) lowerTry(n *node, at Span, sub func(*node) []event) []event {
	b := cl.b
	var events []event
	if kind(n) == "try_expression" && field(n, "body") == nil {
		if b.lang == "swift" {
			for _, c := range children(n) {
				events = append(events, sub(c)...)
			}
			return events
		}
		// Distinguish Kotlin try-catch expression (which has a block child) from Rust '?' try_expression.
		hasBlock := false
		for _, c := range children(n) {
			if kind(c) == "block" {
				hasBlock = true
				break
			}
		}
		if !hasBlock {
			return nil
		}
	}
	if res := field(n, "resources"); res != nil {
		for _, c := range children(res) {
			if kind(c) == "resource" {
				if name := field(c, "name"); kind(name) == "identifier" {
					id := b.text(name)
					b.shadow[id] = true
					events = append(events, event{op: "bind", declare: true, at: b.span(c), names: []string{id}, args: []term{b.term(field(c, "value"), 0)}})
				} else if val := field(c, "value"); val != nil {
					events = append(events, event{op: "eval", at: b.span(c), args: []term{b.term(val, 0)}})
				}
			}
		}
	}
	e := event{at: at, op: "try"}
	tryBody := field(n, "body")
	if tryBody == nil {
		for _, c := range children(n) {
			if kind(c) == "block" {
				tryBody = c
				break
			}
		}
	}
	hasCatch := false
	for _, c := range children(n) {
		switch kind(c) {
		case "except_clause", "catch_clause", "catch_block":
			hasCatch = true
		case "finally_clause", "finally_block":
			hasCatch = hasCatch || discardsException(c)
		}
	}
	if hasCatch {
		b.inTryDepth++
	}
	e.body = sub(tryBody)
	if hasCatch {
		b.inTryDepth--
	}
	var tryElse []event
	for _, c := range children(n) {
		switch kind(c) {
		case "except_clause", "catch_clause", "catch_block":
			param, scope := b.inspectCatch(c)
			e.other = append(e.other, event{
				op:      "catch",
				at:      b.span(c),
				expr:    param,
				variant: catchScopeVariant(scope),
				body:    sub(c),
			})
			e.name = "catch"
		case "finally_clause", "finally_block":
			e.cleanup = append(e.cleanup, sub(c)...)
		case "else_clause":
			tryElse = append(tryElse, event{op: "unknown", at: b.span(c), name: "unsupported control: try_else"})
			tryElse = append(tryElse, sub(c)...)
		}
	}
	events = append(events, e)
	events = append(events, tryElse...)
	return events
}

// discardsException reports whether a finally block can transfer control and
// so replace an exception that is leaving the try body.
func discardsException(finally *node) bool {
	found := false
	traverse(finally, func(n *node) bool {
		switch kind(n) {
		case "return_statement", "break_statement", "continue_statement":
			found = true
		case "function_definition", "function_declaration", "arrow_function", "function_expression", "lambda", "lambda_expression", "class_definition", "class_declaration":
			return false
		}
		return !found
	})
	return found
}

func (cl controlLowerer) lowerReturn(u *unit, n *node, at Span) []event {
	b := cl.b
	if u.test && b.bindings != nil && b.bindings.web != nil && n.NamedChildCount() == 1 {
		result := n.NamedChild(0)
		for kind(result) == "await_expression" || kind(result) == "parenthesized_expression" {
			result = result.NamedChild(0)
		}
		if check, ok := (webAssertionLowerer{b.source}).webExpect(result); ok {
			if check.at.Line == 0 {
				check.at = at
			}
			return []event{check, {at: at, op: "return"}}
		}
		if cl.isReturnedPromiseCallback(result) {
			return []event{
				{at: at, op: "unknown", name: "returned promise callback"},
				{at: at, op: "return", args: b.terms(children(n), 0)},
			}
		}
	}
	e := event{at: at, op: "return", args: b.terms(children(n), 0)}
	if len(e.args) == 1 && (kind(n.NamedChild(0)) == "expression_list" || kind(n.NamedChild(0)) == "argument_list") {
		e.args = b.terms(children(n.NamedChild(0)), 0)
	}
	return []event{e}
}

func (cl controlLowerer) isReturnedPromiseCallback(n *node) bool {
	if kind(n) != "call_expression" {
		return false
	}
	fn := field(n, "function")
	if kind(fn) != "member_expression" {
		return false
	}
	prop := strings.TrimSpace(cl.b.text(field(fn, "property")))
	if prop != "then" && prop != "catch" && prop != "finally" {
		return false
	}
	for _, arg := range children(field(n, "arguments")) {
		switch kind(arg) {
		case "arrow_function", "function_expression", "function":
			return true
		}
	}
	return false
}

func (cl controlLowerer) lowerLabeled(n *node, at Span, sub func(*node) []event) []event {
	out := []event{{at: at, op: "unknown", name: "unsupported control: labeled_statement"}}
	if body := field(n, "body"); body != nil {
		out = append(out, sub(body)...)
	} else if n.NamedChildCount() >= 2 {
		out = append(out, sub(n.NamedChild(n.NamedChildCount()-1))...)
	}
	return out
}
