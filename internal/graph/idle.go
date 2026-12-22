package graph

import (
	"slices"
	"strings"
)

// usedLocalNames collects identifier names that are called, passed, returned,
// or assigned to a non-blank target inside a test body, including transitive
// references from invoked local functions or closures. A nested function or
// closure whose name is absent from this set is never invoked or escaped.
func (b *builder) usedLocalNames(body *node) map[string]bool {
	used := map[string]bool{}
	if body == nil {
		return used
	}
	edges := map[string][]string{}
	declared := declaredNames(b, body)
	var walk func(n *node, owner string)
	walk = func(n *node, owner string) {
		if n == nil {
			return
		}
		switch kind(n) {
		case "decorated_definition":
			// The decorator receives the function and may keep or call it.
			used[b.text(field(field(n, "definition"), "name"))] = true
		case "function_definition", "function_declaration", "generator_function_declaration", "local_function_statement":
			// Eager default parameter values (e.g. Python `def f(x=verify()):`)
			// evaluate at definition time in the enclosing scope.
			if params := field(n, "parameters"); params != nil {
				for _, p := range children(params) {
					if kind(p) == "default_parameter" || kind(p) == "typed_default_parameter" {
						walk(field(p, "value"), owner)
					}
				}
			}
			// Record references from this local function's body under its own
			// name so they count only if this function is transitively used.
			if fnName := strings.TrimSpace(b.text(field(n, "name"))); fnName != "" {
				walk(functionBody(n), fnName)
			}
			return
		case "short_var_declaration", "assignment_statement", "assignment", "variable_declarator":
			// Blank discard `_ = check` of a bare identifier does not invoke `check`,
			// whereas `_ = verify()` evaluates the call.
			l := firstNode(field(n, "left"), field(n, "name"))
			r := firstNode(field(n, "right"), field(n, "value"))
			if l != nil && strings.TrimSpace(b.text(l)) == "_" {
				if isBareIdentExpr(r) {
					return
				}
				walk(r, owner)
				return
			}
			// If RHS is a closure literal bound to a local name, attribute its
			// body references to that binding rather than the enclosing scope.
			if r != nil && isClosureLiteral(r) {
				lhsName := strings.TrimSpace(b.text(l))
				if !isBareIdentExpr(l) || storesOutside(n, lhsName, declared) {
					// A field or an outer variable outlives the test body.
					walk(closureBody(r), owner)
					used[lhsName] = true
					return
				}
				walk(closureBody(r), lhsName)
				return
			}
		}
		if namesLocal(b, n) {
			name := b.text(n)
			if owner == "" {
				used[name] = true
			} else if name != owner {
				edges[owner] = append(edges[owner], name)
			}
		}
		for _, c := range children(n) {
			walk(c, owner)
		}
	}
	for _, stmt := range children(body) {
		walk(stmt, "")
	}
	followReferences(used, edges)
	return used
}

// followReferences adds to used every name that a used name refers to.
func followReferences(used map[string]bool, edges map[string][]string) {
	queue := make([]string, 0, len(used))
	for name := range used {
		queue = append(queue, name)
	}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, ref := range edges[cur] {
			if !used[ref] {
				used[ref] = true
				queue = append(queue, ref)
			}
		}
	}
}

// namesLocal reports whether n can refer to a local function. PHP calls a
// named function through a name node or a string.
func namesLocal(b *builder, n *node) bool {
	switch kind(n) {
	case "identifier", "simple_identifier", "shorthand_property_identifier":
		return true
	case "name", "string_content":
		return b.lang == "php"
	}
	return false
}

// declaredNames collects the names that body declares itself.
func declaredNames(b *builder, body *node) map[string]bool {
	declared := map[string]bool{}
	traverse(body, func(n *node) bool {
		switch kind(n) {
		case "short_var_declaration", "variable_declarator", "var_spec":
			(captureInvalidator{b}).collectDeclNames(n, declared)
		}
		return true
	})
	return declared
}

// storesOutside reports whether an assignment writes a variable that the test
// body did not declare. Python assignments declare their own target.
func storesOutside(n *node, name string, declared map[string]bool) bool {
	return kind(n) == "assignment_statement" && !declared[name]
}

// functionBody returns the body of a named function on surfaces with and
// without a body field.
func functionBody(n *node) *node {
	if body := field(n, "body"); body != nil {
		return body
	}
	for _, c := range children(n) {
		if kind(c) == "function_body" {
			return c
		}
	}
	return nil
}

func isBareIdentExpr(n *node) bool {
	if n == nil {
		return false
	}
	if kind(n) == "expression_list" && n.NamedChildCount() == 1 {
		n = n.NamedChild(0)
	}
	return kind(n) == "identifier" || kind(n) == "simple_identifier"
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
	prevUninvoked := b.inUninvoked
	b.inUninvoked = true
	raw := b.block(u, body, depth+1)
	b.inUninvoked = prevUninvoked
	var harvest func([]event) []event
	harvest = func(evs []event) []event {
		var kept []event
		for _, ev := range evs {
			switch ev.op {
			case "check":
				if ev.name != "inert" {
					kept = append(kept, ev)
				}
			case "if":
				bBody := harvest(ev.body)
				bOther := harvest(ev.other)
				if len(bBody) > 0 || len(bOther) > 0 {
					cp := ev
					cp.body = bBody
					cp.other = bOther
					kept = append(kept, cp)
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

// detachStaticChecks takes checks that a compiler or type checker evaluates
// off the runtime paths where reachability would misjudge them: in code that
// never runs, or in a test whose checks are all static. Other static checks
// keep their place, because they still say what their branch verifies.
func detachStaticChecks(events []event) []event {
	static, runtime := false, false
	eachEvent(events, func(e event) {
		if e.op == "check" && e.name != "inert" {
			static, runtime = static || e.static, runtime || !e.static
		}
	})
	if !static {
		return events
	}
	var detached []event
	kept := takeStaticChecks(events, !runtime, &detached)
	return append(detached, kept...)
}

func takeStaticChecks(events []event, unreachable bool, detached *[]event) []event {
	var kept []event
	for _, e := range events {
		if e.op == "check" && e.static && unreachable {
			e.op = "static_check"
			if !slices.ContainsFunc(*detached, func(d event) bool { return d.at == e.at }) {
				*detached = append(*detached, e)
			}
			continue
		}
		skipped := unreachable || e.op == "region" && e.expr == "uninvoked"
		e.body = takeStaticChecks(e.body, skipped, detached)
		e.other = takeStaticChecks(e.other, skipped, detached)
		e.cleanup = takeStaticChecks(e.cleanup, skipped, detached)
		kept = append(kept, e)
		unreachable = unreachable || alwaysExits(e)
	}
	return kept
}

// alwaysExits reports whether no path continues past e in its own block.
func alwaysExits(e event) bool {
	if e.op == "if" {
		return slices.ContainsFunc(e.body, alwaysExits) && slices.ContainsFunc(e.other, alwaysExits)
	}
	return strings.Contains(" return throw skip fail break continue ", " "+e.op+" ")
}
