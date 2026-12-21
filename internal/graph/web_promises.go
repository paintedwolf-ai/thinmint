package graph

import (
	"maps"
	"slices"
)

// webPromiseTracker owns file-level stable async declarations and per-test
// lexical promise bindings used to distinguish proven promise chains from
// synchronous custom thenables.
type webPromiseTracker struct {
	src             source
	asyncFuncs      map[string]bool
	shadowedGlobals map[string]bool
	vars            map[string]bool
	reassigned      map[string]bool
}

type webPromiseScope struct {
	active     bool
	vars       map[string]bool
	reassigned map[string]bool
}

// newWebPromiseTracker records only stable direct top-level async function
// declarations (const arrow/function expressions or top-level async function
// declarations that are never reassigned or redeclared in the file) and
// top-level bindings that shadow Promise or fetch. Nested declarations are
// never treated as file-wide.
func newWebPromiseTracker(s source, root *node) *webPromiseTracker {
	t := &webPromiseTracker{
		src:             s,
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
	inspectDecl := func(n *node) {
		switch kind(n) {
		case "function_declaration":
			name := s.text(field(n, "name"))
			recordDecl(name, isAsyncNode(s, n))
		case "class_declaration":
			recordDecl(s.text(field(n, "name")), false)
		case "lexical_declaration", "variable_declaration":
			isConst := false
			if kind(n) == "lexical_declaration" {
				if kw := field(n, "kind"); kw != nil {
					isConst = s.text(kw) == "const"
				} else if n.ChildCount() > 0 {
					isConst = s.text(n.Child(0)) == "const"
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
				name := s.text(nameNode)
				val := field(c, "value")
				asyncExpr := (kind(val) == "arrow_function" || kind(val) == "function_expression") && isAsyncNode(s, val)
				recordDecl(name, isConst && asyncExpr)
			}
		case "import_statement":
			traverse(n, func(c *node) bool {
				switch kind(c) {
				case "import_specifier":
					if alias := field(c, "alias"); alias != nil {
						recordDecl(s.text(alias), false)
					} else {
						recordDecl(s.text(field(c, "name")), false)
					}
				case "namespace_import", "import_clause":
					for _, id := range children(c) {
						if kind(id) == "identifier" {
							recordDecl(s.text(id), false)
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
	if len(t.asyncFuncs) > 0 {
		traverse(root, func(n *node) bool {
			switch kind(n) {
			case "assignment_expression", "augmented_assignment_expression":
				if left := field(n, "left"); kind(left) == "identifier" {
					unstable[s.text(left)] = true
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

func (t *webPromiseTracker) active() bool {
	return t != nil && t.vars != nil
}

func (t *webPromiseTracker) enterUnit(test bool) webPromiseScope {
	prev := webPromiseScope{vars: t.vars, reassigned: t.reassigned}
	if test {
		t.vars = map[string]bool{}
		t.reassigned = map[string]bool{}
	} else {
		t.vars = nil
		t.reassigned = nil
	}
	return prev
}

func (t *webPromiseTracker) leaveUnit(prev webPromiseScope) {
	t.vars = prev.vars
	t.reassigned = prev.reassigned
}

func (t *webPromiseTracker) enterBlock() webPromiseScope {
	if t.vars == nil {
		return webPromiseScope{}
	}
	prev := webPromiseScope{
		active:     true,
		vars:       maps.Clone(t.vars),
		reassigned: t.reassigned,
	}
	t.reassigned = map[string]bool{}
	return prev
}

func (t *webPromiseTracker) leaveBlock(prev webPromiseScope) {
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

func (t *webPromiseTracker) globalShadowed(u *unit, shadow map[string]bool, name string) bool {
	return t.shadowedGlobals[name] || shadow[name] || slices.Contains(u.params, name)
}

func (t *webPromiseTracker) trackDecl(u *unit, shadow map[string]bool, n *node) {
	switch kind(n) {
	case "variable_declarator":
		nameNode := field(n, "name")
		if kind(nameNode) != "identifier" {
			return
		}
		name := t.src.text(nameNode)
		if t.isProvenPromise(u, shadow, field(n, "value")) {
			t.vars[name] = true
		} else {
			delete(t.vars, name)
		}
	case "assignment_expression":
		left := field(n, "left")
		if kind(left) != "identifier" {
			return
		}
		name := t.src.text(left)
		if t.reassigned != nil {
			t.reassigned[name] = true
		}
		if t.isProvenPromise(u, shadow, field(n, "right")) {
			t.vars[name] = true
		} else {
			delete(t.vars, name)
		}
	}
}

func (t *webPromiseTracker) isProvenPromise(u *unit, shadow map[string]bool, expr *node) bool {
	for kind(expr) == "parenthesized_expression" && expr.NamedChildCount() == 1 {
		expr = expr.NamedChild(0)
	}
	if expr == nil {
		return false
	}
	switch kind(expr) {
	case "new_expression":
		ctor := field(expr, "constructor")
		return kind(ctor) == "identifier" && t.src.text(ctor) == "Promise" && !t.globalShadowed(u, shadow, "Promise")
	case "call_expression":
		fn := field(expr, "function")
		switch kind(fn) {
		case "identifier":
			name := t.src.text(fn)
			if name == "fetch" && !t.globalShadowed(u, shadow, "fetch") {
				return true
			}
			return t.asyncFuncs[name] && !shadow[name] && !slices.Contains(u.params, name)
		case "member_expression":
			obj := field(fn, "object")
			prop := t.src.text(field(fn, "property"))
			if kind(obj) == "identifier" && t.src.text(obj) == "Promise" && !t.globalShadowed(u, shadow, "Promise") {
				switch prop {
				case "resolve", "reject", "all", "race", "allSettled", "any":
					return true
				}
			}
			if prop == "then" || prop == "catch" || prop == "finally" {
				return t.isProvenPromise(u, shadow, obj)
			}
		}
	case "identifier":
		return t.vars[t.src.text(expr)]
	}
	return false
}

func (t *webPromiseTracker) unsettledThen(u *unit, shadow map[string]bool, n *node, sub func(*node) []event) ([]event, bool) {
	if !u.test || len(u.params) > 0 {
		return nil, false
	}
	fn := field(n, "function")
	if kind(fn) != "member_expression" {
		return nil, false
	}
	prop := t.src.text(field(fn, "property"))
	if prop != "then" && prop != "catch" && prop != "finally" {
		return nil, false
	}
	if !t.isProvenPromise(u, shadow, field(fn, "object")) {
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
						at:      t.src.span(arg),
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
