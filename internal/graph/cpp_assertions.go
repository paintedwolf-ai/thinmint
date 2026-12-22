package graph

import (
	"slices"

	fw "github.com/paintedwolf-ai/thinmint/internal/graph/frameworks"
)

func (b *builder) cppSectionCall(stmt *node) (string, *node, bool) {
	if b.cppImports == nil {
		return "", nil, false
	}
	call, body, ok := cppBlockRegistration(stmt)
	if !ok {
		return "", nil, false
	}
	fn := field(call, "function")
	if kind(fn) != "identifier" {
		return "", nil, false
	}
	macro := b.text(fn)
	if b.shadow[macro] {
		return "", nil, false
	}
	_, e, bound := b.cppImports.resolveName(macro)
	if !bound || e.Registration != "suite" {
		return "", nil, false
	}
	title := macro
	if args := children(field(call, "arguments")); len(args) > 0 {
		if t := trim(b.text(args[0])); t != "" {
			title = t
		}
	}
	return title, body, true
}

// cppMacroBody lowers the block that follows a macro invocation. A macro that
// stores the block in a function makes its return leave only the block, so a
// macro without a table entry leaves the exit unknown.
func (b *builder) cppMacroBody(u *unit, call, body *node, depth int) []event {
	events := b.block(u, body, depth+1)
	exits := false
	eachEvent(events, func(e event) { exits = exits || e.op == "return" })
	if !exits {
		return events
	}
	out := []event{{op: "region", expr: "helper", at: b.span(body), body: events}}
	macro := b.text(field(call, "function"))
	if b.cppImports != nil && !b.shadow[macro] {
		if _, _, bound := b.cppImports.resolveName(macro); bound {
			return out
		}
	}
	return append([]event{{op: "unknown", name: "macro expansion", at: b.span(call)}}, out...)
}

// cppUnwrapStream unwraps a left-associative << chain such as
// EXPECT_EQ(a, b) << "message" to its leftmost call_expression.
func cppUnwrapStream(s source, n *node) *node {
	cur := n
	for kind(cur) == "binary_expression" && s.text(field(cur, "operator")) == "<<" {
		cur = field(cur, "left")
	}
	if kind(cur) == "call_expression" {
		return cur
	}
	return nil
}

// cppLowerBlock lowers a C++ compound_statement, folding sibling SECTION /
// SUBCASE / BDD blocks into mutually exclusive paths through the enclosing test.
func (b *builder) cppLowerBlock(u *unit, n *node, depth int) ([]event, bool) {
	if kind(n) != "compound_statement" {
		return nil, false
	}
	type item struct {
		node    *node
		isSec   bool
		secName string
		secBody *node
		secAt   Span
	}
	stmts := children(n)
	items := make([]item, 0, len(stmts))
	macros := map[uintptr]*node{}
	secCount := 0
	for i := 0; i < len(stmts); i++ {
		c := stmts[i]
		if title, body, ok := b.cppSectionCall(c); ok {
			items = append(items, item{
				node:    c,
				isSec:   true,
				secName: title,
				secBody: body,
				secAt:   b.span(c),
			})
			secCount++
			if i+1 < len(stmts) && stmts[i+1].Id() == body.Id() {
				i++
			}
			continue
		}
		if call, body, ok := cppBlockRegistration(c); ok {
			macros[body.Id()] = call
		}
		items = append(items, item{node: c})
	}

	lowerStmt := func(c *node) []event {
		if call := macros[c.Id()]; call != nil {
			return b.cppMacroBody(u, call, c, depth)
		}
		if kind(c) == "expression_statement" && c.NamedChildCount() == 1 {
			if inner := c.NamedChild(0); kind(inner) == "binary_expression" && b.text(field(inner, "operator")) == "<<" {
				if call := cppUnwrapStream(b.source, inner); call != nil {
					var evs []event
					if b.cppLowerCall(u, call, func(x event) {
						if x.at.Path == "" {
							x.at = b.span(c)
						}
						evs = append(evs, x)
					}) {
						return evs
					}
				}
			}
		}
		return b.block(u, c, depth+1)
	}

	if secCount <= 1 {
		var events []event
		for _, it := range items {
			if b.count > 20000 {
				break
			}
			if it.isSec {
				events = append(events, b.block(u, it.secBody, depth+1)...)
			} else {
				events = append(events, lowerStmt(it.node)...)
			}
		}
		return events, true
	}

	// Multiple sibling sections: collect leading setup before the first section,
	// trailing statements after the last section, and emit one mutually
	// exclusive branch per section so each SECTION is its own path.
	firstSec, lastSec := -1, -1
	for i, it := range items {
		if it.isSec {
			if firstSec < 0 {
				firstSec = i
			}
			lastSec = i
		}
	}

	var events []event
	for i := 0; i < firstSec; i++ {
		if b.count > 20000 {
			break
		}
		events = append(events, lowerStmt(items[i].node)...)
	}

	var branches []struct {
		name   string
		at     Span
		events []event
	}
	for i := firstSec; i <= lastSec; i++ {
		if !items[i].isSec {
			continue
		}
		var br []event
		for j := firstSec; j <= lastSec; j++ {
			if b.count > 20000 {
				break
			}
			if j == i {
				br = append(br, b.block(u, items[j].secBody, depth+1)...)
			} else if !items[j].isSec {
				br = append(br, lowerStmt(items[j].node)...)
			}
		}
		branches = append(branches, struct {
			name   string
			at     Span
			events []event
		}{name: items[i].secName, at: items[i].secAt, events: br})
	}

	if len(branches) > 0 {
		// Fold right-to-left into nested if/else so N sections yield N paths.
		chain := branches[len(branches)-1].events
		for i := len(branches) - 2; i >= 0; i-- {
			br := branches[i]
			chain = []event{{
				op:    "if",
				at:    br.at,
				args:  []term{{kind: "section", raw: br.name, at: br.at}},
				body:  br.events,
				other: chain,
			}}
		}
		events = append(events, chain...)
	}

	for i := lastSec + 1; i < len(items); i++ {
		if b.count > 20000 {
			break
		}
		events = append(events, lowerStmt(items[i].node)...)
	}
	return events, true
}

