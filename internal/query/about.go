package query

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
)

var validAboutScopes = []string{"check", "checks", "result", "effect", "declaration"}

type declUniversal struct {
	span    Span
	op      string
	negated bool
	field   string
	owner   string
}

var checkClosureFields = map[string]bool{
	"checks": true,
}

// compileCompleteness validates that declaration-wide universal or negated-
// existential quantifiers (direct or nested through named predicates) are not
// paired with a narrower `about` scope or an omitted `about`, and emits the
// compiler-owned `require_complete` guard when `about` is declared.
func compileCompleteness(b *binder, aboutNode *syntax, r Rule, sel *expression, typ string) *expression {
	reg := b.c.reg
	hasTestRoot := false
	for _, rt := range b.root {
		if rt == "Test" {
			hasTestRoot = true
			break
		}
	}
	if hasTestRoot && reg.Fields["Test"]["unknowns"] == "[]Unknown" {
		slotTypes := make([]string, 8)
		if sel.slot >= 0 && sel.slot < len(slotTypes) {
			slotTypes[sel.slot] = typ
		}
		universals := findDeclarationUniversals(b.c, b.root, slotTypes, sel.args[1], false, map[string]bool{})
		for _, u := range universals {
			needsDecl := !checkClosureFields[u.field]
			ok := u.owner == "test" && (r.About == "declaration" || (!needsDecl && r.About == "checks"))
			if !ok {
				desc := u.op
				if u.negated {
					desc = "negated " + u.op
				}
				if b.root["test"] == "Test" && u.owner == "test" {
					want := "about: declaration"
					if !needsDecl {
						want = "about: checks or about: declaration"
					}
					if r.About != "" {
						panic(issue{u.span, "declaration-wide " + desc + " over Test." + u.field + " cannot be guarded by about: " + r.About + "; use " + want + " or a local collection"})
					}
					panic(issue{u.span, "declaration-wide " + desc + " over Test." + u.field + " requires " + want})
				}
				owner := u.owner
				if owner == "" {
					owner = "Test"
				}
				want := "complete: [declaration, " + owner + "]"
				if !needsDecl {
					want = "complete: [checks, " + owner + "] or " + want
				}
				panic(issue{u.span, "declaration-wide " + desc + " over Test." + u.field + " (" + owner + ") requires " + want})
			}
		}
	}
	if r.About == "" {
		return nil
	}
	return buildAboutGuard(b, aboutNode, r, sel, typ)
}

