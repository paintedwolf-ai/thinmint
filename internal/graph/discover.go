package graph

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph/settlement"
)

var (
	subtest         = regexp.MustCompile(`^\w+\.Run$`)
	goTest          = regexp.MustCompile(`^Test(?:[^a-z]|$)`)
	goExample       = regexp.MustCompile(`^Example(?:[^a-z]|$)`)
	goExampleOutput = regexp.MustCompile(`(?im)^[ \t]*//[ \t]*(?:Unordered[ \t]+)?output:`)
)

func (s source) preceding(n *node) string {
	var a []string
	for p := n.PrevNamedSibling(); p != nil && p.EndPosition().Row+1 >= n.StartPosition().Row; p = p.PrevNamedSibling() {
		switch p.Kind() {
		case "attribute_item":
			a = append(a, s.text(p))
		default:
			return strings.Join(a, " ")
		}
		n = p
	}
	return strings.Join(a, " ")
}
func defaultParams(s source, n *node) []string {
	p := field(n, "parameters")
	if p == nil {
		return nil
	}
	var args []string
	for i := uint(0); i < p.NamedChildCount(); i++ {
		a := p.NamedChild(i)
		v := s.text(a)
		if a.Kind() != "identifier" && a.NamedChildCount() > 0 {
			v = s.text(a.NamedChild(0))
		}
		args = append(args, v)
	}
	return args
}
func (s source) params(n *node) []string {
	return s.adapter.params(s, n)
}
func (s source) function(n *node) (string, *node, bool) {
	if n == nil {
		return "", nil, false
	}
	return s.adapter.function(s, n)
}

type builder struct {
	pyAssigned           map[string]bool
	javaClasses          *javaClassIndex
	kotlinClasses        *kotlinClassIndex
	csharpClasses        *csharpClassIndex
	rubyClasses          *rubyClassIndex
	rubySuites           *rubySuiteIndex
	rubyDynamicReceivers map[string]bool
	cppClasses           *cppClassIndex
	skipNodes            map[uintptr]bool
	goPackages           map[string]string
	wrappers             map[string]rustForward
	source
	tests             bool
	declarations      declarations
	scope             string
	result            []unit
	shadow            map[string]bool
	count             int
	inKnownSetupHook  bool
	inExpectedFailure bool
	inUninvoked       bool
	inTryDepth        int
	usedLocals        map[string]bool
	goSync            *settlement.GoSyncTracker
	webPromises       *settlement.WebPromiseTracker
}

func (s source) discover(root *node) []unit {
	b := builder{source: s, tests: TestFile(s.path), scope: s.path, declarations: declarations{}}
	if s.adapter.initBuilder != nil {
		s.adapter.initBuilder(&b, root)
	}
	traverse(root, func(n *node) bool {
		if b.skipNodes[n.Id()] {
			return false
		}
		switch kind(n) {
		case "function_item", "function_definition", "function_declaration", "method_declaration", "method_definition", "method", "singleton_method":
			name, body, test := b.function(n)
			if body != nil {
				if kind(n) == "method_declaration" && field(n, "receiver") != nil {
					name = b.text(field(n, "receiver")) + "." + name
				}
				if kind(n) == "function_item" && kind(n.Parent()) == "declaration_list" && kind(n.Parent().Parent()) == "impl_item" {
					name = b.text(field(n.Parent().Parent(), "type")) + "::" + name
				}
				b.collect(n, body, name, test && b.tests, nil)
			}
			return false
		case "variable_declarator":
			value := field(n, "value")
			if kind(value) == "arrow_function" || kind(value) == "function_expression" {
				b.collect(value, field(value, "body"), s.text(field(n, "name")), false, nil)
				return false
			}
		case "call_expression", "call", "function_call_expression", "member_call_expression":
			if !b.tests {
				return kind(n) == "call"
			}
			if name, body, test := b.function(n); test {
				if body != nil && body.StartByte() >= n.EndByte() {
					if b.skipNodes == nil {
						b.skipNodes = map[uintptr]bool{}
					}
					b.skipNodes[body.Id()] = true
				}
				b.collect(n, body, name, true, nil)
				return false
			}
			if kind(n) == "call" && rubyIsSetupOrLetCall(s, n) {
				return false
			}
			if b.bindings != nil && b.bindings.web != nil {
				if fn := field(n, "function"); fn != nil {
					if role := (webBindingIndex{s}).role(fn, 0); role == "setup" || role == "teardown" {
						return false
					}
				}
			}
		}
		return true
	})
	return describeDuplicates(b.source, b.declarations, b.result)
}

