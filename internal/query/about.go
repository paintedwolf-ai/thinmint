package query

import "slices"

var validAboutScopes = []string{"check", "result", "effect", "expected_failure", "declaration", "family", "change"}

// buildAboutGuard compiles a rule's declared `about` scope into a compiler-owned
// completeness guard over the registry's existing unknown primitives.
func buildAboutGuard(b *binder, aboutNode *syntax, r Rule, sel *expression, typ string) *expression {
	reg := b.c.reg
	sp := aboutNode.Span
	switch r.About {
	case "family":
		if r.Scope != "family" && r.Scope != "table" {
			aboutNode.fail("about %q requires family or table scope, got %q", r.About, r.Scope)
		}
		return nil
	case "change":
		if r.Scope != "change" {
			aboutNode.fail("about %q requires change scope, got %q", r.About, r.Scope)
		}
		return nil
	}

	if b.root["test"] != "Test" || reg.Fields["Test"]["unknowns"] != "[]Unknown" {
		aboutNode.fail("about %q requires a scope with test: Test and Test.unknowns", r.About)
	}
	unknownsRef := &expression{op: "ref", span: sp, name: "test", fields: []string{"unknowns"}, slot: -1}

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
		return &expression{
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
		return &expression{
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
		return &expression{
			op:   "none",
			name: "$u",
			span: sp,
			slot: uSlot,
			args: []*expression{
				unknownsRef,
				{op: "fact", name: "unknown_reaches", span: sp, args: []*expression{uRef, target}},
			},
		}

	case "check", "expected_failure":
		if r.About == "check" && typ != "Check" {
			aboutNode.fail("about %q requires Check subject, got %s", r.About, typ)
		}
		if _, ok := reg.Facts["unknown_extent"]; !ok {
			aboutNode.fail("about %q requires unknown_extent in registry", r.About)
		}
		if _, ok := reg.Facts["testing_handle"]; !ok {
			aboutNode.fail("about %q requires testing_handle in registry", r.About)
		}
		if reg.Fields["Unknown"]["reach"] != "[]Value" {
			aboutNode.fail("about %q requires Unknown.reach: []Value", r.About)
		}
		uSlot := allocGuardSlot(b, aboutNode)
		vSlot := allocGuardSlot(b, aboutNode)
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
			op:   "none",
			name: "$u",
			span: sp,
			slot: uSlot,
			args: []*expression{
				unknownsRef,
				{op: "any", span: sp, args: []*expression{
					{op: "fact", name: "unknown_extent", span: sp, args: []*expression{uRef, {op: "substitute", name: "construct", span: sp}}},
					{op: "fact", name: "unknown_extent", span: sp, args: []*expression{uRef, {op: "substitute", name: "declaration", span: sp}}},
					nonHandle,
				}},
			},
		}
	}
	aboutNode.fail("unsupported about scope %q", r.About)
	return nil
}

func allocGuardSlot(b *binder, s *syntax) int {
	if b.slots >= 8 {
		s.fail("variable limit exceeded while compiling about completeness guard")
	}
	slot := b.slots
	b.slots++
	return slot
}
