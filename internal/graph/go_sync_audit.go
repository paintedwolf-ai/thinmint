package graph

import (
	"maps"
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

// goSyncTracker owns lexical Go channel and sync.WaitGroup bindings plus the
// bounded closed-set use audit for the active Go test body.
type goSyncTracker struct {
	src           source
	packages      map[string]string
	scope         map[string]goSyncBinding
	reassigned    map[string]bool
	info          map[uintptr]*goSyncUseInfo
	auditExceeded bool
	nextID        int
}

type goSyncUnitScope struct {
	scope         map[string]goSyncBinding
	reassigned    map[string]bool
	info          map[uintptr]*goSyncUseInfo
	auditExceeded bool
}

type goSyncBlockScope struct {
	active     bool
	scope      map[string]goSyncBinding
	reassigned map[string]bool
}

func newGoSyncTracker(s source, packages map[string]string) *goSyncTracker {
	return &goSyncTracker{src: s, packages: packages}
}

func (t *goSyncTracker) active() bool {
	return t != nil && t.scope != nil
}

func (t *goSyncTracker) enterUnit(body *node) goSyncUnitScope {
	prev := goSyncUnitScope{
		scope:         t.scope,
		reassigned:    t.reassigned,
		info:          t.info,
		auditExceeded: t.auditExceeded,
	}
	if body != nil {
		t.scope = map[string]goSyncBinding{}
		t.reassigned = map[string]bool{}
		t.info, t.auditExceeded = t.auditUses(body)
	} else {
		t.scope = nil
		t.reassigned = nil
		t.info = nil
		t.auditExceeded = false
	}
	return prev
}

func (t *goSyncTracker) leaveUnit(prev goSyncUnitScope) {
	t.scope = prev.scope
	t.reassigned = prev.reassigned
	t.info = prev.info
	t.auditExceeded = prev.auditExceeded
}

func (t *goSyncTracker) enterBlock() goSyncBlockScope {
	if t.scope == nil {
		return goSyncBlockScope{}
	}
	prev := goSyncBlockScope{
		active:     true,
		scope:      maps.Clone(t.scope),
		reassigned: t.reassigned,
	}
	t.reassigned = map[string]bool{}
	return prev
}

func (t *goSyncTracker) leaveBlock(prev goSyncBlockScope) {
	innerReassigned := t.reassigned
	t.scope = prev.scope
	t.reassigned = prev.reassigned
	for name := range innerReassigned {
		delete(t.scope, name)
		if t.reassigned != nil {
			t.reassigned[name] = true
		}
	}
}

// auditUses performs one bounded lexical pass over a Go test body to verify
// that each channel and WaitGroup binding appears only in the closed set of
// supported uses (declaration, direct send/close/receive for channels;
// declaration and direct Add/Done/Wait calls for WaitGroups). Any other
// reference (aliasing, &wg, call argument, composite element, etc.) or budget
// exhaustion marks that binding explicitly unknown.
func (t *goSyncTracker) auditUses(body *node) (map[uintptr]*goSyncUseInfo, bool) {
	if body == nil {
		return nil, false
	}
	infos := map[uintptr]*goSyncUseInfo{}
	visited := 0
	exceeded := false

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
			inner := maps.Clone(scope)
			for _, c := range children(n) {
				walk(c, inner, closeShadowed)
			}
			return
		case "func_literal":
			inner := maps.Clone(scope)
			innerClose := closeShadowed
			for _, p := range t.src.params(n) {
				delete(inner, p)
				if p == "close" {
					innerClose = true
				}
			}
			walk(field(n, "body"), inner, innerClose)
			return
		case "var_spec":
			syncKind := t.qualifiedKind(field(n, "type"))
			valList := field(n, "value")
			if syncKind == "" && valList != nil && valList.NamedChildCount() == 1 {
				syncKind = t.exprKind(valList.NamedChild(0))
			}
			if valList != nil {
				walk(valList, scope, closeShadowed)
			}
			for _, c := range children(n) {
				if kind(c) != "identifier" {
					continue
				}
				name := t.src.text(c)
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
				name := t.src.text(l)
				if name == "close" {
					closeShadowed = true
				}
				if i < len(rhs) {
					if sk := t.exprKind(rhs[i]); sk == "chan" || sk == "waitgroup" {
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
					name := t.src.text(l)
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
				if id, ok := scope[t.src.text(ch)]; ok && infos[id].kind == "chan" {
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
			if goIsReceiveExpr(t.src, n) {
				operand := field(n, "operand")
				if operand == nil && n.NamedChildCount() == 1 {
					operand = n.NamedChild(0)
				}
				if kind(operand) == "identifier" {
					if id, ok := scope[t.src.text(operand)]; ok {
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
			if kind(fn) == "identifier" && t.src.text(fn) == "close" && !closeShadowed && len(args) == 1 && kind(args[0]) == "identifier" {
				if id, ok := scope[t.src.text(args[0])]; ok && infos[id].kind == "chan" {
					infos[id].signals++
					return
				}
			}
			if kind(fn) == "selector_expression" {
				op := field(fn, "operand")
				sel := t.src.text(field(fn, "field"))
				if kind(op) == "identifier" && (sel == "Add" || sel == "Done" || sel == "Wait") {
					if id, ok := scope[t.src.text(op)]; ok && infos[id].kind == "waitgroup" {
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
			if id, ok := scope[t.src.text(n)]; ok {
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

func goIsReceiveExpr(s source, n *node) bool {
	if kind(n) != "unary_expression" {
		return false
	}
	if op := field(n, "operator"); op != nil {
		return s.text(op) == "<-"
	}
	return n.ChildCount() == 2 && !n.Child(0).IsNamed() && s.text(n.Child(0)) == "<-"
}

func (t *goSyncTracker) qualifiedKind(typeNode *node) string {
	for kind(typeNode) == "pointer_type" && typeNode.NamedChildCount() == 1 {
		typeNode = typeNode.NamedChild(0)
	}
	if kind(typeNode) == "channel_type" {
		return "chan"
	}
	if kind(typeNode) != "qualified_type" {
		return ""
	}
	pkg := t.src.text(field(typeNode, "package"))
	name := t.src.text(field(typeNode, "name"))
	if t.packages[pkg] == "sync" && name == "WaitGroup" {
		return "waitgroup"
	}
	return ""
}

func (t *goSyncTracker) exprKind(expr *node) string {
	for kind(expr) == "parenthesized_expression" && expr.NamedChildCount() == 1 {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return ""
	}
	switch kind(expr) {
	case "unary_expression":
		if op := field(expr, "operator"); op != nil && t.src.text(op) == "&" {
			return t.exprKind(field(expr, "operand"))
		}
	case "composite_literal":
		return t.qualifiedKind(field(expr, "type"))
	case "call_expression":
		fn := field(expr, "function")
		args := children(field(expr, "arguments"))
		if kind(fn) == "identifier" {
			switch t.src.text(fn) {
			case "make":
				if len(args) >= 1 && kind(args[0]) == "channel_type" {
					return "chan"
				}
			case "new":
				if len(args) == 1 {
					return t.qualifiedKind(args[0])
				}
			}
		}
	}
	return ""
}

func (t *goSyncTracker) newBinding(syncKind string, declID uintptr) goSyncBinding {
	t.nextID++
	return goSyncBinding{kind: syncKind, id: t.nextID, declID: declID}
}

func (t *goSyncTracker) trackDecl(n *node) {
	switch kind(n) {
	case "var_spec":
		syncKind := t.qualifiedKind(field(n, "type"))
		valList := field(n, "value")
		if syncKind == "" && valList != nil && valList.NamedChildCount() == 1 {
			syncKind = t.exprKind(valList.NamedChild(0))
		}
		for _, c := range children(n) {
			if kind(c) != "identifier" {
				continue
			}
			name := t.src.text(c)
			if syncKind != "" {
				t.scope[name] = t.newBinding(syncKind, c.Id())
			} else {
				delete(t.scope, name)
			}
		}
	case "short_var_declaration":
		lhs := children(field(n, "left"))
		rhs := children(field(n, "right"))
		for i, l := range lhs {
			if kind(l) != "identifier" {
				continue
			}
			name := t.src.text(l)
			if i < len(rhs) {
				if sk := t.exprKind(rhs[i]); sk != "" {
					t.scope[name] = t.newBinding(sk, l.Id())
					continue
				}
			}
			delete(t.scope, name)
		}
	case "assignment_statement":
		lhs := children(field(n, "left"))
		rhs := children(field(n, "right"))
		for i, l := range lhs {
			if kind(l) != "identifier" {
				continue
			}
			name := t.src.text(l)
			if t.reassigned != nil {
				t.reassigned[name] = true
			}
			if i < len(rhs) {
				if sk := t.exprKind(rhs[i]); sk != "" {
					t.scope[name] = t.newBinding(sk, l.Id())
					continue
				}
			}
			delete(t.scope, name)
		}
	}
}

func (t *goSyncTracker) trackWaitGroupAdd(n *node) {
	fn := field(n, "function")
	if kind(fn) != "selector_expression" {
		return
	}
	op := field(fn, "operand")
	if kind(op) != "identifier" || t.src.text(field(fn, "field")) != "Add" {
		return
	}
	name := t.src.text(op)
	bind, ok := t.scope[name]
	if !ok || bind.kind != "waitgroup" {
		return
	}
	args := children(field(n, "arguments"))
	if len(args) == 1 && kind(args[0]) == "int_literal" {
		if v, err := strconv.Atoi(strings.ReplaceAll(t.src.text(args[0]), "_", "")); err == nil {
			if v > 0 {
				bind.added = true
				t.scope[name] = bind
			}
			return
		}
	}
	bind.addUnknown = true
	t.scope[name] = bind
}
