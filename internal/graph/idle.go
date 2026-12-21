package graph

import (
	"slices"
	"strings"
)

// usedLocalNames collects identifier names that are called, passed, returned,
// or assigned to a non-blank target inside a test body. A nested function or
// closure whose name is absent from this set is never invoked or escaped.
func (b *builder) usedLocalNames(body *node) map[string]bool {
	used := map[string]bool{}
	if body == nil {
		return used
	}
	var walk func(n *node, skipDecl *node)
	walk = func(n *node, skipDecl *node) {
		if n == nil || n == skipDecl {
			return
		}
		switch kind(n) {
		case "function_definition", "function_declaration":
			// Do not count the function's own name or self-recursive calls inside its own body.
			return
		case "short_var_declaration", "assignment_statement", "assignment", "variable_declarator":
			// Blank discard `_ = check` in Go does not use `check`.
			l := field(n, "left")
			if l == nil {
				l = field(n, "name")
			}
			r := field(n, "right")
			if r == nil {
				r = field(n, "value")
			}
			if l != nil && strings.TrimSpace(b.text(l)) == "_" {
				return
			}
			// If RHS is a closure literal bound to a local name, skip walking its body.
			if r != nil && isClosureLiteral(r) {
				return
			}
		}
		if kind(n) == "identifier" || kind(n) == "simple_identifier" {
			used[b.text(n)] = true
		}
		for _, c := range children(n) {
			walk(c, skipDecl)
		}
	}
	for _, stmt := range children(body) {
		walk(stmt, nil)
	}
	return used
}

func isClosureLiteral(n *node) bool {
	if n == nil {
		return false
	}
	if kind(n) == "expression_list" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	switch kind(n) {
	case "func_literal", "arrow_function", "function_expression", "lambda", "lambda_literal", "closure_expression":
		return true
	}
	return false
}

func closureBody(n *node) *node {
	if n == nil {
		return nil
	}
	if kind(n) == "expression_list" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	return field(n, "body")
}

// collectIdleChecks lowers check events inside an uninvoked local function or
// closure inside a typed "uninvoked" region so they stay in the graph without
// running on any successful path or polluting the enclosing test's variables.
func (b *builder) collectIdleChecks(u *unit, body *node, depth int) []event {
	if body == nil || depth > 32 {
		return nil
	}
	raw := b.block(u, body, depth+1)
	var harvest func([]event) []event
	harvest = func(evs []event) []event {
		var kept []event
		for _, ev := range evs {
			switch ev.op {
			case "check":
				if ev.name != "inert" {
					kept = append(kept, ev)
				}
			case "branch":
				bBody := harvest(ev.body)
				bOther := harvest(ev.other)
				if len(bBody) > 0 || len(bOther) > 0 {
					kept = append(kept, event{op: "branch", at: ev.at, body: bBody, other: bOther})
				}
			default:
				if len(ev.body) > 0 {
					kept = append(kept, harvest(ev.body)...)
				}
				if ev.op != "eval" && len(ev.other) > 0 {
					kept = append(kept, harvest(ev.other)...)
				}
			}
		}
		return kept
	}
	out := harvest(raw)
	if len(out) == 0 {
		return nil
	}
	return []event{{op: "region", expr: "uninvoked", at: b.span(body), body: out}}
}

// markPostCallIdle wraps checks that appear after a call inside a narrow
// expected-failure block (e.g. `with pytest.raises(ValueError): call(); assert ...`)
// in an uninvoked region, since raising skips them and returning fails the block.
func markPostCallIdle(evs []event) []event {
	seenCall := false
	for i := range evs {
		switch evs[i].op {
		case "eval", "bind":
			seenCall = true
		case "check":
			if seenCall && evs[i].name != "inert" {
				chk := evs[i]
				evs[i] = event{op: "region", expr: "uninvoked", at: chk.at, body: []event{chk}}
			}
		}
	}
	return evs
}

func pythonRaisesNarrowType(s source, mgr *node) bool {
	if kind(mgr) != "call" {
		return false
	}
	fn := strings.TrimSpace(s.text(field(mgr, "function")))
	if i := strings.LastIndexByte(fn, '.'); i >= 0 {
		fn = fn[i+1:]
	}
	switch fn {
	case "raises", "assertRaises", "assertRaisesRegex", "assert_raises", "assert_raises_regex":
	default:
		return false
	}
	args := children(field(mgr, "arguments"))
	if len(args) == 0 {
		return false
	}
	first := args[0]
	if kind(first) == "keyword_argument" {
		return false
	}
	typ := strings.TrimSpace(s.text(first))
	if typ == "" {
		return false
	}
	if slices.Contains([]string{"AssertionError", "Exception", "BaseException"}, typ) {
		return false
	}
	return kind(first) == "identifier" || kind(first) == "attribute"
}