func (b *builder) collect(n, body *node, name string, test bool, setup []event) {
	if body == nil || name == "" {
		return
	}
	u := unit{Span: b.span(n), scope: b.scope, lang: b.lang, name: name, params: b.params(n), test: test, testOnly: !b.adapter.inlineTests && b.tests, async: isAsyncNode(b.source, n), loss: b.lossSite(n)}
	if int(body.EndByte()) > u.End {
		u.End = int(body.EndByte())
	}
	if u.loss == nil {
		u.loss = b.lossSite(body)
	}
	u.head = u.Start
	if b.adapter.declHead != nil {
		u.head = b.adapter.declHead(b.source, n)
	}
	if test {
		setup = append(setup, u.locate(b.source, b.declarations, n, body)...)
	}
	u.probe = b.membershipProbe(&u, body)
	u.testingParamIndex = -1
	if b.adapter.enrichUnit != nil {
		b.adapter.enrichUnit(b, &u, n, body)
	}
	if !test && u.loss == nil {
		u.failureExits, u.failureTypes, u.alwaysThrows = collectFailureExitInfo(b, n, u.params, body)
		u.cannotThrow = provesNoThrow(b.source, n, u.params, body)
		u.generator = !u.async && isAsyncOrGeneratorDecl(b.source, n, body)
	}
	// Complex production control remains opaque until its full effects can
	// be summarized. Never inline an arbitrary application into a test.
	guarded := !test && !b.tests && !u.helper && guardedReturns(body)
	if !test && (body.EndByte()-body.StartByte() > 8192 || u.loss != nil || !b.tests && !u.helper && !guarded && complexBody(body)) {
		u.unknown = true
		b.result = append(b.result, u)
		return
	}
	prev, prevAssigned, prevUsed, count := b.shadow, b.pyAssigned, b.usedLocals, b.count
	b.count = 0
	if test {
		b.usedLocals = b.usedLocalNames(body)
	} else {
		b.usedLocals = nil
	}
	var prevGoSync settlement.GoSyncUnitScope
	if b.goSync != nil {
		if test {
			prevGoSync = b.goSync.EnterUnit(body)
		} else {
			prevGoSync = b.goSync.EnterUnit(nil)
		}
	}
	var prevWebProm settlement.WebPromiseScope
	if b.webPromises != nil {
		prevWebProm = b.webPromises.EnterUnit(test)
	}
	if test {
		fn := field(n, "function")
		if kind(n) == "call_expression" {
			callback := body.Parent()
			u.params = b.params(callback)
			if p := field(callback, "parameter"); p != nil {
				u.params = []string{b.text(p)}
			}
			if kind(fn) == "call_expression" {
				fn = field(fn, "function")
			}
		}
		if webTestCallSkipped(b.source, n) {
			u.skipped = true
		}
		if b.adapter.prepareTest != nil {
			b.adapter.prepareTest(b, &u, n, body, &setup)
		}
		if b.adapter.declaredRows != nil {
			if rows, ok := b.adapter.declaredRows(b, &u, n, body); ok {
				b.attachDeclaredRows(&u, n, body, "", rows)
			}
		}
		if b.adapter.setupScope != nil {
			scope := b.adapter.setupScope(b, &u, n, body)
			b.lowerSetup(&u, scope, &setup)
		}
	}
	b.shadow = map[string]bool{}
	b.pyAssigned = map[string]bool{}
	for _, p := range u.params {
		b.shadow[p] = true
	}
	if b.adapter.enterScope != nil {
		b.adapter.enterScope(b, body)
	}
	if test && u.loss == nil && b.bindings != nil && b.bindings.web != nil {
		var scopes []*node
		for p := webScope(n); p != nil; p = webScope(p.Parent()) {
			scopes = append(scopes, p)
		}
		slices.Reverse(scopes)
		lowerHook := func(hookBody *node) []event {
			saved := b.shadow
			b.shadow = map[string]bool{}
			evs := b.block(&u, hookBody, 0)
			b.shadow = saved
			return evs
		}
		for _, scope := range scopes {
			for _, h := range b.bindings.web.hooks[scope.Id()] {
				if h.conditional || h.body == nil {
					setup = append(setup, event{op: "unknown", at: h.at, name: "fixture hook"})
					continue
				}
				if h.kind == "setup" {
					setup = append(setup, event{op: "setup", at: h.at, body: lowerHook(h.body)})
				}
			}
		}
		for _, scope := range scopes {
			var teardown []event
			var firstAt Span
			for _, h := range b.bindings.web.hooks[scope.Id()] {
				if h.conditional || h.body == nil || h.kind != "teardown" {
					continue
				}
				if firstAt.Path == "" {
					firstAt = h.at
				}
				teardown = append(teardown, event{op: "setup", at: h.at, body: lowerHook(h.body)})
			}
			if len(teardown) > 0 {
				setup = append(setup, event{op: "defer", at: firstAt, body: teardown})
			}
		}
	}
	if plan := b.conditionalReturn(&u, body); plan != nil {
		u.transfer = func() *transfer { return plan }
	} else if u.loss == nil {
		prevRecv, prevTarget := b.receiver, b.targetReceiver
		if test && u.receiver != "" {
			b.receiver, b.targetReceiver = u.receiver, u.receiver
		}
		var bodyEvents []event
		if guard, ok := b.guardHelper(&u, n, body); ok {
			bodyEvents = []event{guard}
		} else {
			bodyEvents = b.block(&u, body, 0)
		}
		b.receiver, b.targetReceiver = prevRecv, prevTarget
		if test && b.adapter.postLowerTest != nil {
			bodyEvents = b.adapter.postLowerTest(b, &u, n, &setup, bodyEvents)
		}
		u.events = append(slices.Clone(setup), bodyEvents...)
		if !test && b.adapter.implicitReturn != nil {
			if last := b.adapter.implicitReturn(b, n, body); last != nil {
				if !slices.Contains([]string{"let_declaration", "expression_statement", "return_expression"}, kind(last)) {
					if len(u.events) > 0 && u.events[len(u.events)-1].op == "eval" {
						u.events = u.events[:len(u.events)-1]
					}
					u.events = append(u.events, event{op: "return", at: b.span(last), args: []term{b.term(last, 0)}})
				}
			}
		}
	}
	if guarded {
		// Keep only closed, exhaustive alternatives. An unsupported arm must
		// not fall back to lowering a partial production branch into the test.
		plan := compileTransfer(u.lang, u.params, u.events)
		if plan == nil || plan.guard < 0 {
			u.unknown = true
			u.events = nil
		} else {
			u.transfer = func() *transfer { return plan }
		}
	}
	if u.helper && !b.tests {
		if len(u.events) == 0 || slices.ContainsFunc(u.events, func(e event) bool { return e.op != "check" }) {
			u.unknown = true
		}
	}
	if b.count > 20000 {
		u.unknown = true
	}
	b.shadow, b.pyAssigned, b.usedLocals, b.count = prev, prevAssigned, prevUsed, count
	if b.goSync != nil {
		b.goSync.LeaveUnit(prevGoSync)
	}
	if b.webPromises != nil {
		b.webPromises.LeaveUnit(prevWebProm)
	}
	if b.adapter.leaveScope != nil {
		b.adapter.leaveScope(b, prev)
	}
	b.result = append(b.result, u)
}

