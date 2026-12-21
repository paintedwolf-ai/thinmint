package graph

import (
	"slices"
	"strings"
)

func (b *builder) indexWebPromises(root *node) {
	b.webAsyncFuncs = map[string]bool{}
	b.webShadowedGlobals = map[string]bool{}
	markShadow := func(name string) {
		if name == "Promise" || name == "fetch" {
			b.webShadowedGlobals[name] = true
		}
	}
	traverse(root, func(n *node) bool {
		switch kind(n) {
		case "function_declaration":
			name := b.text(field(n, "name"))
			markShadow(name)
			if name != "" && isAsyncNode(b.source, n) {
				b.webAsyncFuncs[name] = true
			}
			return false
		case "class_declaration":
			markShadow(b.text(field(n, "name")))
			return false
		case "variable_declarator":
			nameNode := field(n, "name")
			if kind(nameNode) == "identifier" {
				name := b.text(nameNode)
				markShadow(name)
				val := field(n, "value")
				if (kind(val) == "arrow_function" || kind(val) == "function_expression") && isAsyncNode(b.source, val) {
					b.webAsyncFuncs[name] = true
				}
			}
		case "import_specifier":
			alias := field(n, "alias")
			if alias != nil {
				markShadow(b.text(alias))
			} else {
				markShadow(b.text(field(n, "name")))
			}
		case "namespace_import":
			for _, c := range children(n) {
				if kind(c) == "identifier" {
					markShadow(b.text(c))
				}
			}
		case "import_clause":
			for _, c := range children(n) {
				if kind(c) == "identifier" {
					markShadow(b.text(c))
				}
			}
		}
		return true
	})
}

func (b *builder) webGlobalShadowed(u *unit, name string) bool {
	return b.webShadowedGlobals[name] || b.shadow[name] || slices.Contains(u.params, name)
}

func (b *builder) collectWebPromiseVars(u *unit, body *node) map[string]bool {
	out := map[string]bool{}
	var walk func(n *node)
	walk = func(n *node) {
		if n == nil {
			return
		}
		switch kind(n) {
		case "arrow_function", "function_expression", "function", "function_declaration":
			if n != body {
				return
			}
		case "variable_declarator":
			nameNode := field(n, "name")
			val := field(n, "value")
			if kind(nameNode) == "identifier" {
				name := b.text(nameNode)
				if b.webIsProvenPromise(u, val, out) {
					out[name] = true
				} else {
					delete(out, name)
				}
			}
			return
		case "assignment_expression":
			left := field(n, "left")
			right := field(n, "right")
			if kind(left) == "identifier" {
				name := b.text(left)
				if b.webIsProvenPromise(u, right, out) {
					out[name] = true
				} else {
					delete(out, name)
				}
			}
			return
		}
		for _, c := range children(n) {
			walk(c)
		}
	}
	walk(body)
	return out
}

func (b *builder) webIsProvenPromise(u *unit, expr *node, promVars map[string]bool) bool {
	for kind(expr) == "parenthesized_expression" && expr.NamedChildCount() == 1 {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return false
	}
	switch kind(expr) {
	case "new_expression":
		ctor := field(expr, "constructor")
		return kind(ctor) == "identifier" && b.text(ctor) == "Promise" && !b.webGlobalShadowed(u, "Promise")
	case "call_expression":
		fn := field(expr, "function")
		switch kind(fn) {
		case "identifier":
			name := b.text(fn)
			if name == "fetch" && !b.webGlobalShadowed(u, "fetch") {
				return true
			}
			return b.webAsyncFuncs[name] && !b.shadow[name] && !slices.Contains(u.params, name)
		case "member_expression":
			obj := field(fn, "object")
			prop := b.text(field(fn, "property"))
			if kind(obj) == "identifier" && b.text(obj) == "Promise" && !b.webGlobalShadowed(u, "Promise") {
				switch prop {
				case "resolve", "reject", "all", "race", "allSettled", "any":
					return true
				}
			}
			if prop == "then" || prop == "catch" || prop == "finally" {
				return b.webIsProvenPromise(u, obj, promVars)
			}
		}
	case "identifier":
		return promVars[b.text(expr)]
	}
	return false
}

func (b *builder) webUnsettledThen(u *unit, n *node, sub func(*node) []event) ([]event, bool) {
	if !u.test || b.bindings == nil || b.bindings.web == nil || len(u.params) > 0 {
		return nil, false
	}
	fn := field(n, "function")
	if kind(fn) != "member_expression" {
		return nil, false
	}
	prop := b.text(field(fn, "property"))
	if prop != "then" && prop != "catch" && prop != "finally" {
		return nil, false
	}
	if !b.webIsProvenPromise(u, field(fn, "object"), b.webPromiseVars) {
		return nil, false
	}
	p := n.Parent()
	for kind(p) == "parenthesized_expression" {
		p = p.Parent()
	}
	if kind(p) != "expression_statement" {
		return nil, false
	}
	var out []event
	for _, arg := range children(field(n, "arguments")) {
		if kind(arg) == "arrow_function" || kind(arg) == "function_expression" || kind(arg) == "function" {
			if body := field(arg, "body"); body != nil {
				if lowered := sub(body); len(lowered) > 0 {
					out = append(out, event{
						op:      "region",
						expr:    "detached",
						variant: "promise_callback",
						at:      b.span(arg),
						body:    lowered,
					})
				}
			}
		}
	}
	if len(out) == 0 {
		return nil, false
	}
	return out, true
}