func findDeclarationUniversals(c *compiler, rootTypes map[string]string, slotTypes []string, e *expression, neg bool, seen map[string]bool) []declUniversal {
	if e == nil {
		return nil
	}
	var out []declUniversal
	switch e.op {
	case "all":
		var checksGuarded, declGuarded map[string]bool
		if !neg {
			for _, a := range e.args {
				if a == nil || a.completeOwner == "" {
					continue
				}
				switch a.completeScope {
				case "checks":
					if checksGuarded == nil {
						checksGuarded = map[string]bool{}
					}
					checksGuarded[a.completeOwner] = true
				case "declaration":
					if declGuarded == nil {
						declGuarded = map[string]bool{}
					}
					declGuarded[a.completeOwner] = true
				}
			}
		}
		for _, a := range e.args {
			for _, u := range findDeclarationUniversals(c, rootTypes, slotTypes, a, neg, seen) {
				if declGuarded[u.owner] || (checksGuarded[u.owner] && checkClosureFields[u.field]) {
					continue
				}
				out = append(out, u)
			}
		}
	case "any":
		for _, a := range e.args {
			out = append(out, findDeclarationUniversals(c, rootTypes, slotTypes, a, neg, seen)...)
		}
	case "not":
		if len(e.args) > 0 {
			out = append(out, findDeclarationUniversals(c, rootTypes, slotTypes, e.args[0], !neg, seen)...)
		}
	case "compare":
		for _, a := range e.args {
			if a != nil && a.op == "count" {
				out = append(out, findDeclarationUniversals(c, rootTypes, slotTypes, a, false, seen)...)
			}
		}
	case "every", "none", "exists", "count":
		if len(e.args) < 2 {
			return nil
		}
		from := e.args[0]
		rootType := refRootType(rootTypes, slotTypes, from)
		if rootType == "Test" && len(from.fields) >= 1 && from.fields[0] != "unknowns" {
			isUniv := e.op == "count" || ((e.op == "every" || e.op == "none") && !neg) || (e.op == "exists" && neg)
			if isUniv {
				owner := refOwnerKey(&expression{op: "ref", name: from.name, slot: from.slot})
				out = append(out, declUniversal{span: e.span, op: e.op, negated: neg, field: from.fields[0], owner: owner})
			}
		}
		// Recurse into quantifier body with item binding type.
		nextSlots := append([]string(nil), slotTypes...)
		if e.slot >= 0 && e.slot < len(nextSlots) {
			nextSlots[e.slot] = refItemType(c.reg, rootType, from.fields)
		}
		bodyNeg := neg
		if e.op == "none" {
			bodyNeg = !neg
		} else if e.op == "count" {
			bodyNeg = false
		}
		out = append(out, findDeclarationUniversals(c, rootTypes, nextSlots, e.args[1], bodyNeg, seen)...)
	case "call":
		predBody := c.plan.predicates[e.name]
		if predBody == nil || seen[e.name] {
			return nil
		}
		seen[e.name] = true
		sig := c.signatures[e.name]
		childSlots := make([]string, 8)
		for i, t := range sig {
			if i < len(childSlots) {
				childSlots[i] = t
			}
		}
		sub := findDeclarationUniversals(c, nil, childSlots, predBody, neg, seen)
		delete(seen, e.name)
		// Remap each child parameter slot owner (e.g. "#0") back to the caller's
		// actual argument owner key so caller-side guards bind to the right Test
		// and distinct calls never collide on "#0".
		for _, u := range sub {
			u.span = e.span
			if idx, ok := slotIndexFromKey(u.owner); ok && idx < len(e.args) {
				u.owner = refOwnerKey(e.args[idx])
			} else {
				u.owner = ""
			}
			out = append(out, u)
		}
	}
	return out
}