func complexBody(body *node) bool {
	stmts := children(body)
	if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
		stmts = children(stmts[0])
	}
	if len(stmts) > 64 {
		return true
	}
	for _, stmt := range stmts {
		switch kind(stmt) {
		case "if_statement", "for_statement", "while_statement", "switch_statement", "match_expression", "try_statement", "switch_expression", "expression_switch_statement", "go_statement", "defer_statement", "if", "unless", "for", "while", "until", "case", "begin":
			return true
		}
	}
	return false
}

const (
	maxContainerDepth = maxWebAncestorWalk

	// A NUL prefix keeps these states distinct from every source label.
	unresolvedContainer = "\x00unresolved"
	anonymousContainer  = "\x00anonymous"
	exhaustedContainer  = "\x00exhausted"
)

// declarations keeps the test and body nodes of each test in a file.
type declarations map[Span][2]*node

// locate records what tells the test u apart and reports an exhausted walk.
func (u *unit) locate(s source, seen declarations, n, body *node) []event {
	u.fingerprint = sha256.Sum256(s.data[u.head:u.End])
	seen[u.Span] = [2]*node{n, body}
	if s.adapter.ownsContainer {
		return nil
	}
	var exhausted bool
	if u.container, exhausted = enclosingContainer(s, n); !exhausted {
		return nil
	}
	u.unknown = true
	return []event{{op: "unknown", name: "container walk budget exceeded", at: u.Span}}
}

