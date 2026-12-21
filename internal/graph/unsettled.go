package graph

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type goSyncBinding struct {
	kind  string // "waitgroup" or "chan"
	id    int
	added bool // for waitgroup: wg.Add(k>0) observed before goroutine launch
}

// indexWebPromises records only direct top-level async function declarations
// and top-level bindings that shadow Promise or fetch. Nested declarations are
// never treated as file-wide.
func (b *builder) indexWebPromises(root *node) {
	b.webAsyncFuncs = map[string]bool{}
	b.webShadowedGlobals = map[string]bool{}
	markShadow := func(name string) {
		if name == "Promise" || name == "fetch" {
			b.webShadowedGlobals[name] = true
		}
	}
	inspectDecl := func(n *node) {
		switch kind(n) {
		case "function_declaration":
			name := b.text(field(n, "name"))
			markShadow(name)
			if name != "" && isAsyncNode(b.source, n) {
				b.webAsyncFuncs[name] = true
			}
		case "class_declaration":
			markShadow(b.text(field(n, "name")))
		case "lexical_declaration", "variable_declaration":
			for _, c := range children(n) {
				if kind(c) != "variable_declarator" {
					continue
				}
				nameNode := field(c, "name")
				if kind(nameNode) != "identifier" {
					continue
				}
				name := b.text(nameNode)
				markShadow(name)
				val := field(c, "value")
				if (kind(val) == "arrow_function" || kind(val) == "function_expression") && isAsyncNode(b.source, val) {
					b.webAsyncFuncs[name] = true
				}
			}
		case "import_statement":
			traverse(n, func(c *node) bool {
				switch kind(c) {
				case "import_specifier":
					if alias := field(c, "alias"); alias != nil {
						markShadow(b.text(alias))
					} else {
						markShadow(b.text(field(c, "name")))
					}
				case "namespace_import", "import_clause":
					for _, id := range children(c) {
						if kind(id) == "identifier" {
							markShadow(b.text(id))
						}
					}
				}
				return true
			})
		}
	}
	for _, stmt := range children(root) {
		if kind(stmt) == "export_statement" {
			if decl := field(stmt, "declaration"); decl != nil {
				inspectDecl(decl)
			}
			continue
		}
		inspectDecl(stmt)
	}
}

func (b *builder) webGlobalShadowed(u *unit, name string) bool {
	return b.webShadowedGlobals[name] || b.shadow[name] || slices.Contains(u.params, name)
}

func (b *builder) webTrackPromiseDecl(u *unit, n *node) {
	switch kind(n) {
	case "variable_declarator":
		nameNode := field(n, "name")
		if kind(nameNode) != "identifier" {
			return
		}
		name := b.text(nameNode)
		if b.webIsProvenPromise(u, field(n, "value")) {
			b.webPromiseVars[name] = true
		} else {
			delete(b.webPromiseVars, name)
		}
	case "assignment_expression":
		left := field(n, "left")
		if kind(left) != "identifier" {
			return
		}
		name := b.text(left)
		if b.webReassigned != nil {
			b.webReassigned[name] = true
		}
		if b.webIsProvenPromise(u, field(n, "right")) {
			b.webPromiseVars[name] = true
		} else {
			delete(b.webPromiseVars, name)
		}
	}
}

func (b *builder) webIsProvenPromise(u *unit, expr *node) bool {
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
				return b.webIsProvenPromise(u, obj)
			}
		}
	case "identifier":
		return b.webPromiseVars[b.text(expr)]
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
	if !b.webIsProvenPromise(u, field(fn, "object")) {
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
	if b.goPackages[pkg] == "sync" && name == "WaitGroup" {
		return "waitgroup"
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
	}
	return ""
}

func (b *builder) goNewSyncBinding(syncKind string) goSyncBinding {
	b.goSyncNextID++
	return goSyncBinding{kind: syncKind, id: b.goSyncNextID}
}

