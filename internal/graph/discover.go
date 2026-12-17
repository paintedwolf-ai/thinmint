package graph

import (
	"crypto/sha256"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	testAttr = regexp.MustCompile(`#\[(?:[\w:]+::)?(?:test|rstest)(?:\(|\])`)
	jsTest   = regexp.MustCompile(`^(?:(?:xit|xtest|it|test)(?:\.(?:skip|only|concurrent|each|todo|serial|fixme))*(?:\(.*\))?|\w+\.test)$`)
	subtest  = regexp.MustCompile(`^\w+\.Run$`)
	goTest   = regexp.MustCompile(`^Test(?:[^a-z]|$)`)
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
func (s source) params(n *node) []string {
	p := field(n, "parameters")
	if p == nil {
		return nil
	}
	var args []string
	for i := uint(0); i < p.NamedChildCount(); i++ {
		a := p.NamedChild(i)
		switch s.lang {
		case "go":
			for j := uint(0); j+1 < a.NamedChildCount(); j++ {
				args = append(args, s.text(a.NamedChild(j)))
			}
		case "rs":
			args = append(args, s.text(field(a, "pattern")))
		default:
			v := s.text(a)
			if a.Kind() != "identifier" && a.NamedChildCount() > 0 {
				v = s.text(a.NamedChild(0))
			}
			args = append(args, v)
		}
	}
	return args
}
func (s source) function(n *node) (string, *node, bool) {
	if n == nil {
		return "", nil, false
	}
	name := s.text(field(n, "name"))
	body := field(n, "body")
	switch n.Kind() {
	case "function_declaration", "method_declaration":
		return name, body, s.lang == "go" && goTest.MatchString(name)
	case "function_definition":
		return name, body, strings.HasPrefix(name, "test")
	case "function_item":
		return name, body, testAttr.MatchString(s.preceding(n))
	case "call_expression":
		target := field(n, "function")
		if kind(target) == "call_expression" {
			target = field(target, "function")
		}
		fn := s.text(target)
		if s.lang == "go" {
			if !subtest.MatchString(fn) {
				return "", nil, false
			}
		} else if s.lang == "rs" || !jsTest.MatchString(fn) && s.webRole(target, 0) != "tape" {
			return "", nil, false
		}
		a := field(n, "arguments")
		if a == nil || a.NamedChildCount() < 2 {
			return "", nil, false
		}
		for i := uint(1); i < a.NamedChildCount(); i++ {
			cb := a.NamedChild(i)
			switch cb.Kind() {
			case "func_literal", "arrow_function", "function_expression":
				return trim(s.text(a.NamedChild(0))), field(cb, "body"), true
			}
		}
	}
	return "", nil, false
}

type builder struct {
	pyImports  map[string]string
	pyAssigned map[string]bool
	goPackages map[string]string
	wrappers   map[string]rustForward
	source
	tests  bool
	scope  string
	result []unit
	shadow map[string]bool
	count  int
}

func (s source) discover(root *node) []unit {
	b := builder{source: s, tests: TestFile(s.path), scope: s.path}
	if b.tests && (s.lang == "js" || s.lang == "ts" || s.lang == "tsx") {
		s.webIndex(root)
	}
	if s.lang == "py" {
		b.pyImports = s.pythonImports(root)
	}
	if s.lang == "go" {
		b.goPackages = s.goImports(root)
	}
	if s.lang == "rs" {
		b.wrappers = s.rustWrappers(root)
	}
	if s.lang == "go" {
		for _, c := range children(root) {
			if kind(c) == "package_clause" {
				b.scope = filepath.Dir(s.path) + ":" + s.text(c)
				break
			}
		}
	}
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "function_item", "function_definition", "function_declaration", "method_declaration":
			name, body, test := s.function(n)
			if body != nil {
				if kind(n) == "method_declaration" {
					name = s.text(field(n, "receiver")) + "." + name
				}
				if kind(n) == "function_item" && kind(n.Parent()) == "declaration_list" && kind(n.Parent().Parent()) == "impl_item" {
					name = s.text(field(n.Parent().Parent(), "type")) + "::" + name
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
		case "call_expression":
			if !b.tests {
				return false
			}
			if name, body, test := s.function(n); test {
				b.collect(n, body, name, true, nil)
				return false
			}
			if role := s.webRole(field(n, "function"), 0); role == "setup" || role == "teardown" {
				return false
			}
		}
		return true
	})
	return b.result
}