func slotIndexFromKey(k string) (int, bool) {
	if !strings.HasPrefix(k, "#") {
		return 0, false
	}
	n, err := strconv.Atoi(k[1:])
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

func refOwnerKey(e *expression) string {
	if e == nil || e.op != "ref" {
		return ""
	}
	var b strings.Builder
	if e.slot >= 0 {
		fmt.Fprintf(&b, "#%d", e.slot)
	} else {
		b.WriteString(e.name)
	}
	for _, f := range e.fields {
		b.WriteByte('.')
		b.WriteString(f)
	}
	return b.String()
}

func refRootType(rootTypes map[string]string, slotTypes []string, ref *expression) string {
	if ref == nil {
		return ""
	}
	if ref.slot >= 0 && ref.slot < len(slotTypes) {
		return slotTypes[ref.slot]
	}
	if rootTypes != nil {
		return rootTypes[ref.name]
	}
	return ""
}

func refItemType(reg Registry, rootType string, fields []string) string {
	cur := rootType
	for _, f := range fields {
		cur = reg.Fields[cur][f]
		if cur == "" {
			return ""
		}
	}
	return strings.TrimPrefix(cur, "[]")
}

// buildTestCompletenessGuard is the single compiler-owned builder for
// test-level completeness (`checks` and `declaration`). Both `about:` rule
// guards and the `complete:` expression operator compile through it directly,
// never trusting author-defined predicates by name.
func buildTestCompletenessGuard(b *binder, node *syntax, scope string, testRef *expression) *expression {
	reg := b.c.reg
	sp := node.Span

	if reg.Fields["Test"]["unknowns"] != "[]Unknown" {
		node.fail("complete %q requires Test.unknowns: []Unknown in registry", scope)
	}
	if _, ok := reg.Facts["unknown_extent"]; !ok {
		node.fail("complete %q requires unknown_extent in registry", scope)
	}
	unknownsFields := append(append([]string(nil), testRef.fields...), "unknowns")
	unknownsRef := &expression{op: "ref", span: sp, name: testRef.name, fields: unknownsFields, slot: testRef.slot}

	switch scope {
	case "checks":
		if _, ok := reg.Facts["testing_handle"]; !ok {
			node.fail("complete %q requires testing_handle in registry", scope)
		}
		if reg.Fields["Unknown"]["reach"] != "[]Value" {
			node.fail("complete %q requires Unknown.reach: []Value in registry", scope)
		}
		uSlot := allocGuardSlot(b, node)
		vSlot := allocGuardSlot(b, node)
		uRef := &expression{op: "ref", span: sp, name: "$u", slot: uSlot}
		vRef := &expression{op: "ref", span: sp, name: "$v", slot: vSlot}
		reachRef := &expression{op: "ref", span: sp, name: "$u", fields: []string{"reach"}, slot: uSlot}
		nonHandle := &expression{
			op:   "exists",
			name: "$v",
			span: sp,
			slot: vSlot,
			args: []*expression{
				reachRef,
				{op: "not", span: sp, args: []*expression{
					{op: "fact", name: "testing_handle", span: sp, args: []*expression{vRef}},
				}},
			},
		}
		return &expression{
			op:            "none",
			name:          "$u",
			completeScope: "checks",
			completeOwner: refOwnerKey(testRef),
			span:          sp,
			slot:          uSlot,
			args: []*expression{
				unknownsRef,
				{op: "any", span: sp, args: []*expression{
					{op: "fact", name: "unknown_extent", span: sp, args: []*expression{uRef, {op: "substitute", name: "construct", span: sp}}},
					{op: "fact", name: "unknown_extent", span: sp, args: []*expression{uRef, {op: "substitute", name: "declaration", span: sp}}},
					nonHandle,
				}},
			},
		}

	case "declaration":
		uSlot := allocGuardSlot(b, node)
		uRef := &expression{op: "ref", span: sp, name: "$u", slot: uSlot}
		var extents []*expression
		for _, ext := range []string{"call", "variable", "construct", "declaration"} {
			if len(reg.Choices["UnknownExtent"]) == 0 || slices.Contains(reg.Choices["UnknownExtent"], ext) {
				extents = append(extents, &expression{
					op:   "fact",
					name: "unknown_extent",
					span: sp,
					args: []*expression{uRef, {op: "substitute", name: ext, span: sp}},
				})
			}
		}
		return &expression{
			op:            "none",
			name:          "$u",
			completeScope: "declaration",
			completeOwner: refOwnerKey(testRef),
			span:          sp,
			slot:          uSlot,
			args:          []*expression{unknownsRef, {op: "any", span: sp, args: extents}},
		}

	default:
		node.fail("invalid complete scope %q (want checks or declaration)", scope)
		return nil
	}
}

// buildAboutGuard compiles a rule's declared `about` scope into a compiler-owned
// completeness guard over the registry's existing unknown primitives.
func buildAboutGuard(b *binder, aboutNode *syntax, r Rule, sel *expression, typ string) *expression {
	reg := b.c.reg
	sp := aboutNode.Span

	if b.root["test"] != "Test" || reg.Fields["Test"]["unknowns"] != "[]Unknown" {
		aboutNode.fail("about %q requires a scope with test: Test and Test.unknowns", r.About)
	}
	testRef := &expression{op: "ref", span: sp, name: "test", slot: -1}
	unknownsRef := &expression{op: "ref", span: sp, name: "test", fields: []string{"unknowns"}, slot: -1}

	var guard *expression
	switch r.About {
	case "checks", "declaration":
		guard = buildTestCompletenessGuard(b, aboutNode, r.About, testRef)

	case "result":
		if _, ok := reg.Facts["unknown_reaches"]; !ok {
			aboutNode.fail("about %q requires unknown_reaches in registry", r.About)
		}
		var target *expression
		switch typ {
		case "Value":
			target = &expression{op: "ref", span: sp, name: sel.name, slot: sel.slot}
		case "Observation":
			if reg.Fields["Observation"]["result"] != "Value" {
				aboutNode.fail("about %q requires Observation.result: Value", r.About)
			}
			target = &expression{op: "ref", span: sp, name: sel.name, fields: []string{"result"}, slot: sel.slot}
		default:
			aboutNode.fail("about %q requires Value or Observation subject, got %s", r.About, typ)
		}
		uSlot := allocGuardSlot(b, aboutNode)
		uRef := &expression{op: "ref", span: sp, name: "$u", slot: uSlot}
		guard = &expression{
			op:   "none",
			name: "$u",
			span: sp,
			slot: uSlot,
			args: []*expression{
				unknownsRef,
				{op: "fact", name: "unknown_reaches", span: sp, args: []*expression{uRef, target}},
			},
		}

	case "effect":
		if _, ok := reg.Facts["unknown_reaches"]; !ok {
			aboutNode.fail("about %q requires unknown_reaches in registry", r.About)
		}
		if typ != "Effect" || reg.Fields["Effect"]["subject"] != "Value" {
			aboutNode.fail("about %q requires Effect subject with Effect.subject: Value, got %s", r.About, typ)
		}
		target := &expression{op: "ref", span: sp, name: sel.name, fields: []string{"subject"}, slot: sel.slot}
		uSlot := allocGuardSlot(b, aboutNode)
		uRef := &expression{op: "ref", span: sp, name: "$u", slot: uSlot}
		guard = &expression{
			op:   "none",
			name: "$u",
			span: sp,
			slot: uSlot,
			args: []*expression{
				unknownsRef,
				{op: "fact", name: "unknown_reaches", span: sp, args: []*expression{uRef, target}},
			},
		}

	case "check":
		if typ != "Check" {
			aboutNode.fail("about %q requires Check subject, got %s", r.About, typ)
		}
		if reg.Fields["Check"]["operands"] != "[]Value" {
			aboutNode.fail("about %q requires Check.operands: []Value", r.About)
		}
		if _, ok := reg.Facts["unknown_extent"]; !ok {
			aboutNode.fail("about %q requires unknown_extent in registry", r.About)
		}
		if _, ok := reg.Facts["unknown_reaches"]; !ok {
			aboutNode.fail("about %q requires unknown_reaches in registry", r.About)
		}
		uSlot := allocGuardSlot(b, aboutNode)
		opSlot := allocGuardSlot(b, aboutNode)
		uRef := &expression{op: "ref", span: sp, name: "$u", slot: uSlot}
		opRef := &expression{op: "ref", span: sp, name: "$op", slot: opSlot}
		operandsRef := &expression{op: "ref", span: sp, name: sel.name, fields: []string{"operands"}, slot: sel.slot}
		reachesOperand := &expression{
			op:   "exists",
			name: "$op",
			span: sp,
			slot: opSlot,
			args: []*expression{
				operandsRef,
				{op: "fact", name: "unknown_reaches", span: sp, args: []*expression{uRef, opRef}},
			},
		}
		guard = &expression{
			op:   "none",
			name: "$u",
			span: sp,
			slot: uSlot,
			args: []*expression{
				unknownsRef,
				{op: "any", span: sp, args: []*expression{
					{op: "fact", name: "unknown_extent", span: sp, args: []*expression{uRef, {op: "substitute", name: "construct", span: sp}}},
					{op: "fact", name: "unknown_extent", span: sp, args: []*expression{uRef, {op: "substitute", name: "declaration", span: sp}}},
					reachesOperand,
				}},
			},
		}

	default:
		aboutNode.fail("unsupported about scope %q", r.About)
		return nil
	}

	return &expression{
		op:   "require_complete",
		name: r.About,
		span: sp,
		args: []*expression{guard},
	}
}

func allocGuardSlot(b *binder, s *syntax) int {
	if b.slots >= 8 {
		s.fail("variable limit exceeded while compiling about completeness guard")
	}
	slot := b.slots
	b.slots++
	return slot
}
