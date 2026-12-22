package graph

import (
	"strconv"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func chaiChainWord(prop string) bool {
	switch prop {
	case "to", "be", "been", "is", "that", "which", "and", "has", "have", "with", "at", "of", "same", "but", "does", "still", "also", "deep", "nested", "own", "ordered", "any", "all", "not", "include", "includes", "contain", "contains":
		return true
	}
	return false
}

// webAssertionLowerer lowers JS/TS/TSX framework assertion calls (expect, assert, tape).
type webAssertionLowerer struct {
	source
}

func (s webAssertionLowerer) webExpect(n *node) (event, bool) {
	fn := field(n, "function")
	if kind(fn) != "member_expression" {
		return event{}, false
	}
	method := s.text(field(fn, "property"))
	obj := field(fn, "object")
	var chain []string
	for kind(obj) == "member_expression" && len(chain) < 16 {
		chain = append(chain, s.text(field(obj, "property")))
		obj = field(obj, "object")
	}
	if kind(obj) != "call_expression" {
		return event{}, false
	}
	target := field(obj, "function")
	role := (webBindingIndex{s.source}).role(target, 0)
	if role != "expect" && role != "chai-expect" {
		if len(chain) <= 2 && s.text(target) == "expect" {
			return event{op: "unknown", name: "shadowed matcher"}, true
		}
		return event{}, false
	}
	negative := false
	outcome := ""
	include := false
	if role == "expect" {
		// Jest/Vitest chains allow at most [not] after [resolves|rejects].
		i := 0
		if i < len(chain) && chain[i] == "not" {
			negative = true
			i++
		}
		if i < len(chain) && (chain[i] == "rejects" || chain[i] == "resolves") {
			outcome = chain[i]
			i++
		}
		if i != len(chain) {
			return event{}, false
		}
	} else {
		for _, prop := range chain {
			if !chaiChainWord(prop) {
				return event{}, false
			}
			switch prop {
			case "not":
				negative = !negative
			case "include", "includes", "contain", "contains":
				include = true
			}
		}
	}
	observed := children(field(obj, "arguments"))
	if len(observed) == 0 {
		return event{op: "unknown", name: "missing assertion operand"}, true
	}
	actual := observed[0]
	args := children(field(n, "arguments"))
	entry, _ := s.role(role, method)
	if role == "chai-expect" && include && entry.Kind == "equal" && entry.Variant == "members" {
		entry.Kind = "contains"
		entry.Variant = ""
	}
	check := s.apply(entry, append([]*node{actual}, args...))
	detachedPromise := false
	if outcome != "" {
		if check.name == "type" && entry.Kind != "type" {
			return event{op: "unknown", name: "unresolved type projection on promise"}, true
		}
		p := n.Parent()
		for kind(p) == "parenthesized_expression" {
			p = p.Parent()
		}
		if kind(p) == "expression_statement" {
			detachedPromise = true
		} else if kind(p) != "return_statement" && kind(p) != "await_expression" && kind(p) != "arrow_function" {
			return event{op: "unknown", name: "unobserved promise assertion"}, true
		}
		// The assertion observes a settled payload. Treating the promise
		// itself as equal to the expected value loses the exit distinction.
		if len(check.args) > 0 {
			check.args[0] = term{kind: "expression", name: outcome, at: s.span(actual), raw: s.text(actual), args: []term{s.term(actual, 0)}}
		}
	}
	if negative {
		switch {
		case check.name == "type" || check.name == "interaction" || check.name == "pattern" || check.name == "subset":
			check.variant = "negated"
		case check.name == "length":
			check.name = "not_length"
		case check.name == "equal":
			check.name = "not_equal"
			check.nullExclusion()
		case check.name == "contains":
			check.name = "excludes"
		default:
			check.name = "condition"
			check.args = nil
		}
	}
	var expectedFailureCalls []event
	if !negative && entry.Kind == "throws" && len(entry.RootTypes) > 0 {
		matcherArgs := children(field(n, "arguments"))
		status := rootFailureFalse
		if len(matcherArgs) == 0 {
			status = rootFailureTrue
		} else if len(matcherArgs) == 1 {
			wef := webExpectedFailure{s.source}
			status = wef.webRootFailureArg(entry, matcherArgs[0])
			if status == rootFailureFalse {
				check.expectedFailures = wef.webExpectedFailureTypes(matcherArgs[0])
			}
		}
		if status == rootFailureUnknown && check.variant == "" {
			check.variant = "unknown_failure"
		}
		if status == rootFailureTrue {
			if check.variant == "" {
				check.variant = "root_failure"
			}
			if kind(actual) == "arrow_function" || kind(actual) == "function_expression" {
				body := field(actual, "body")
				if body != nil {
					var walkCalls func(*node)
					walkCalls = func(c *node) {
						if c == nil {
							return
						}
						if c != body && (kind(c) == "arrow_function" || kind(c) == "function_expression") {
							return
						}
						if kind(c) == "call_expression" {
							// Descend into chained receiver calls (s.term does not walk
							// the function object), but not arguments (s.term walks them).
							walkCalls(field(c, "function"))
							expectedFailureCalls = append(expectedFailureCalls, event{op: "eval", variant: "expected_failure", at: s.span(c), args: []term{s.term(c, 0)}})
							return
						}
						if (kind(c) == "member_expression" || kind(c) == "subscript_expression") && kind(c.Parent()) != "call_expression" {
							expectedFailureCalls = append(expectedFailureCalls, event{op: "eval", variant: "expected_failure", at: s.span(c), args: []term{s.term(c, 0)}})
							return
						}
						for i := uint(0); i < c.NamedChildCount(); i++ {
							walkCalls(c.NamedChild(i))
						}
					}
					walkCalls(body)
					if kind(actual) == "arrow_function" && kind(body) == "call_expression" &&
						len(children(field(actual, "parameters"))) == 0 && field(actual, "parameter") == nil &&
						len(expectedFailureCalls) > 0 && len(check.args) > 0 {
						if check.args[0].kind == "exception" && len(check.args[0].args) == 1 && check.args[0].args[0].kind == "" {
							check.args[0].args[0].kind = "closure"
						} else if check.args[0].kind == "" {
							check.args[0].kind = "closure"
						}
					}
				}
			}
		}
	}
	check.at = s.span(n)
	check.expr = s.text(n)
	if len(expectedFailureCalls) > 0 {
		regionBody := append([]event{check}, expectedFailureCalls...)
		regionEv := event{op: "region", expr: "expected_failure", variant: "closure", at: check.at, body: regionBody}
		if detachedPromise {
			return event{op: "region", expr: "detached", variant: "promise", at: check.at, body: []event{regionEv}}, true
		}
		return regionEv, true
	}
	if detachedPromise {
		return event{op: "region", expr: "detached", variant: "promise", at: check.at, body: []event{check}}, true
	}
	return check, true
}

func (s webAssertionLowerer) webExpectAssertions(n *node) (event, bool) {
	fn := field(n, "function")
	if kind(fn) != "member_expression" || (webBindingIndex{s.source}).role(field(fn, "object"), 0) != "expect" {
		return event{}, false
	}
	prop := s.text(field(fn, "property"))
	if prop != "assertions" && prop != "hasAssertions" {
		return event{}, false
	}
	return event{op: "check", name: "predicate", variant: "assertion_count", at: s.span(n), expr: s.text(n)}, true
}

func (s webAssertionLowerer) webAssert(n *node) (event, bool) {
	fn := field(n, "function")
	args := children(field(n, "arguments"))
	var role, method string
	switch {
	case kind(fn) == "member_expression":
		role = (webBindingIndex{s.source}).role(field(fn, "object"), 0)
		method = s.text(field(fn, "property"))
	default:
		role = (webBindingIndex{s.source}).role(fn, 0)
		method = "assert"
	}
	if role != "chai-assert" && role != "node-assert" {
		return event{}, false
	}
	entry, ok := s.role(role, method)
	if !ok {
		return event{}, false
	}
	if entry.Effect == fw.Failure {
		return event{op: "fail", at: s.span(n)}, true
	}
	check := s.apply(entry, args)
	check.at = s.span(n)
	check.expr = s.text(n)
	return check, true
}

func (s webAssertionLowerer) webExpectTypeOf(n *node) bool {
	cur := n
	for depth := 0; cur != nil && depth < 16; depth++ {
		switch kind(cur) {
		case "call_expression":
			fn := field(cur, "function")
			if (webBindingIndex{s.source}).role(fn, 0) == "expect-type" {
				return true
			}
			cur = fn
		case "member_expression":
			cur = field(cur, "object")
		default:
			return false
		}
	}
	return false
}

func (s webAssertionLowerer) tapeCall(n *node) (event, bool) {
	fn := field(n, "function")
	if kind(fn) != "member_expression" || (webBindingIndex{s.source}).role(field(fn, "object"), 0) != "tape-handle" {
		return event{}, false
	}
	method := s.text(field(fn, "property"))
	args := children(field(n, "arguments"))
	switch method {
	case "plan":
		if len(args) == 1 && kind(args[0]) == "number" {
			return event{op: "plan", expr: s.text(args[0])}, true
		}
	case "end":
		if len(args) == 0 {
			return event{op: "end"}, true
		}
	}
	if entry, listed := s.role("tape", method); listed {
		if entry.Kind == "throws" && len(args) > 1 {
			// A string in the second position is a diagnostic.
			if kind(args[1]) == "string" {
				args = args[:1]
			} else {
				args = args[:2]
			}
		}
		check := s.apply(entry, args)
		check.op = "tape-check"
		check.expr = s.text(n)
		for p := n.Parent(); p != nil; p = p.Parent() {
			switch kind(p) {
			case "statement_block", "expression_statement", "parenthesized_expression":
				continue
			case "arrow_function", "function_expression":
				return check, true
			}
			break
		}
	}
	return event{op: "unknown", name: "unsupported Tape operation"}, true
}

// A synchronous plan constrains completion. Neither plan nor end tests
// production data. Do not count a plan as a behavioral check.
func tapeCompletion(events []event, at Span) []event {
	plan, count, ended, invalid := -1, 0, false, false
	out := events[:0]
	for _, e := range events {
		if ended {
			invalid = true
		}
		switch e.op {
		case "plan":
			n, err := strconv.Atoi(e.expr)
			if err != nil || n < 0 || plan >= 0 {
				invalid = true
			}
			plan = n
		case "end":
			ended = true
		default:
			switch e.op {
			case "tape-check":
				e.op = "check"
				count++
			case "bind":
			default:
				invalid = true
			}
			out = append(out, e)
		}
	}
	if invalid || plan >= 0 && (count != plan || ended) || plan < 0 && !ended {
		out = append([]event{{op: "unknown", at: at, name: "uncertain Tape completion"}}, out...)
	}
	return out
}

const renderedView = "#render"

// Evaluate an object initializer once. Each flat property is then a normal
// member access through the same binding, including renamed properties.
func (b *builder) webObjectPattern(pattern, init *node, add func(event)) {
	id := term{kind: "id", raw: "#object" + strconv.Itoa(b.span(pattern).Start), at: b.span(pattern)}
	add(event{op: "bind", declare: true, names: []string{id.raw}, args: []term{b.term(init, 0)}})
	if kind(init) == "call_expression" && (webBindingIndex{b.source}).role(field(init, "function"), 0) == "render" {
		add(event{op: "bind", declare: true, names: []string{renderedView}, args: []term{id}})
	}
	e := event{op: "bind", declare: true}
	for _, entry := range children(pattern) {
		key, local := entry, entry
		switch kind(entry) {
		case "shorthand_property_identifier_pattern":
		case "pair_pattern":
			key, local = field(entry, "key"), field(entry, "value")
			if kind(key) != "property_identifier" || kind(local) != "identifier" {
				add(event{op: "unknown", name: "unsupported object binding"})
				return
			}
		default:
			add(event{op: "unknown", name: "unsupported object binding"})
			return
		}
		name := b.text(local)
		if b.shadow[name] {
			add(event{op: "unknown", name: "shadowed object binding"})
			return
		}
		e.names = append(e.names, name)
		e.args = append(e.args, term{kind: "member", name: b.text(key), raw: name, at: b.span(entry), args: []term{id}})
	}
	if len(e.names) > 0 {
		for _, name := range e.names {
			b.shadow[name] = true
		}
		add(e)
	}
}

func lowerWebUnsettledThen(b *builder, u *unit, n *node, sub func(*node) []event) ([]event, bool) {
	if b.webPromises == nil {
		return nil, false
	}
	cbs := b.webPromises.UnsettledThenCallbacks(u.test, u.params, b.shadow, n)
	if len(cbs) == 0 {
		return nil, false
	}
	var out []event
	for _, cb := range cbs {
		if lowered := sub(cb.Body); len(lowered) > 0 {
			out = append(out, event{
				op:      "region",
				expr:    "detached",
				variant: "promise_callback",
				at:      b.span(cb.Arg),
				body:    lowered,
			})
		}
	}
	return out, len(out) > 0
}

func isWebFunction(n *node) bool {
	return kind(n) == "arrow_function" || kind(n) == "function_expression"
}

// webDoubleStep classifies one method of the shared Jest and Vitest mock API.
func webDoubleStep(method string, args []*node, runner string) string {
	closed := len(args) == 1 && isWebFunction(args[0]) && callFree(args[0])
	switch method {
	case "mockReturnValue", "mockResolvedValue", "mockRejectedValue", "mockReturnThis":
		return doubleSet
	case "mockReturnValueOnce", "mockResolvedValueOnce", "mockRejectedValueOnce":
		return doubleOnce
	case "mockImplementation":
		// Jest substitutes undefined. Some Vitest versions call through.
		if closed || len(args) == 0 && runner == "jest" {
			return doubleSet
		}
		return doubleSetAny
	case "mockImplementationOnce":
		if closed {
			return doubleOnce
		}
		return doubleOnceAny
	case "mockRestore":
		return doubleStop
	case "mockClear", "mockName":
		return doubleKeep
	case "mockReset", "withImplementation":
		return doubleReset
	}
	return ""
}

func webSpyRunner(s source, call *node) string {
	switch s.text(field(call, "function")) {
	case "jest.spyOn":
		return "jest"
	case "vi.spyOn":
		return "vi"
	}
	return ""
}

// webDoubleCall gives a configuration chain on spyOn the identity of the spy
// it returns, and marks later configuration calls on a named spy.
func webDoubleCall(s source, n, fn *node, t *term, d int) {
	if webSpyRunner(s, n) != "" {
		t.double = doubleSpy
		return
	}
	if kind(fn) != "member_expression" {
		return
	}
	var links []*node
	root := n
	for kind(root) == "call_expression" && webSpyRunner(s, root) == "" {
		member := field(root, "function")
		if kind(member) != "member_expression" || len(links) >= 16 {
			return
		}
		links = append([]*node{root}, links...)
		root = field(member, "object")
	}
	runner := webSpyRunner(s, root)
	steps := []string{doubleSpy}
	var config []*node
	for _, link := range links {
		args := children(field(link, "arguments"))
		step := webDoubleStep(s.text(field(field(link, "function"), "property")), args, runner)
		if step == "" {
			return
		}
		steps = append(steps, step)
		config = append(config, args...)
	}
	if runner == "" {
		if len(links) == 1 {
			t.double = steps[1]
		}
		return
	}
	spy := s.term(root, d+1)
	spy.at, spy.raw = t.at, t.raw
	spy.args = append(spy.args, s.terms(config, d+1)...)
	spy.double = joinSteps(steps...)
	*t = spy
}