func (b *builder) collect(n, body *node, name string, test bool, setup []event) {
	if body == nil || name == "" {
		return
	}
	u := unit{Span: b.span(n), scope: b.scope, lang: b.lang, name: name, params: b.params(n), test: test, loss: b.lossSite(n)}
	u.head = u.Start
	if b.lang == "py" && kind(n.Parent()) == "decorated_definition" {
		u.head = int(n.Parent().StartByte())
	}
	if b.lang == "rs" {
		for p := n.PrevNamedSibling(); p != nil && kind(p) == "attribute_item"; p = p.PrevNamedSibling() {
			u.head = int(p.StartByte())
		}
	}
	if test {
		u.fingerprint = sha256.Sum256(b.data[u.head:u.End])
	}
	u.probe = b.membershipProbe(&u, body)
	if u.loss == nil {
		u.goResults = b.goResults(n)
	}
	u.helper = !test && b.testingHelper(n)
	if b.lang == "js" || b.lang == "ts" || b.lang == "tsx" {
		if test {
			u.captured = b.captures(n, b.params(body.Parent()))
		} else {
			u.projection = b.projectText(body, u.params)
		}
	}
	u.testingParamIndex = -1
	if b.lang == "go" {
		u.testingParam, u.testingParamIndex = b.goTestingParam(body.Parent())
		if ps := children(field(n, "parameters")); len(ps) > 0 && kind(ps[len(ps)-1]) == "variadic_parameter_declaration" {
			u.variadic = true
		}
	}
	// Complex production control remains opaque until its full effects can
	// be summarized. Never inline an arbitrary application into a test.
	guarded := !test && !b.tests && !u.helper && guardedReturns(body)
	if !test && (body.EndByte()-body.StartByte() > 8192 || u.loss != nil || !b.tests && !u.helper && !guarded && complexBody(body)) {
		u.unknown = true
		b.result = append(b.result, u)
		return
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
				if a := field(fn, "arguments"); a != nil && a.NamedChildCount() > 0 {
					u.rows = b.rows(a.NamedChild(0))
					if len(u.rows) == 0 {
						u.unknown = true
					}
				}
				fn = field(fn, "function")
			}
		}
		switch b.text(fn) {
		case "it.skip", "test.skip", "xit", "xtest", "it.todo", "test.todo":
			u.skipped = true
		}
		if b.lang == "rs" {
			attrs := b.preceding(n)
			u.skipped = strings.Contains(attrs, "#[ignore")
			if strings.Contains(attrs, "#[should_panic") {
				setup = append(setup, event{op: "check", name: "throws", at: u.Span, expr: "should_panic"})
			}
		}
		if b.lang == "py" && kind(n.Parent()) == "decorated_definition" {
			for _, dec := range children(n.Parent()) {
				if kind(dec) != "decorator" {
					continue
				}
				item := dec.NamedChild(0)
				a := field(item, "arguments")
				if kind(item) == "call" {
					item = field(item, "function")
				}
				entry, _ := b.pythonDecoratorEntry(b.text(item))
				switch {
				case entry.Registration == "skip":
					u.skipped = true
				case entry.Registration == "rows":
					if a != nil && a.NamedChildCount() > 1 {
						u.rows = b.rows(a.NamedChild(1))
						if len(u.rows) == 0 {
							u.unknown = true
						}
						u.params = strings.Split(trim(b.text(a.NamedChild(0))), ",")
						for i, p := range u.params {
							u.params[i] = strings.TrimSpace(p)
						}
					}
				}
			}
		}
		if len(u.rows) != 0 {
			b.parameterUses(&u, body, "")
			b.titleUses(&u, field(n, "arguments"))
		}
	}
	prev, prevAssigned, count := b.shadow, b.pyAssigned, b.count
	b.count = 0
	b.shadow = map[string]bool{}
	b.pyAssigned = map[string]bool{}
	for _, p := range u.params {
		b.shadow[p] = true
	}
	if b.lang == "py" {
		b.pyShadow = b.shadow
		for _, name := range []string{"type", "isinstance"} {
			if _, ok := b.pyImports[name]; ok {
				b.shadow[name] = true
			}
		}
		b.pythonLocals(body)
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
		var bodyEvents []event
		if guard, ok := b.guardHelper(&u, n, body); ok {
			bodyEvents = []event{guard}
		} else {
			bodyEvents = b.block(&u, body, 0)
		}
		if test && b.bindings != nil && b.bindings.web != nil {
			rendered := false
			for _, e := range bodyEvents {
				if e.op == "bind" && slices.Contains(e.names, renderedView) {
					if rendered {
						setup = append(setup, event{op: "unknown", name: "multiple renders", at: e.at})
						break
					}
					rendered = true
				}
			}
		}
		if test && b.webRole(field(n, "function"), 0) == "tape" {
			bodyEvents = tapeCompletion(bodyEvents, u.Span)
		}
		u.events = append(slices.Clone(setup), bodyEvents...)
		if !test && (kind(n) == "arrow_function" && kind(body) != "statement_block" || b.lang == "rs" && body.NamedChildCount() > 0) {
			last := body
			if b.lang == "rs" {
				last = body.NamedChild(body.NamedChildCount() - 1)
			}
			if !slices.Contains([]string{"let_declaration", "expression_statement", "return_expression"}, kind(last)) {
				if len(u.events) > 0 && u.events[len(u.events)-1].op == "eval" {
					u.events = u.events[:len(u.events)-1]
				}
				u.events = append(u.events, event{op: "return", at: b.span(last), args: []term{b.term(last, 0)}})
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
	b.shadow, b.pyAssigned, b.count = prev, prevAssigned, count
	if b.lang == "py" {
		b.pyShadow = prev
	}
	b.result = append(b.result, u)
}

func (s source) rows(n *node) [][]term {
	if !slices.Contains([]string{"list", "tuple", "array"}, kind(n)) || n.NamedChildCount() > 256 {
		return nil
	}
	var rows [][]term
	for _, row := range children(n) {
		if kind(row) == "tuple" || kind(row) == "array" {
			rows = append(rows, s.terms(children(row), 0))
		} else {
			rows = append(rows, []term{s.term(row, 0)})
		}
	}
	return rows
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
		case "if_statement", "for_statement", "while_statement", "switch_statement", "match_expression", "try_statement", "switch_expression", "expression_switch_statement", "go_statement", "defer_statement":
			return true
		}
	}
	return false
}