func (b *builder) goTrackSyncDecl(n *node) {
	switch kind(n) {
	case "var_spec":
		syncKind := b.goQualifiedSyncKind(field(n, "type"))
		valList := field(n, "value")
		if syncKind == "" && valList != nil && valList.NamedChildCount() == 1 {
			syncKind = b.goExprSyncKind(valList.NamedChild(0))
		}
		for _, c := range children(n) {
			if kind(c) != "identifier" {
				continue
			}
			name := b.text(c)
			if syncKind != "" {
				b.goSyncScope[name] = b.goNewSyncBinding(syncKind)
			} else {
				delete(b.goSyncScope, name)
			}
		}
	case "short_var_declaration":
		lhs := children(field(n, "left"))
		rhs := children(field(n, "right"))
		for i, l := range lhs {
			if kind(l) != "identifier" {
				continue
			}
			name := b.text(l)
			if i < len(rhs) {
				if sk := b.goExprSyncKind(rhs[i]); sk != "" {
					b.goSyncScope[name] = b.goNewSyncBinding(sk)
					continue
				}
			}
			delete(b.goSyncScope, name)
		}
	case "assignment_statement":
		lhs := children(field(n, "left"))
		rhs := children(field(n, "right"))
		for i, l := range lhs {
			if kind(l) != "identifier" {
				continue
			}
			name := b.text(l)
			if b.goSyncReassigned != nil {
				b.goSyncReassigned[name] = true
			}
			if i < len(rhs) {
				if sk := b.goExprSyncKind(rhs[i]); sk != "" {
					b.goSyncScope[name] = b.goNewSyncBinding(sk)
					continue
				}
			}
			delete(b.goSyncScope, name)
		}
	}
}

func (b *builder) goTrackWaitGroupAdd(n *node) {
	fn := field(n, "function")
	if kind(fn) != "selector_expression" {
		return
	}
	op := field(fn, "operand")
	if kind(op) != "identifier" || b.text(field(fn, "field")) != "Add" {
		return
	}
	args := children(field(n, "arguments"))
	if len(args) != 1 || kind(args[0]) != "int_literal" {
		return
	}
	v, err := strconv.Atoi(strings.ReplaceAll(b.text(args[0]), "_", ""))
	if err != nil || v <= 0 {
		return
	}
	name := b.text(op)
	if bind, ok := b.goSyncScope[name]; ok && bind.kind == "waitgroup" {
		bind.added = true
		b.goSyncScope[name] = bind
	}
}

func (b *builder) goWaitSettleKeys(n *node) []string {
	fn := field(n, "function")
	if kind(fn) != "selector_expression" {
		return nil
	}
	op := field(fn, "operand")
	if kind(op) != "identifier" || b.text(field(fn, "field")) != "Wait" {
		return nil
	}
	if len(children(field(n, "arguments"))) != 0 {
		return nil
	}
	if bind, ok := b.goSyncScope[b.text(op)]; ok && bind.kind == "waitgroup" {
		return []string{fmt.Sprintf("waitgroup:%d", bind.id)}
	}
	return nil
}

func (b *builder) goReceiveSettleKeys(n *node) []string {
	if !goIsReceiveExpr(b.source, n) || b.goSyncScope == nil {
		return nil
	}
	operand := field(n, "operand")
	if operand == nil && n.NamedChildCount() == 1 {
		operand = n.NamedChild(0)
	}
	if kind(operand) != "identifier" {
		return nil
	}
	if bind, ok := b.goSyncScope[b.text(operand)]; ok && bind.kind == "chan" {
		if b.goChanSignals != nil && b.goChanSignals[bind.id] != 1 {
			return nil
		}
		return []string{fmt.Sprintf("chan:%d", bind.id)}
	}
	return nil
}