// cppCallChainRoot walks a fluent call chain such as
// EXPECT_CALL(mock, Foo(1)).Times(1).WillOnce(Return(3)) to the root call.
func cppCallChainRoot(n *node) (*node, []*node) {
	var chain []*node
	cur := n
	for kind(cur) == "call_expression" {
		chain = append(chain, cur)
		fn := field(cur, "function")
		if kind(fn) != "field_expression" {
			break
		}
		cur = field(fn, "argument")
	}
	slices.Reverse(chain)
	return chain[0], chain
}

func (b *builder) cppLowerCall(u *unit, n *node, add func(event)) bool {
	if b.cppImports == nil || kind(n) != "call_expression" {
		return false
	}

	// Check for chained EXPECT_CALL(...) / ON_CALL(...) calls.
	if kind(field(n, "function")) == "field_expression" {
		root, chain := cppCallChainRoot(n)
		if root != n {
			rfn := field(root, "function")
			if kind(rfn) == "identifier" {
				name := b.text(rfn)
				if !b.shadow[name] {
					if _, entry, ok := b.cppImports.resolveName(name); ok && (entry.Effect == fw.Interaction || entry.Effect == fw.None) {
						if entry.Effect == fw.None {
							return true
						}
						var allArgs []*node
						for _, step := range chain {
							allArgs = append(allArgs, children(field(step, "arguments"))...)
						}
						add(event{
							op:   "check",
							name: "interaction",
							at:   b.span(n),
							expr: b.text(n),
							args: b.terms(allArgs, 0),
						})
						return true
					}
				}
			}
		}
		return false
	}

	fn := field(n, "function")
	if kind(fn) != "identifier" {
		return false
	}
	name := b.text(fn)
	if b.shadow[name] {
		return false
	}
	_, entry, ok := b.cppImports.resolveName(name)
	if !ok {
		return false
	}
	args := children(field(n, "arguments"))

	switch entry.Effect {
	case fw.Check:
		if entry.Variant == "matcher" {
			return b.cppLowerMatcherCheck(entry, n, args, add)
		}
		check := b.apply(entry, args)
		check.fatal = entry.Fatal
		check.at = b.span(n)
		check.expr = b.text(n)
		add(check)
		return true
	case fw.Interaction:
		add(event{
			op:   "check",
			name: "interaction",
			at:   b.span(n),
			expr: b.text(n),
			args: b.terms(args, 0),
		})
		return true
	case fw.Failure:
		if entry.Fatal {
			add(event{op: "fail", at: b.span(n)})
		} else {
			add(event{op: "nonfatal", at: b.span(n)})
		}
		return true
	case fw.Skip:
		u.skipped = true
		add(event{op: "skip", at: b.span(n)})
		return true
	case fw.Output, fw.None:
		return true
	}
	return false
}

func (b *builder) cppLowerMatcherCheck(entry fw.Entry, n *node, args []*node, add func(event)) bool {
	if len(args) != 2 {
		add(event{op: "check", name: "condition", fatal: entry.Fatal, at: b.span(n), expr: b.text(n), args: b.terms(args, 0)})
		return true
	}
	actual, matcher := args[0], args[1]
	neg := false
	cur := matcher
	var leafEntry fw.Entry
	var leafArgs []*node
	resolved := false

	for depth := 0; depth < 8 && kind(cur) == "call_expression"; depth++ {
		mName := b.text(field(cur, "function"))
		_, me, ok := b.cppImports.resolveMatcher(mName)
		if !ok {
			break
		}
		mArgs := children(field(cur, "arguments"))
		if me.Negate && me.Kind == "condition" && len(mArgs) == 1 && kind(mArgs[0]) == "call_expression" {
			neg = !neg
			cur = mArgs[0]
			continue
		}
		leafEntry = me
		leafArgs = mArgs
		resolved = true
		break
	}

	if !resolved {
		add(event{op: "check", name: "condition", fatal: entry.Fatal, at: b.span(n), expr: b.text(n), args: b.terms([]*node{actual, matcher}, 0)})
		return true
	}

	check := b.apply(leafEntry, append([]*node{actual}, leafArgs...))
	if neg {
		javaNegateCheck(&check)
	}
	check.fatal = entry.Fatal
	check.at = b.span(n)
	check.expr = b.text(n)
	add(check)
	return true
}