// enclosingContainer lists the named scopes around a test from outermost to
// innermost. A scope whose label cannot be resolved stays in the list so it
// is never mistaken for the file's top level.
func enclosingContainer(s source, n *node) ([]string, bool) {
	var parts []string
	for p, depth := n.Parent(), 0; p != nil; p, depth = p.Parent(), depth+1 {
		if depth >= maxContainerDepth {
			return []string{exhaustedContainer}, true
		}
		if label := containerLabel(s, p); label != "" {
			parts = append(parts, label)
		}
	}
	slices.Reverse(parts)
	return parts, false
}

func containerLabel(s source, p *node) string {
	switch kind(p) {
	case "class_definition", "class_declaration", "struct_declaration",
		"record_declaration", "interface_declaration", "enum_declaration",
		"object_declaration", "namespace_declaration", "protocol_declaration",
		"class_specifier", "struct_specifier", "namespace_definition",
		"class", "mod_item":
		if name := field(p, "name"); name != nil {
			return strings.TrimSpace(s.text(name))
		}
		return anonymousContainer
	case "module":
		// Python names its root node module as well.
		return strings.TrimSpace(s.text(field(p, "name")))
	case "impl_item":
		return strings.TrimSpace(s.text(field(p, "type")))
	case "companion_object":
		return "companion"
	}
	if s.adapter.suiteLabel != nil {
		return s.adapter.suiteLabel(s, p)
	}
	return ""
}

// suiteLabel joins the leading static labels of a resolved suite call.
// Trailing options are metadata. Any computed label is unresolved.
func suiteLabel(s source, args []*node) string {
	var labels []string
	for i, arg := range args {
		if kind(arg) == "argument" && arg.NamedChildCount() > 0 {
			arg = arg.NamedChild(0)
		}
		switch kind(arg) {
		case "string", "string_literal", "encapsed_string":
			for _, c := range children(arg) {
				if !strings.HasPrefix(kind(c), "string_") && kind(c) != "escape_sequence" {
					return unresolvedContainer
				}
			}
			labels = append(labels, trim(s.text(arg)))
		case "constant", "scope_resolution":
			labels = append(labels, s.text(arg))
		case "simple_symbol":
			if i == 0 {
				labels = append(labels, s.text(arg))
			}
		case "pair", "hash", "block_argument", "anonymous_function", "arrow_function", "comment":
		default:
			return unresolvedContainer
		}
	}
	if len(labels) == 0 {
		return unresolvedContainer
	}
	return strings.Join(labels, " ")
}

// describeDuplicates digests the syntax of tests sharing a name and container.
// Comments and formatting are left out. Unique tests do not need the digest.
func describeDuplicates(s source, seen declarations, units []unit) []unit {
	groups := map[string][]int{}
	for i, u := range units {
		if u.test {
			key := fmt.Sprintf("%q", append(slices.Clone(u.container), u.name))
			groups[key] = append(groups[key], i)
		}
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		for _, i := range group {
			u := &units[i]
			h := sha256.New()
			n, body := seen[u.Span][0], seen[u.Span][1]
			if p := n.Parent(); p != nil && int(p.StartByte()) == u.head && p.EndByte() == n.EndByte() {
				n = p
			} else if u.head < int(n.StartByte()) {
				fmt.Fprintf(h, "%q", strings.Fields(string(s.data[u.head:n.StartByte()])))
			}
			digestSyntax(h, s, n)
			// A C++ registration macro leaves its body as a later sibling.
			if body.StartByte() >= n.EndByte() {
				digestSyntax(h, s, body)
			}
			u.syntax = fmt.Sprintf("%x", h.Sum(nil)[:12])
		}
	}
	return units
}

// digestSyntax writes node kinds, nesting and leaf text. Text a grammar leaves
// between children, such as string contents, is significant.
func digestSyntax(h hash.Hash, s source, n *node) {
	switch kind(n) {
	case "comment", "line_comment", "block_comment", "multiline_comment":
		return
	}
	fmt.Fprintf(h, "(%s", kind(n))
	literal := strings.Contains(kind(n), "string")
	at := n.StartByte()
	gap := func(end uint) {
		if end > at {
			if text := string(s.data[at:end]); literal || strings.TrimSpace(text) != "" {
				fmt.Fprintf(h, "%q", text)
			}
		}
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		gap(c.StartByte())
		digestSyntax(h, s, c)
		at = max(at, c.EndByte())
	}
	gap(n.EndByte())
	h.Write([]byte(")"))
}