func (b *builder) goRecordChanSend(n *node) {
	if b.goChanSignals == nil || b.goSyncScope == nil || kind(n) != "send_statement" {
		return
	}
	ch := field(n, "channel")
	if kind(ch) == "identifier" {
		if bind, ok := b.goSyncScope[b.text(ch)]; ok && bind.kind == "chan" {
			b.goChanSignals[bind.id]++
		}
	}
}

func (b *builder) goRecordChanCallSignal(n *node) {
	if b.goChanSignals == nil || b.goSyncScope == nil || kind(n) != "call_expression" {
		return
	}
	fn := field(n, "function")
	args := children(field(n, "arguments"))
	if kind(fn) == "identifier" && b.text(fn) == "close" && len(args) == 1 && kind(args[0]) == "identifier" {
		if bind, ok := b.goSyncScope[b.text(args[0])]; ok && bind.kind == "chan" {
			b.goChanSignals[bind.id]++
		}
		return
	}
	// If a bound channel escapes to another call, competing sends are unknown.
	for _, arg := range args {
		if kind(arg) == "identifier" {
			if bind, ok := b.goSyncScope[b.text(arg)]; ok && bind.kind == "chan" {
				b.goChanSignals[bind.id] += 2
			}
		}
	}
}

func (b *builder) goRecordGoroutineChanSignals(fnNode, body *node) {
	if b.goChanSignals == nil || b.goSyncScope == nil || body == nil {
		return
	}
	shadowed := map[string]bool{}
	for _, p := range b.params(fnNode) {
		shadowed[p] = true
	}
	var walk func(n *node)
	walk = func(n *node) {
		if n == nil {
			return
		}
		switch kind(n) {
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
				if !shadowed[name] {
					if bind, ok := b.goSyncScope[name]; ok && bind.kind == "chan" {
						b.goChanSignals[bind.id]++
					}
				}
			}
		case "call_expression":
			fn := field(n, "function")
			args := children(field(n, "arguments"))
			if kind(fn) == "identifier" && b.text(fn) == "close" && !shadowed["close"] && len(args) == 1 && kind(args[0]) == "identifier" {
				name := b.text(args[0])
				if !shadowed[name] {
					if bind, ok := b.goSyncScope[name]; ok && bind.kind == "chan" {
						b.goChanSignals[bind.id]++
					}
				}
			}
		}
		for _, c := range children(n) {
			walk(c)
		}
	}
	walk(body)
}

func (b *builder) goSettleKeysFromDecl(n *node) []string {
	var rhs []*node
	switch kind(n) {
	case "short_var_declaration", "assignment_statement":
		rhs = children(field(n, "right"))
	case "var_spec":
		if valList := field(n, "value"); valList != nil {
			rhs = children(valList)
		}
	default:
		return nil
	}
	var keys []string
	for _, expr := range rhs {
		for _, k := range b.goReceiveSettleKeys(expr) {
			if !slices.Contains(keys, k) {
				keys = append(keys, k)
			}
		}
	}
	return keys
}