func hasAnyCheckEvent(events []event) bool {
	for _, e := range events {
		if e.op == "check" || hasAnyCheckEvent(e.body) || hasAnyCheckEvent(e.other) || hasAnyCheckEvent(e.cleanup) {
			return true
		}
	}
	return false
}

func goIsReceiveExpr(s source, n *node) bool {
	if kind(n) != "unary_expression" {
		return false
	}
	if op := field(n, "operator"); op != nil {
		return s.text(op) == "<-"
	}
	return n.ChildCount() == 2 && !n.Child(0).IsNamed() && s.text(n.Child(0)) == "<-"
}

func (b *builder) goQualifiedSyncKind(typeNode *node) string {
	for kind(typeNode) == "pointer_type" && typeNode.NamedChildCount() == 1 {
		typeNode = typeNode.NamedChild(0)
	}
	if kind(typeNode) == "channel_type" {
		return "chan"
	}
	if kind(typeNode) != "qualified_type" {
		return ""
	}
	pkg := b.text(field(typeNode, "package"))
	name := b.text(field(typeNode, "name"))
	importPath := b.goPackages[pkg]
	if importPath == "sync" && name == "WaitGroup" {
		return "waitgroup"
	}
	if importPath == "golang.org/x/sync/errgroup" && name == "Group" {
		return "errgroup"
	}
	return ""
}

func (b *builder) goExprSyncKind(expr *node) string {
	for kind(expr) == "parenthesized_expression" && expr.NamedChildCount() == 1 {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return ""
	}
	switch kind(expr) {
	case "unary_expression":
		if op := field(expr, "operator"); op != nil && b.text(op) == "&" {
			return b.goExprSyncKind(field(expr, "operand"))
		}
	case "composite_literal":
		return b.goQualifiedSyncKind(field(expr, "type"))
	case "call_expression":
		fn := field(expr, "function")
		args := children(field(expr, "arguments"))
		if kind(fn) == "identifier" {
			switch b.text(fn) {
			case "make":
				if len(args) >= 1 && kind(args[0]) == "channel_type" {
					return "chan"
				}
			case "new":
				if len(args) == 1 {
					return b.goQualifiedSyncKind(args[0])
				}
			}
		}
		if kind(fn) == "selector_expression" {
			pkg := b.text(field(fn, "operand"))
			sel := b.text(field(fn, "field"))
			if b.goPackages[pkg] == "golang.org/x/sync/errgroup" && sel == "WithContext" {
				return "errgroup"
			}
		}
	}
	return ""
}

func (b *builder) collectGoSyncVars(body *node) map[string]string {
	out := map[string]string{}
	var walk func(n *node)
	walk = func(n *node) {
		if n == nil {
			return
		}
		switch kind(n) {
		case "func_literal":
			return
		case "var_spec":
			syncKind := b.goQualifiedSyncKind(field(n, "type"))
			valList := field(n, "value")
			if syncKind == "" && valList != nil && valList.NamedChildCount() == 1 {
				syncKind = b.goExprSyncKind(valList.NamedChild(0))
			}
			for _, c := range children(n) {
				if kind(c) == "identifier" {
					name := b.text(c)
					if syncKind != "" {
						out[name] = syncKind
					} else {
						delete(out, name)
					}
				}
			}
			return
		case "short_var_declaration":
			lhs := children(field(n, "left"))
			rhs := children(field(n, "right"))
			if len(rhs) == 1 {
				syncKind := b.goExprSyncKind(rhs[0])
				if syncKind == "errgroup" && len(lhs) >= 1 && kind(lhs[0]) == "identifier" {
					out[b.text(lhs[0])] = "errgroup"
					return
				}
			}
			for i, l := range lhs {
				if kind(l) != "identifier" {
					continue
				}
				name := b.text(l)
				if i < len(rhs) {
					if sk := b.goExprSyncKind(rhs[i]); sk != "" {
						out[name] = sk
						continue
					}
				}
				delete(out, name)
			}
			return
		case "assignment_statement":
			lhs := children(field(n, "left"))
			rhs := children(field(n, "right"))
			for i, l := range lhs {
				if kind(l) != "identifier" {
					continue
				}
				name := b.text(l)
				if i < len(rhs) {
					if sk := b.goExprSyncKind(rhs[i]); sk != "" {
						out[name] = sk
						continue
					}
				}
				delete(out, name)
			}
			return
		}
		for _, c := range children(n) {
			walk(c)
		}
	}
	walk(body)
	return out
}

