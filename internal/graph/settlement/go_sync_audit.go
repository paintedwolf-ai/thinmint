package settlement

import (
	"maps"
	"strconv"
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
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

// AuditNodeLimit bounds the single lexical closed-set use audit pass per Go test body.
const AuditNodeLimit = 4096

// GoSyncTracker owns lexical Go channel and sync.WaitGroup bindings plus the
// bounded closed-set use audit for the active Go test body.
type GoSyncTracker struct {
	data          []byte
	packages      map[string]string
	params        func(*sitter.Node) []string
	scope         map[string]goSyncBinding
	reassigned    map[string]bool
	info          map[uintptr]*goSyncUseInfo
	auditExceeded bool
	nextID        int
}

// GoSyncUnitScope captures Go sync state across a unit boundary.
type GoSyncUnitScope struct {
	scope         map[string]goSyncBinding
	reassigned    map[string]bool
	info          map[uintptr]*goSyncUseInfo
	auditExceeded bool
}

// GoSyncBlockScope captures Go sync bindings across a nested block.
type GoSyncBlockScope struct {
	Active     bool
	scope      map[string]goSyncBinding
	reassigned map[string]bool
}

func NewGoSyncTracker(data []byte, packages map[string]string, params func(*sitter.Node) []string) *GoSyncTracker {
	return &GoSyncTracker{data: data, packages: packages, params: params}
}

func (t *GoSyncTracker) Active() bool {
	return t != nil && t.scope != nil
}

func (t *GoSyncTracker) EnterUnit(body *sitter.Node) GoSyncUnitScope {
	prev := GoSyncUnitScope{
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

func (t *GoSyncTracker) LeaveUnit(prev GoSyncUnitScope) {
	t.scope = prev.scope
	t.reassigned = prev.reassigned
	t.info = prev.info
	t.auditExceeded = prev.auditExceeded
}

func (t *GoSyncTracker) EnterBlock() GoSyncBlockScope {
	if t.scope == nil {
		return GoSyncBlockScope{}
	}
	prev := GoSyncBlockScope{
		Active:     true,
		scope:      maps.Clone(t.scope),
		reassigned: t.reassigned,
	}
	t.reassigned = map[string]bool{}
	return prev
}

func (t *GoSyncTracker) LeaveBlock(prev GoSyncBlockScope) {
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
func (t *GoSyncTracker) auditUses(body *sitter.Node) (map[uintptr]*goSyncUseInfo, bool) {
	if body == nil {
		return nil, false
	}
	infos := map[uintptr]*goSyncUseInfo{}
	visited := 0
	exceeded := false

	var walk func(n *sitter.Node, scope map[string]uintptr, closeShadowed bool)
	walk = func(n *sitter.Node, scope map[string]uintptr, closeShadowed bool) {
		if n == nil || exceeded {
			return
		}
		visited++
		if visited > AuditNodeLimit {
			exceeded = true
			return
		}
		switch kind(n) {
		case "block":
			inner := maps.Clone(scope)
			for _, c := range NamedChildren(n) {
				walk(c, inner, closeShadowed)
			}
			return
		case "func_literal":
			inner := maps.Clone(scope)
			innerClose := closeShadowed
			for _, p := range t.params(n) {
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
			for _, c := range NamedChildren(n) {
				if kind(c) != "identifier" {
					continue
				}
				name := nodeText(t.data, c)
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
			lhs := NamedChildren(field(n, "left"))
			rhs := NamedChildren(field(n, "right"))
			for _, r := range rhs {
				walk(r, scope, closeShadowed)
			}
			for i, l := range lhs {
				if kind(l) != "identifier" {
					continue
				}
				name := nodeText(t.data, l)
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
			lhs := NamedChildren(field(n, "left"))
			rhs := NamedChildren(field(n, "right"))
			for _, r := range rhs {
				walk(r, scope, closeShadowed)
			}
			for _, l := range lhs {
				if kind(l) == "identifier" {
					name := nodeText(t.data, l)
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
				if id, ok := scope[nodeText(t.data, ch)]; ok && infos[id].kind == "chan" {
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
			if IsGoReceiveExpr(t.data, n) {
				operand := field(n, "operand")
				if operand == nil && n.NamedChildCount() == 1 {
					operand = n.NamedChild(0)
				}
				if kind(operand) == "identifier" {
					if id, ok := scope[nodeText(t.data, operand)]; ok {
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
			args := NamedChildren(argsNode)
			if kind(fn) == "identifier" && nodeText(t.data, fn) == "close" && !closeShadowed && len(args) == 1 && kind(args[0]) == "identifier" {
				if id, ok := scope[nodeText(t.data, args[0])]; ok && infos[id].kind == "chan" {
					infos[id].signals++
					return
				}
			}
			if kind(fn) == "selector_expression" {
				op := field(fn, "operand")
				sel := nodeText(t.data, field(fn, "field"))
				if kind(op) == "identifier" && (sel == "Add" || sel == "Done" || sel == "Wait") {
					if id, ok := scope[nodeText(t.data, op)]; ok && infos[id].kind == "waitgroup" {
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
			if id, ok := scope[nodeText(t.data, n)]; ok {
				// Any identifier reference reaching here is outside the closed set
				// of supported uses (e.g., aliasing, &wg, call argument, composite).
				infos[id].unknown = true
			}
			return
		}
		for _, c := range NamedChildren(n) {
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

// IsGoReceiveExpr reports whether n is a parsed Go unary channel receive (`<-ch`).
func IsGoReceiveExpr(data []byte, n *sitter.Node) bool {
	if kind(n) != "unary_expression" {
		return false
	}
	if op := field(n, "operator"); op != nil {
		return nodeText(data, op) == "<-"
	}
	return n.ChildCount() == 2 && !n.Child(0).IsNamed() && nodeText(data, n.Child(0)) == "<-"
}

func (t *GoSyncTracker) qualifiedKind(typeNode *sitter.Node) string {
	for kind(typeNode) == "pointer_type" && typeNode.NamedChildCount() == 1 {
		typeNode = typeNode.NamedChild(0)
	}
	if kind(typeNode) == "channel_type" {
		return "chan"
	}
	if kind(typeNode) != "qualified_type" {
		return ""
	}
	pkg := nodeText(t.data, field(typeNode, "package"))
	name := nodeText(t.data, field(typeNode, "name"))
	if t.packages[pkg] == "sync" && name == "WaitGroup" {
		return "waitgroup"
	}
	return ""
}

func (t *GoSyncTracker) exprKind(expr *sitter.Node) string {
	for kind(expr) == "parenthesized_expression" && expr.NamedChildCount() == 1 {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return ""
	}
	switch kind(expr) {
	case "unary_expression":
		if op := field(expr, "operator"); op != nil && nodeText(t.data, op) == "&" {
			return t.exprKind(field(expr, "operand"))
		}
	case "composite_literal":
		return t.qualifiedKind(field(expr, "type"))
	case "call_expression":
		fn := field(expr, "function")
		args := NamedChildren(field(expr, "arguments"))
		if kind(fn) == "identifier" {
			switch nodeText(t.data, fn) {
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

func (t *GoSyncTracker) newBinding(syncKind string, declID uintptr) goSyncBinding {
	t.nextID++
	return goSyncBinding{kind: syncKind, id: t.nextID, declID: declID}
}

func (t *GoSyncTracker) TrackDecl(n *sitter.Node) {
	switch kind(n) {
	case "var_spec":
		syncKind := t.qualifiedKind(field(n, "type"))
		valList := field(n, "value")
		if syncKind == "" && valList != nil && valList.NamedChildCount() == 1 {
			syncKind = t.exprKind(valList.NamedChild(0))
		}
		for _, c := range NamedChildren(n) {
			if kind(c) != "identifier" {
				continue
			}
			name := nodeText(t.data, c)
			if syncKind != "" {
				t.scope[name] = t.newBinding(syncKind, c.Id())
			} else {
				delete(t.scope, name)
			}
		}
	case "short_var_declaration":
		lhs := NamedChildren(field(n, "left"))
		rhs := NamedChildren(field(n, "right"))
		for i, l := range lhs {
			if kind(l) != "identifier" {
				continue
			}
			name := nodeText(t.data, l)
			if i < len(rhs) {
				if sk := t.exprKind(rhs[i]); sk != "" {
					t.scope[name] = t.newBinding(sk, l.Id())
					continue
				}
			}
			delete(t.scope, name)
		}
	case "assignment_statement":
		lhs := NamedChildren(field(n, "left"))
		rhs := NamedChildren(field(n, "right"))
		for i, l := range lhs {
			if kind(l) != "identifier" {
				continue
			}
			name := nodeText(t.data, l)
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

func (t *GoSyncTracker) TrackWaitGroupAdd(n *sitter.Node) {
	fn := field(n, "function")
	if kind(fn) != "selector_expression" {
		return
	}
	op := field(fn, "operand")
	if kind(op) != "identifier" || nodeText(t.data, field(fn, "field")) != "Add" {
		return
	}
	name := nodeText(t.data, op)
	bind, ok := t.scope[name]
	if !ok || bind.kind != "waitgroup" {
		return
	}
	args := NamedChildren(field(n, "arguments"))
	if len(args) == 1 && kind(args[0]) == "int_literal" {
		if v, err := strconv.Atoi(strings.ReplaceAll(nodeText(t.data, args[0]), "_", "")); err == nil {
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

func nodeText(data []byte, n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Utf8Text(data)
}

func field(n *sitter.Node, k string) *sitter.Node {
	if n == nil {
		return nil
	}
	return n.ChildByFieldName(k)
}

func kind(n *sitter.Node) string {
	if n == nil {
		return ""
	}
	return n.Kind()
}

// NamedChildren returns the named non-comment children of n, matching
// tree-sitter comment node kinds filtered by the graph builder.
func NamedChildren(n *sitter.Node) []*sitter.Node {
	var out []*sitter.Node
	if n != nil {
		for i := uint(0); i < n.NamedChildCount(); i++ {
			c := n.NamedChild(i)
			switch kind(c) {
			case "comment", "line_comment", "block_comment":
				continue
			}
			out = append(out, c)
		}
	}
	return out
}

func traverse(n *sitter.Node, visit func(*sitter.Node) bool) {
	if n == nil || !visit(n) {
		return
	}
	c := n.NamedChildCount()
	for i := uint(0); i < c; i++ {
		traverse(n.NamedChild(i), visit)
	}
}