// goStatementSignalKey returns the proven completion signal key for a single
// straight-line statement (or deferred call) inside a goroutine body.
func (b *builder) goStatementSignalKey(stmt *node, shadowed map[string]bool) string {
	if stmt == nil {
		return ""
	}
	if kind(stmt) == "expression_statement" && stmt.NamedChildCount() == 1 {
		stmt = stmt.NamedChild(0)
	}
	switch kind(stmt) {
	case "send_statement":
		ch := field(stmt, "channel")
		if kind(ch) == "identifier" {
			name := b.text(ch)
			if !shadowed[name] {
				if bind, ok := b.goSyncScope[name]; ok && bind.kind == "chan" {
					return fmt.Sprintf("chan:%d", bind.id)
				}
			}
		}
	case "call_expression":
		fn := field(stmt, "function")
		args := children(field(stmt, "arguments"))
		switch kind(fn) {
		case "selector_expression":
			op := field(fn, "operand")
			if kind(op) == "identifier" && b.text(field(fn, "field")) == "Done" && len(args) == 0 {
				name := b.text(op)
				if !shadowed[name] {
					if bind, ok := b.goSyncScope[name]; ok && bind.kind == "waitgroup" && bind.added {
						return fmt.Sprintf("waitgroup:%d", bind.id)
					}
				}
			}
		case "identifier":
			if b.text(fn) == "close" && !shadowed["close"] && len(args) == 1 && kind(args[0]) == "identifier" {
				name := b.text(args[0])
				if !shadowed[name] {
					if bind, ok := b.goSyncScope[name]; ok && bind.kind == "chan" {
						return fmt.Sprintf("chan:%d", bind.id)
					}
				}
			}
		}
	}
	return ""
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
	// Count all channel signals in every goroutine (including checkless senders)
	// before checking whether this goroutine contains assertions.
	b.goRecordGoroutineChanSignals(fn, body)
	stmts := children(body)
	if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
		stmts = children(stmts[0])
	}

	shadowed := map[string]bool{}
	for _, p := range b.params(fn) {
		shadowed[p] = true
	}

	var deferKeys []string
	directSignal := make([]string, len(stmts))
	for i, stmt := range stmts {
		switch kind(stmt) {
		case "short_var_declaration":
			for _, l := range children(field(stmt, "left")) {
				if kind(l) == "identifier" {
					shadowed[b.text(l)] = true
				}
			}
		case "var_declaration":
			for _, spec := range children(stmt) {
				if kind(spec) == "var_spec" {
					for _, c := range children(spec) {
						if kind(c) == "identifier" {
							shadowed[b.text(c)] = true
						}
					}
				}
			}
		case "defer_statement":
			if stmt.NamedChildCount() == 1 {
				if k := b.goStatementSignalKey(stmt.NamedChild(0), shadowed); k != "" && !slices.Contains(deferKeys, k) {
					deferKeys = append(deferKeys, k)
				}
			}
		default:
			directSignal[i] = b.goStatementSignalKey(stmt, shadowed)
		}
	}

	// Lower top-level statements in an isolated Go sync scope so goroutine-local
	// declarations cannot overwrite outer bindings, and disable channel signal
	// recounting while lowering statements already counted above.
	savedGoSync := map[string]goSyncBinding(nil)
	if b.goSyncScope != nil {
		savedGoSync = make(map[string]goSyncBinding, len(b.goSyncScope))
		for k, v := range b.goSyncScope {
			savedGoSync[k] = v
		}
		savedChanSig := b.goChanSignals
		b.goChanSignals = nil
		defer func() {
			b.goSyncScope = savedGoSync
			b.goChanSignals = savedChanSig
		}()
	}
	type segment struct {
		events []event
		keys   []string
	}
	var segments []segment
	var cur []event
	keysAfter := func(idx int) []string {
		keys := slices.Clone(deferKeys)
		for j := idx + 1; j < len(directSignal); j++ {
			if directSignal[j] != "" && !slices.Contains(keys, directSignal[j]) {
				keys = append(keys, directSignal[j])
			}
		}
		return keys
	}
	hasAnyChecks := false
	for i, stmt := range stmts {
		ev := sub(stmt)
		if hasAnyCheckEvent(ev) {
			hasAnyChecks = true
		}
		cur = append(cur, ev...)
		if directSignal[i] != "" && hasAnyCheckEvent(cur) {
			segments = append(segments, segment{events: cur, keys: keysAfter(i - 1)})
			cur = nil
		}
	}
	if len(cur) > 0 && hasAnyCheckEvent(cur) {
		segments = append(segments, segment{events: cur, keys: slices.Clone(deferKeys)})
	}
	if !hasAnyChecks || len(segments) == 0 {
		return nil, false
	}
	out := make([]event, 0, len(segments))
	for _, seg := range segments {
		out = append(out, event{
			op:         "region",
			expr:       "detached",
			variant:    "goroutine",
			at:         b.span(n),
			body:       seg.events,
			settleKeys: seg.keys,
		})
	}
	return out, true
}
