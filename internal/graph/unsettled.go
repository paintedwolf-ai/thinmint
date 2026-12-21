package graph

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

type goSyncBinding struct {
	kind       string // "waitgroup" or "chan"
	id         int
	declID     uintptr // AST node ID of declaring identifier for sync use audit
	added      bool    // for waitgroup: wg.Add(k>0) observed before goroutine launch
	addUnknown bool    // for waitgroup: non-literal or unsupported wg.Add argument
}

type goSyncUseInfo struct {
	kind    string // "waitgroup" or "chan"
	signals int
	unknown bool
}

const goSyncAuditNodeLimit = 4096

// goAuditSyncUses performs one bounded lexical pass over a Go test body to
// verify that each channel and WaitGroup binding appears only in the closed set
// of supported uses (declaration, direct send/close/receive for channels;
// declaration and direct Add/Done/Wait calls for WaitGroups). Any other
// reference (aliasing, &wg, call argument, composite element, etc.) or budget
// exhaustion marks that binding explicitly unknown.
func (b *builder) goAuditSyncUses(body *node) (map[uintptr]*goSyncUseInfo, bool) {
	if body == nil {
		return nil, false
	}
	infos := map[uintptr]*goSyncUseInfo{}
	visited := 0
	exceeded := false

	cloneScope := func(in map[string]uintptr) map[string]uintptr {
		out := make(map[string]uintptr, len(in))
		for k, v := range in {
			out[k] = v
		}
		return out
	}

	var walk func(n *node, scope map[string]uintptr, closeShadowed bool)
	walk = func(n *node, scope map[string]uintptr, closeShadowed bool) {
		if n == nil || exceeded {
			return
		}
		visited++
		if visited > goSyncAuditNodeLimit {
			exceeded = true
			return
		}
		switch kind(n) {
		case "block":
			inner := cloneScope(scope)
			for _, c := range children(n) {
				walk(c, inner, closeShadowed)
			}
			return
		case "func_literal":
			inner := cloneScope(scope)
			innerClose := closeShadowed
			for _, p := range b.params(n) {
				delete(inner, p)
				if p == "close" {
					innerClose = true
				}
			}
			walk(field(n, "body"), inner, innerClose)
			return
		case "var_spec":
			syncKind := b.goQualifiedSyncKind(field(n, "type"))
			valList := field(n, "value")
			if syncKind == "" && valList != nil && valList.NamedChildCount() == 1 {
				syncKind = b.goExprSyncKind(valList.NamedChild(0))
			}
			if valList != nil {
				walk(valList, scope, closeShadowed)
			}
			for _, c := range children(n) {
				if kind(c) != "identifier" {
					continue
				}
				name := b.text(c)
				if name == "close" {
					closeShadowed = true
				}
				if syncKind == "chan" || syncKind == "waitgroup" {
					id := c.Id()
					infos[id] = &goSyncUseInfo{kind: syncKind}
					scope[name] = id
				} else {
					delete(scope, name)
				}
			}
			return
		case "short_var_declaration":
			lhs := children(field(n, "left"))
			rhs := children(field(n, "right"))
			for _, r := range rhs {
				walk(r, scope, closeShadowed)
			}
			for i, l := range lhs {
				if kind(l) != "identifier" {
					continue
				}
				name := b.text(l)
				if name == "close" {
					closeShadowed = true
				}
				if i < len(rhs) {
					if sk := b.goExprSyncKind(rhs[i]); sk == "chan" || sk == "waitgroup" {
						id := l.Id()
						infos[id] = &goSyncUseInfo{kind: sk}
						scope[name] = id
						continue
					}
				}
				delete(scope, name)
			}
			return
		case "assignment_statement":
			lhs := children(field(n, "left"))
			rhs := children(field(n, "right"))
			for _, r := range rhs {
				walk(r, scope, closeShadowed)
			}
			for _, l := range lhs {
				if kind(l) == "identifier" {
					name := b.text(l)
					if id, ok := scope[name]; ok {
						infos[id].unknown = true
						delete(scope, name)
					}
				} else {
					walk(l, scope, closeShadowed)
				}
			}
			return
		case "send_statement":
			ch := field(n, "channel")
			if kind(ch) == "identifier" {
				if id, ok := scope[b.text(ch)]; ok && infos[id].kind == "chan" {
					infos[id].signals++
				} else if ok {
					infos[id].unknown = true
				}
			} else {
				walk(ch, scope, closeShadowed)
			}
			walk(field(n, "value"), scope, closeShadowed)
			return
		case "unary_expression":
			if goIsReceiveExpr(b.source, n) {
				operand := field(n, "operand")
				if operand == nil && n.NamedChildCount() == 1 {
					operand = n.NamedChild(0)
				}
				if kind(operand) == "identifier" {
					if id, ok := scope[b.text(operand)]; ok {
						if infos[id].kind != "chan" {
							infos[id].unknown = true
						}
						return
					}
				}
				walk(operand, scope, closeShadowed)
				return
			}
		case "call_expression":
			fn := field(n, "function")
			argsNode := field(n, "arguments")
			args := children(argsNode)
			if kind(fn) == "identifier" && b.text(fn) == "close" && !closeShadowed && len(args) == 1 && kind(args[0]) == "identifier" {
				if id, ok := scope[b.text(args[0])]; ok && infos[id].kind == "chan" {
					infos[id].signals++
					return
				}
			}
			if kind(fn) == "selector_expression" {
				op := field(fn, "operand")
				sel := b.text(field(fn, "field"))
				if kind(op) == "identifier" && (sel == "Add" || sel == "Done" || sel == "Wait") {
					if id, ok := scope[b.text(op)]; ok && infos[id].kind == "waitgroup" {
						walk(argsNode, scope, closeShadowed)
						return
					}
				}
			}
		case "selector_expression":
			// Only walk the operand; the field name is not a variable reference.
			walk(field(n, "operand"), scope, closeShadowed)
			return
		case "identifier":
			if id, ok := scope[b.text(n)]; ok {
				// Any identifier reference reaching here is outside the closed set
				// of supported uses (e.g., aliasing, &wg, call argument, composite).
				infos[id].unknown = true
			}
			return
		}
		for _, c := range children(n) {
			walk(c, scope, closeShadowed)
		}
	}

	walk(body, map[string]uintptr{}, false)
	if exceeded {
		for _, info := range infos {
			info.unknown = true
		}
	}
	return infos, exceeded
}

