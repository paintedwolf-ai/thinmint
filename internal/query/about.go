package query

import (
	"slices"
	"strings"
)

var validAboutScopes = []string{"check", "checks", "result", "effect", "declaration"}

// ownerRef identifies a bound Test reference (root variable or local/parameter
// slot plus field path) without string encoding or parsing.
type ownerRef struct {
	root   string
	slot   int
	fields []string
}

func invalidOwner() ownerRef { return ownerRef{slot: -2} }

func ownerFromRef(e *expression) ownerRef {
	if e == nil || e.op != "ref" {
		return invalidOwner()
	}
	return ownerRef{
		root:   e.name,
		slot:   e.slot,
		fields: slices.Clone(e.fields),
	}
}

func (o ownerRef) valid() bool {
	return o.slot >= 0 || (o.slot == -1 && o.root != "")
}

func (o ownerRef) equal(other ownerRef) bool {
	if !o.valid() || !other.valid() || o.slot != other.slot {
		return false
	}
	if o.slot == -1 && o.root != other.root {
		return false
	}
	return slices.Equal(o.fields, other.fields)
}

func (o ownerRef) remap(args []*expression) ownerRef {
	if o.slot < 0 || o.slot >= len(args) {
		return invalidOwner()
	}
	base := ownerFromRef(args[o.slot])
	if !base.valid() {
		return invalidOwner()
	}
	fields := make([]string, 0, len(base.fields)+len(o.fields))
	fields = append(fields, base.fields...)
	fields = append(fields, o.fields...)
	return ownerRef{root: base.root, slot: base.slot, fields: fields}
}

func (o ownerRef) label() string {
	if !o.valid() {
		return "Test"
	}
	base := o.root
	if base == "" {
		base = "Test"
	}
	if len(o.fields) == 0 {
		return base
	}
	return base + "." + strings.Join(o.fields, ".")
}

func ownerSliceContains(list []ownerRef, target ownerRef) bool {
	for _, o := range list {
		if o.equal(target) {
			return true
		}
	}
	return false
}

type declUniversal struct {
	span    Span
	op      string
	negated bool
	field   string
	owner   ownerRef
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
	if reg.Fields["Test"]["unknowns"] == "[]Unknown" {
		slotTypes := make([]string, 8)
		if sel.slot >= 0 && sel.slot < len(slotTypes) {
			slotTypes[sel.slot] = typ
		}
		testOwner := ownerRef{root: "test", slot: -1}
		universals := findDeclarationUniversals(b.c, b.root, slotTypes, sel.args[1], false, map[string]bool{})
		for _, u := range universals {
			needsDecl := !checkClosureFields[u.field]
			isRootTest := b.root["test"] == "Test" && u.owner.equal(testOwner)
			ok := isRootTest && (r.About == "declaration" || (!needsDecl && r.About == "checks"))
			if !ok {
				desc := u.op
				if u.negated {
					desc = "negated " + u.op
				}
				if isRootTest {
					want := "about: declaration"
					if !needsDecl {
						want = "about: checks or about: declaration"
					}
					if r.About != "" {
						panic(issue{u.span, "declaration-wide " + desc + " over Test." + u.field + " cannot be guarded by about: " + r.About + "; use " + want + " or a local collection"})
					}
					panic(issue{u.span, "declaration-wide " + desc + " over Test." + u.field + " requires " + want})
				}
				label := u.owner.label()
				want := "complete: [declaration, " + label + "]"
				if !needsDecl {
					want = "complete: [checks, " + label + "] or " + want
				}
				panic(issue{u.span, "declaration-wide " + desc + " over Test." + u.field + " (" + label + ") requires " + want})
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
		var checksGuarded, declGuarded []ownerRef
		if !neg {
			for _, a := range e.args {
				if a == nil || !a.completeOwner.valid() {
					continue
				}
				switch a.completeScope {
				case "checks":
					checksGuarded = append(checksGuarded, a.completeOwner)
				case "declaration":
					declGuarded = append(declGuarded, a.completeOwner)
				}
			}
		}
		for _, a := range e.args {
			for _, u := range findDeclarationUniversals(c, rootTypes, slotTypes, a, neg, seen) {
				if ownerSliceContains(declGuarded, u.owner) || (ownerSliceContains(checksGuarded, u.owner) && checkClosureFields[u.field]) {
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
		if len(from.fields) >= 1 {
			ownerFields := from.fields[:len(from.fields)-1]
			ownerType := resolveFieldType(c.reg, rootType, ownerFields)
			field := from.fields[len(from.fields)-1]
			if ownerType == "Test" && field != "unknowns" {
				isUniv := e.op == "count" || ((e.op == "every" || e.op == "none") && !neg) || (e.op == "exists" && neg)
				if isUniv {
					owner := ownerRef{root: from.name, slot: from.slot, fields: slices.Clone(ownerFields)}
					out = append(out, declUniversal{span: e.span, op: e.op, negated: neg, field: field, owner: owner})
				}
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
		// Remap each child parameter owner back to the caller's actual argument
		// reference, preserving any nested field suffix (e.g. #0.before -> change.before).
		for _, u := range sub {
			u.span = e.span
			u.owner = u.owner.remap(e.args)
			out = append(out, u)
		}
	}
	return out
}

func resolveFieldType(reg Registry, rootType string, fields []string) string {
	cur := rootType
	for _, f := range fields {
		cur = reg.Fields[cur][f]
		if cur == "" {
			return ""
		}
	}
	return cur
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
			completeOwner: ownerFromRef(testRef),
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
			completeOwner: ownerFromRef(testRef),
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
