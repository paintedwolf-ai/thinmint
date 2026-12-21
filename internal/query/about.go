package query

import "slices"

var validAboutScopes = []string{"check", "result", "effect", "declaration"}

// buildAboutGuard compiles a rule's declared `about` scope into a compiler-owned
// completeness guard over the registry's existing unknown primitives.
// The returned guard is wrapped in require_complete so incomplete evidence
// yields Unknown abstention rather than definite False.
func buildAboutGuard(b *binder, aboutNode *syntax, r Rule, sel *expression, typ string) *expression {
	reg := b.c.reg
	sp := aboutNode.Span

	if b.root["test"] != "Test" || reg.Fields["Test"]["unknowns"] != "[]Unknown" {
		aboutNode.fail("about %q requires a scope with test: Test and Test.unknowns", r.About)
	}
	unknownsRef := &expression{op: "ref", span: sp, name: "test", fields: []string{"unknowns"}, slot: -1}

	var guard *expression
	switch r.About {
	case "declaration":
		if _, ok := reg.Facts["unknown_extent"]; !ok {
			aboutNode.fail("about %q requires unknown_extent in registry", r.About)
		}
		uSlot := allocGuardSlot(b, aboutNode)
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
		guard = &expression{
			op:   "none",
			name: "$u",
			span: sp,
			slot: uSlot,
			args: []*expression{unknownsRef, {op: "any", span: sp, args: extents}},
		}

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
