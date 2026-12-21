// Package settlement isolates language-specific asynchronous settlement
// tracking (web promise recognition, Go sync binding and closed-set use
// auditing, and Go goroutine completion ordering) from the general graph
// builder.
package settlement

import (
	"maps"
	"slices"

	sitter "github.com/tree-sitter/go-tree-sitter"
)

// ThenCallback identifies a callback argument and its body node on an
// unreturned/unawaited promise .then/.catch/.finally call.
type ThenCallback struct {
	Arg  *sitter.Node
	Body *sitter.Node
}

// WebPromiseTracker owns file-level stable async declarations and per-test
// lexical promise bindings used to distinguish proven promise chains from
// synchronous custom thenables.
type WebPromiseTracker struct {
	data            []byte
	asyncFuncs      map[string]bool
	shadowedGlobals map[string]bool
	vars            map[string]bool
	reassigned      map[string]bool
}

// WebPromiseScope captures lexical promise bindings across a unit or block.
type WebPromiseScope struct {
	Active     bool
	vars       map[string]bool
	reassigned map[string]bool
}

// NewWebPromiseTracker records only stable direct top-level async function
// declarations (const arrow/function expressions or top-level async function
// declarations that are never reassigned or redeclared in the file) and
// top-level bindings that shadow Promise or fetch. Nested declarations are
// never treated as file-wide.
func NewWebPromiseTracker(data []byte, root *sitter.Node) *WebPromiseTracker {
	t := &WebPromiseTracker{
		data:            data,
		asyncFuncs:      map[string]bool{},
		shadowedGlobals: map[string]bool{},
	}
	seen := map[string]int{}
	unstable := map[string]bool{}
	markShadow := func(name string) {
		if name == "Promise" || name == "fetch" {
			t.shadowedGlobals[name] = true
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
		t.asyncFuncs[name] = true
	}
	inspectDecl := func(n *sitter.Node) {
		switch kind(n) {
		case "function_declaration":
			name := nodeText(data, field(n, "name"))
			recordDecl(name, isAsyncNode(data, n))
		case "class_declaration":
			recordDecl(nodeText(data, field(n, "name")), false)
		case "lexical_declaration", "variable_declaration":
			isConst := false
			if kind(n) == "lexical_declaration" {
				if kw := field(n, "kind"); kw != nil {
					isConst = nodeText(data, kw) == "const"
				} else if n.ChildCount() > 0 {
					isConst = nodeText(data, n.Child(0)) == "const"
				}
			}
			for _, c := range NamedChildren(n) {
				if kind(c) != "variable_declarator" {
					continue
				}
				nameNode := field(c, "name")
				if kind(nameNode) != "identifier" {
					continue
				}
				name := nodeText(data, nameNode)
				val := field(c, "value")
				asyncExpr := (kind(val) == "arrow_function" || kind(val) == "function_expression") && isAsyncNode(data, val)
				recordDecl(name, isConst && asyncExpr)
			}
		case "import_statement":
			traverse(n, func(c *sitter.Node) bool {
				switch kind(c) {
				case "import_specifier":
					if alias := field(c, "alias"); alias != nil {
						recordDecl(nodeText(data, alias), false)
					} else {
						recordDecl(nodeText(data, field(c, "name")), false)
					}
				case "namespace_import", "import_clause":
					for _, id := range NamedChildren(c) {
						if kind(id) == "identifier" {
							recordDecl(nodeText(data, id), false)
						}
					}
				}
				return true
			})
		}
	}
	for _, stmt := range NamedChildren(root) {
		if kind(stmt) == "export_statement" {
			if decl := field(stmt, "declaration"); decl != nil {
				inspectDecl(decl)
			}
			continue
		}
		inspectDecl(stmt)
	}
	if len(t.asyncFuncs) > 0 {
		traverse(root, func(n *sitter.Node) bool {
			switch kind(n) {
			case "assignment_expression", "augmented_assignment_expression":
				if left := field(n, "left"); kind(left) == "identifier" {
					unstable[nodeText(data, left)] = true
				}
			}
			return true
		})
	}
	for name := range unstable {
		delete(t.asyncFuncs, name)
	}
	return t
}

func (t *WebPromiseTracker) Active() bool {
	return t != nil && t.vars != nil
}

func (t *WebPromiseTracker) EnterUnit(test bool) WebPromiseScope {
	prev := WebPromiseScope{vars: t.vars, reassigned: t.reassigned}
	if test {
		t.vars = map[string]bool{}
		t.reassigned = map[string]bool{}
	} else {
		t.vars = nil
		t.reassigned = nil
	}
	return prev
}

func (t *WebPromiseTracker) LeaveUnit(prev WebPromiseScope) {
	t.vars = prev.vars
	t.reassigned = prev.reassigned
}

func (t *WebPromiseTracker) EnterBlock() WebPromiseScope {
	if t.vars == nil {
		return WebPromiseScope{}
	}
	prev := WebPromiseScope{
		Active:     true,
		vars:       maps.Clone(t.vars),
		reassigned: t.reassigned,
	}
	t.reassigned = map[string]bool{}
	return prev
}

func (t *WebPromiseTracker) LeaveBlock(prev WebPromiseScope) {
	innerReassigned := t.reassigned
	t.vars = prev.vars
	t.reassigned = prev.reassigned
	for name := range innerReassigned {
		delete(t.vars, name)
		if t.reassigned != nil {
			t.reassigned[name] = true
		}
	}
}

func (t *WebPromiseTracker) globalShadowed(unitParams []string, shadow map[string]bool, name string) bool {
	return t.shadowedGlobals[name] || shadow[name] || slices.Contains(unitParams, name)
}

func (t *WebPromiseTracker) TrackDecl(unitParams []string, shadow map[string]bool, n *sitter.Node) {
	switch kind(n) {
	case "variable_declarator":
		nameNode := field(n, "name")
		if kind(nameNode) != "identifier" {
			return
		}
		name := nodeText(t.data, nameNode)
		if t.IsProvenPromise(unitParams, shadow, field(n, "value")) {
			t.vars[name] = true
		} else {
			delete(t.vars, name)
		}
	case "assignment_expression":
		left := field(n, "left")
		if kind(left) != "identifier" {
			return
		}
		name := nodeText(t.data, left)
		if t.reassigned != nil {
			t.reassigned[name] = true
		}
		if t.IsProvenPromise(unitParams, shadow, field(n, "right")) {
			t.vars[name] = true
		} else {
			delete(t.vars, name)
		}
	}
}

func (t *WebPromiseTracker) IsProvenPromise(unitParams []string, shadow map[string]bool, expr *sitter.Node) bool {
	for kind(expr) == "parenthesized_expression" && expr.NamedChildCount() == 1 {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return false
	}
	switch kind(expr) {
	case "new_expression":
		ctor := field(expr, "constructor")
		return kind(ctor) == "identifier" && nodeText(t.data, ctor) == "Promise" && !t.globalShadowed(unitParams, shadow, "Promise")
	case "call_expression":
		fn := field(expr, "function")
		switch kind(fn) {
		case "identifier":
			name := nodeText(t.data, fn)
			if name == "fetch" && !t.globalShadowed(unitParams, shadow, "fetch") {
				return true
			}
			return t.asyncFuncs[name] && !shadow[name] && !slices.Contains(unitParams, name)
		case "member_expression":
			obj := field(fn, "object")
			prop := nodeText(t.data, field(fn, "property"))
			if kind(obj) == "identifier" && nodeText(t.data, obj) == "Promise" && !t.globalShadowed(unitParams, shadow, "Promise") {
				switch prop {
				case "resolve", "reject", "all", "race", "allSettled", "any":
					return true
				}
			}
			if prop == "then" || prop == "catch" || prop == "finally" {
				return t.IsProvenPromise(unitParams, shadow, obj)
			}
		}
	case "identifier":
		return t.vars[nodeText(t.data, expr)]
	}
	return false
}

// UnsettledThenCallbacks returns the callback argument/body pairs for a
// statement-level .then/.catch/.finally call on a proven promise receiver.
func (t *WebPromiseTracker) UnsettledThenCallbacks(isTest bool, unitParams []string, shadow map[string]bool, n *sitter.Node) []ThenCallback {
	if !isTest || len(unitParams) > 0 {
		return nil
	}
	fn := field(n, "function")
	if kind(fn) != "member_expression" {
		return nil
	}
	prop := nodeText(t.data, field(fn, "property"))
	if prop != "then" && prop != "catch" && prop != "finally" {
		return nil
	}
	if !t.IsProvenPromise(unitParams, shadow, field(fn, "object")) {
		return nil
	}
	p := n.Parent()
	for kind(p) == "parenthesized_expression" {
		p = p.Parent()
	}
	if kind(p) != "expression_statement" {
		return nil
	}
	var out []ThenCallback
	for _, arg := range NamedChildren(field(n, "arguments")) {
		if kind(arg) == "arrow_function" || kind(arg) == "function_expression" || kind(arg) == "function" {
			if body := field(arg, "body"); body != nil {
				out = append(out, ThenCallback{Arg: arg, Body: body})
			}
		}
	}
	return out
}

func isAsyncNode(data []byte, n *sitter.Node) bool {
	if n == nil {
		return false
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		if !c.IsNamed() && nodeText(data, c) == "async" {
			return true
		}
	}
	return false
}