func (b *builder) goGoroutineSettleKeys(fnNode, body *node) []string {
	if len(b.goSyncVars) == 0 || body == nil {
		return nil
	}
	shadowed := map[string]bool{}
	for _, p := range b.params(fnNode) {
		shadowed[p] = true
	}
	var keys []string
	addKey := func(k string) {
		if k != "" && !slices.Contains(keys, k) {
			keys = append(keys, k)
		}
	}
	var walk func(n *node)
	walk = func(n *node) {
		if n == nil {
			return
		}
		switch kind(n) {
		case "func_literal":
			return
		case "short_var_declaration":
			for _, l := range children(field(n, "left")) {
				if kind(l) == "identifier" {
					shadowed[b.text(l)] = true
				}
			}
		case "var_spec":
			for _, c := range children(n) {
				if kind(c) == "identifier" {
					shadowed[b.text(c)] = true
				}
			}
		case "send_statement":
			ch := field(n, "channel")
			if kind(ch) == "identifier" {
				name := b.text(ch)
				if !shadowed[name] && b.goSyncVars[name] == "chan" {
					addKey("chan:" + name)
				}
			}
		case "call_expression":
			fn := field(n, "function")
			args := children(field(n, "arguments"))
			switch kind(fn) {
			case "selector_expression":
				op := field(fn, "operand")
				sel := b.text(field(fn, "field"))
				if kind(op) == "identifier" && sel == "Done" && len(args) == 0 {
					name := b.text(op)
					if !shadowed[name] && b.goSyncVars[name] == "waitgroup" {
						addKey("waitgroup:" + name)
					}
				}
			case "identifier":
				if b.text(fn) == "close" && !shadowed["close"] && len(args) == 1 && kind(args[0]) == "identifier" {
					name := b.text(args[0])
					if !shadowed[name] && b.goSyncVars[name] == "chan" {
						addKey("chan:" + name)
					}
				}
			}
		}
		for _, c := range children(n) {
			walk(c)
		}
	}
	walk(body)
	return keys
}

func (b *builder) goUnsettledGo(n *node, sub func(*node) []event) ([]event, bool) {
	if b.lang != "go" || n.NamedChildCount() != 1 {
		return nil, false
	}
	call := n.NamedChild(0)
	if kind(call) != "call_expression" {
		return nil, false
	}
	fn := field(call, "function")
	if kind(fn) != "func_literal" {
		return nil, false
	}
	body := field(fn, "body")
	if body == nil {
		return nil, false
	}
	ev := sub(body)
	if !hasAnyCheckEvent(ev) {
		return nil, false
	}
	return []event{{
		op:         "region",
		expr:       "detached",
		variant:    "goroutine",
		at:         b.span(n),
		body:       ev,
		settleKeys: b.goGoroutineSettleKeys(fn, body),
	}}, true
}

func (b *builder) goErrgroupGo(n *node, sub func(*node) []event) ([]event, bool) {
	if b.lang != "go" || len(b.goSyncVars) == 0 {
		return nil, false
	}
	fn := field(n, "function")
	if kind(fn) != "selector_expression" {
		return nil, false
	}
	op := field(fn, "operand")
	if kind(op) != "identifier" || b.text(field(fn, "field")) != "Go" {
		return nil, false
	}
	groupName := b.text(op)
	if b.goSyncVars[groupName] != "errgroup" {
		return nil, false
	}
	args := children(field(n, "arguments"))
	if len(args) != 1 || kind(args[0]) != "func_literal" {
		return nil, false
	}
	body := field(args[0], "body")
	if body == nil {
		return nil, false
	}
	ev := sub(body)
	if !hasAnyCheckEvent(ev) {
		return nil, false
	}
	return []event{{
		op:         "region",
		expr:       "detached",
		variant:    "goroutine",
		at:         b.span(n),
		body:       ev,
		settleKeys: []string{"errgroup:" + groupName},
	}}, true
}

func tagGoSettleEvents(events []event, syncVars map[string]string) {
	for i := range events {
		e := &events[i]
		if e.op == "eval" || e.op == "bind" || e.op == "write" {
			var keys []string
			var scanTerm func(t term)
			scanTerm = func(t term) {
				if t.kind == "expression" && t.name == "<-" && len(t.args) == 1 && t.args[0].kind == "id" {
					ch := t.args[0].raw
					if syncVars[ch] == "chan" && !slices.Contains(keys, "chan:"+ch) {
						keys = append(keys, "chan:"+ch)
					}
				}
				if t.kind == "call" {
					if recv, method, ok := strings.Cut(t.name, "."); ok && method == "Wait" {
						if k := syncVars[recv]; (k == "waitgroup" || k == "errgroup") && !slices.Contains(keys, k+":"+recv) {
							keys = append(keys, k+":"+recv)
						}
					}
				}
				for _, arg := range t.args {
					scanTerm(arg)
				}
			}
			for _, a := range e.args {
				scanTerm(a)
			}
			if len(keys) > 0 {
				e.settleKeys = keys
			}
		}
		if len(e.body) > 0 && e.op != "region" {
			tagGoSettleEvents(e.body, syncVars)
		}
		if len(e.other) > 0 {
			tagGoSettleEvents(e.other, syncVars)
		}
		if len(e.cleanup) > 0 {
			tagGoSettleEvents(e.cleanup, syncVars)
		}
	}
}
