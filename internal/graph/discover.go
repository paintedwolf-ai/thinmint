package graph

import (
	"crypto/sha256"
	"regexp"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/graph/settlement"
)

var (
	jsTest          = regexp.MustCompile(`^(?:(?:xit|xtest|it|test)(?:\.(?:skip|only|concurrent|each|todo|serial|fixme))*(?:\(.*\))?|\w+\.test)$`)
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
	pyClasses            *pyClassIndex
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
	scope             string
	result            []unit
	shadow            map[string]bool
	count             int
	inKnownSetupHook  bool
	inExpectedFailure bool
	usedLocals        map[string]bool
	goSync            *settlement.GoSyncTracker
	webPromises       *settlement.WebPromiseTracker
}

func (s source) discover(root *node) []unit {
	b := builder{source: s, tests: TestFile(s.path), scope: s.path}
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
				fn := field(n, "function")
				if fn != nil && fn.EndByte()-fn.StartByte() <= 128 {
					if role := (webBindingIndex{s}).role(fn, 0); role == "setup" || role == "teardown" {
						return false
					}
				}
			}
		}
		return true
	})
	return b.result
}

const maxContainerDepth = maxWebAncestorWalk

func initTestIdentity(s source, u *unit, n *node) {
	u.fingerprint = sha256.Sum256(s.data[u.head:u.End])
	if s.adapter != nil && s.adapter.ownsContainer {
		return
	}
	labels, exhausted := enclosingContainer(s, n)
	if exhausted {
		u.container = []string{"\x00exhausted"}
		u.unknown = true
		return
	}
	u.container = labels
}

// enclosingContainer walks bounded lexical ancestors of a test declaration to
// collect structured enclosing class, module, namespace, or adapter-resolved
// suite names (outermost to innermost) without flattening delimiters.
// When the ancestor bound is reached, it returns (nil, true) so callers never
// assign a confident identity from a partial container path.
func enclosingContainer(s source, n *node) ([]string, bool) {
	var parts []string
	for p, depth := n.Parent(), 0; p != nil; p, depth = p.Parent(), depth+1 {
		if depth >= maxContainerDepth {
			return nil, true
		}
		if label := containerLabel(s, p); label != "" {
			parts = append(parts, label)
		}
	}
	if len(parts) == 0 {
		return nil, false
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
		"class", "module", "mod_item":
		if nameNode := field(p, "name"); nameNode != nil {
			return strings.TrimSpace(s.text(nameNode))
		}
		for _, c := range children(p) {
			switch kind(c) {
			case "identifier", "simple_identifier", "type_identifier", "constant", "namespace_identifier":
				return strings.TrimSpace(s.text(c))
			}
		}
	case "impl_item":
		if typ := field(p, "type"); typ != nil {
			return strings.TrimSpace(s.text(typ))
		}
	case "companion_object":
		return "companion"
	}
	if s.adapter != nil && s.adapter.suiteLabel != nil {
		return s.adapter.suiteLabel(s, p)
	}
	return ""
}

// firstSuiteStringArg extracts the first literal string or constant label
// argument from a resolved suite call, returning "" for dynamic/unresolved labels.
func firstSuiteStringArg(s source, p *node) string {
	args := field(p, "arguments")
	if args == nil {
		for _, c := range children(p) {
			if strings.Contains(kind(c), "argument") {
				args = c
				break
			}
		}
	}
	if args == nil {
		return ""
	}
	for _, arg := range children(args) {
		if arg == nil {
			continue
		}
		if kind(arg) == "argument" && arg.NamedChildCount() > 0 {
			arg = arg.NamedChild(0)
		}
		switch kind(arg) {
		case "string", "string_literal", "interpreted_string_literal", "line_string_literal":
			if label := strings.TrimSpace(trim(s.text(arg))); label != "" {
				return label
			}
		case "template_string":
			// Only static template literals without parsed template substitutions are resolved labels.
			hasSub := false
			for _, c := range children(arg) {
				if kind(c) == "template_substitution" || kind(c) == "interpolation" {
					hasSub = true
					break
				}
			}
			if !hasSub {
				if label := strings.TrimSpace(trim(s.text(arg))); label != "" {
					return label
				}
			}
		case "constant", "scope_resolution":
			if label := strings.TrimSpace(s.text(arg)); label != "" {
				return label
			}
		}
		break
	}
	return ""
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
		initTestIdentity(b.source, &u, n)
	}
	u.probe = b.membershipProbe(&u, body)
	u.testingParamIndex = -1
	if b.adapter.enrichUnit != nil {
		b.adapter.enrichUnit(b, &u, n, body)
	}
	if !test && u.loss == nil {
		u.failureExits = collectFailureExits(b.source, body)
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
		if webTestCallSkipped(b.text(fn)) {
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