// indexWebPromises records only stable direct top-level async function
// declarations (const arrow/function expressions or top-level async function
// declarations that are never reassigned or redeclared in the file) and
// top-level bindings that shadow Promise or fetch. Nested declarations are
// never treated as file-wide.
func (b *builder) indexWebPromises(root *node) {
	b.webAsyncFuncs = map[string]bool{}
	b.webShadowedGlobals = map[string]bool{}
	seen := map[string]int{}
	unstable := map[string]bool{}
	markShadow := func(name string) {
		if name == "Promise" || name == "fetch" {
			b.webShadowedGlobals[name] = true
		}
	}
	recordDecl := func(name string, asyncStable bool) {
		if name == "" {
			return
		}
		markShadow(name)
		seen[name]++
		if seen[name] > 1 || !asyncStable {
			unstable[name] = true
			return
		}
		b.webAsyncFuncs[name] = true
	}
	inspectDecl := func(n *node) {
		switch kind(n) {
		case "function_declaration":
			name := b.text(field(n, "name"))
			recordDecl(name, isAsyncNode(b.source, n))
		case "class_declaration":
			recordDecl(b.text(field(n, "name")), false)
		case "lexical_declaration", "variable_declaration":
			isConst := false
			if kind(n) == "lexical_declaration" {
				if kw := field(n, "kind"); kw != nil {
					isConst = b.text(kw) == "const"
				} else if n.ChildCount() > 0 {
					isConst = b.text(n.Child(0)) == "const"
				}
			}
			for _, c := range children(n) {
				if kind(c) != "variable_declarator" {
					continue
				}
				nameNode := field(c, "name")
				if kind(nameNode) != "identifier" {
					continue
				}
				name := b.text(nameNode)
				val := field(c, "value")
				asyncExpr := (kind(val) == "arrow_function" || kind(val) == "function_expression") && isAsyncNode(b.source, val)
				recordDecl(name, isConst && asyncExpr)
			}
		case "import_statement":
			traverse(n, func(c *node) bool {
				switch kind(c) {
				case "import_specifier":
					if alias := field(c, "alias"); alias != nil {
						recordDecl(b.text(alias), false)
					} else {
						recordDecl(b.text(field(c, "name")), false)
					}
				case "namespace_import", "import_clause":
					for _, id := range children(c) {
						if kind(id) == "identifier" {
							recordDecl(b.text(id), false)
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
	if len(b.webAsyncFuncs) > 0 {
		traverse(root, func(n *node) bool {
			switch kind(n) {
			case "assignment_expression", "augmented_assignment_expression":
				if left := field(n, "left"); kind(left) == "identifier" {
					unstable[b.text(left)] = true
				}
			}
			return true
		})
	}
	for name := range unstable {
		delete(b.webAsyncFuncs, name)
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

func (b *builder) goNewSyncBinding(syncKind string, declID uintptr) goSyncBinding {
	b.goSyncNextID++
	return goSyncBinding{kind: syncKind, id: b.goSyncNextID, declID: declID}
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
				b.goSyncScope[name] = b.goNewSyncBinding(syncKind, c.Id())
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
					b.goSyncScope[name] = b.goNewSyncBinding(sk, l.Id())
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
					b.goSyncScope[name] = b.goNewSyncBinding(sk, l.Id())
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
	name := b.text(op)
	bind, ok := b.goSyncScope[name]
	if !ok || bind.kind != "waitgroup" {
		return
	}
	args := children(field(n, "arguments"))
	if len(args) == 1 && kind(args[0]) == "int_literal" {
		if v, err := strconv.Atoi(strings.ReplaceAll(b.text(args[0]), "_", "")); err == nil {
			if v > 0 {
				bind.added = true
				b.goSyncScope[name] = bind
			}
			return
		}
	}
	bind.addUnknown = true
	b.goSyncScope[name] = bind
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
		info := b.goSyncInfo[bind.declID]
		if info == nil || info.unknown {
			return nil
		}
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
		info := b.goSyncInfo[bind.declID]
		if info == nil || info.unknown || info.signals != 1 {
			return nil
		}
		return []string{fmt.Sprintf("chan:%d", bind.id)}
	}
	return nil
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

// goStatementSignal returns the proven completion signal key (if any) and
// whether the signal references an uncertain/aliased channel binding.
func (b *builder) goStatementSignal(stmt *node, shadowed map[string]bool) (string, bool) {
	if stmt == nil {
		return "", false
	}
	if kind(stmt) == "expression_statement" && stmt.NamedChildCount() == 1 {
		stmt = stmt.NamedChild(0)
	}
	checkChan := func(name string) (string, bool) {
		if shadowed[name] {
			return "", false
		}
		bind, ok := b.goSyncScope[name]
		if !ok || bind.kind != "chan" {
			return "", false
		}
		info := b.goSyncInfo[bind.declID]
		if info == nil || info.unknown {
			return "", true
		}
		return fmt.Sprintf("chan:%d", bind.id), false
	}
	switch kind(stmt) {
	case "send_statement":
		ch := field(stmt, "channel")
		if kind(ch) == "identifier" {
			return checkChan(b.text(ch))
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
					if bind, ok := b.goSyncScope[name]; ok && bind.kind == "waitgroup" {
						info := b.goSyncInfo[bind.declID]
						if info == nil || info.unknown || bind.addUnknown {
							return "", true
						}
						if bind.added {
							return fmt.Sprintf("waitgroup:%d", bind.id), false
						}
					}
				}
			}
		case "identifier":
			if b.text(fn) == "close" && !shadowed["close"] && len(args) == 1 && kind(args[0]) == "identifier" {
				return checkChan(b.text(args[0]))
			}
		}
	}
	return "", false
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
	stmts := children(body)
	if len(stmts) == 1 && kind(stmts[0]) == "statement_list" {
		stmts = children(stmts[0])
	}

	shadowed := map[string]bool{}
	for _, p := range b.params(fn) {
		shadowed[p] = true
	}

	var deferKeys []string
	deferUnknown := b.goSyncAuditExceeded
	directSignal := make([]string, len(stmts))
	directUnknown := make([]bool, len(stmts))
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
				k, unk := b.goStatementSignal(stmt.NamedChild(0), shadowed)
				if unk {
					deferUnknown = true
				}
				if k != "" && !slices.Contains(deferKeys, k) {
					deferKeys = append(deferKeys, k)
				}
			}
		default:
			directSignal[i], directUnknown[i] = b.goStatementSignal(stmt, shadowed)
		}
	}

	// Lower top-level statements in an isolated Go sync scope so goroutine-local
	// declarations cannot overwrite outer bindings.
	savedGoSync := map[string]goSyncBinding(nil)
	if b.goSyncScope != nil {
		savedGoSync = make(map[string]goSyncBinding, len(b.goSyncScope))
		for k, v := range b.goSyncScope {
			savedGoSync[k] = v
		}
		defer func() {
			b.goSyncScope = savedGoSync
		}()
	}
	type segment struct {
		events  []event
		keys    []string
		unknown bool
	}
	var segments []segment
	var cur []event
	keysAfter := func(idx int) ([]string, bool) {
		keys := slices.Clone(deferKeys)
		unk := deferUnknown
		for j := idx + 1; j < len(directSignal); j++ {
			if directUnknown[j] {
				unk = true
			}
			if directSignal[j] != "" && !slices.Contains(keys, directSignal[j]) {
				keys = append(keys, directSignal[j])
			}
		}
		return keys, unk
	}
	hasAnyChecks := false
	for i, stmt := range stmts {
		ev := sub(stmt)
		if hasAnyCheckEvent(ev) {
			hasAnyChecks = true
		}
		cur = append(cur, ev...)
		if (directSignal[i] != "" || directUnknown[i]) && hasAnyCheckEvent(cur) {
			keys, unk := keysAfter(i - 1)
			segments = append(segments, segment{events: cur, keys: keys, unknown: unk})
			cur = nil
		}
	}
	if len(cur) > 0 && hasAnyCheckEvent(cur) {
		segments = append(segments, segment{events: cur, keys: slices.Clone(deferKeys), unknown: deferUnknown})
	}
	if !hasAnyChecks || len(segments) == 0 {
		return nil, false
	}
	out := make([]event, 0, len(segments))
	for _, seg := range segments {
		out = append(out, event{
			op:             "region",
			expr:           "detached",
			variant:        "goroutine",
			at:             b.span(n),
			body:           seg.events,
			settleKeys:     seg.keys,
			settledUnknown: seg.unknown,
		})
	}
	return out, true
}
