package syntax

import "slices"

var (
	swiftNames = namesIn("swift")

	swiftAnnotation = swiftNames.kind("type_annotation")
	swiftBinding    = swiftNames.kind("value_binding_pattern")
	swiftBrace      = swiftNames.kind("'{'")
	swiftCase       = swiftNames.kind("'case'")
	swiftComma      = swiftNames.kind("','")
	swiftDirective  = swiftNames.kind("directive")
	swiftElse       = swiftNames.kind("else")
	swiftEqual      = swiftNames.kind("'='")
	swiftLabelled   = swiftNames.kind("statement_label")
	swiftPattern    = swiftNames.kind("pattern")
	swiftTested     = swiftNames.all("'if' 'guard' 'while'")

	swiftBuildIf     = swiftNames.kind("'#if'")
	swiftBuildElseIf = swiftNames.kind("'#elseif'")
	swiftBuildElse   = swiftNames.kind("'#else'")
	swiftBuildEnd    = swiftNames.kind("'#endif'")

	swiftConditionField = swiftNames.field("condition")
)

// boundNames is for a pattern under a word such as let, which makes every name in
// it a new one. Without the word a name is a value to compare with.
func boundNames(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.plain(it, rest)
	for _, d := range out {
		d.bindNames()
	}
	return out
}

func (d *Draft) bindNames() {
	if d.Kind != Pattern {
		return
	}
	if value := d.Parts[PartValue]; d.Attrs[AttrForm] == "value" && d.Attrs[AttrOp] == "" && len(value) == 1 && value[0].Kind == Name {
		d.Attrs = map[Attr]string{AttrForm: "bind", AttrName: value[0].Attrs[AttrText]}
		d.Parts = nil
		return
	}
	for _, p := range d.Parts[PartParts] {
		p.bindNames()
	}
}

// swiftConditions reads what stands between if and the body. The grammar gives
// the conditions no nodes of their own, and the parts of all of them have the
// field condition. They go to the first arm of a branch, or to a loop.
func swiftConditions(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.plain(it, rest)
	if len(out) != 1 {
		return out
	}
	from := 1 + slices.IndexFunc(it.kids, func(k kid) bool {
		return k.node.is(swiftTested...)
	})
	var tests []*Draft
	var parts []kid
	for _, k := range append(slices.Clone(it.kids[from:]), kid{}) {
		switch {
		case k.node == nil || k.field == "" && k.node.is(swiftComma, swiftBrace, swiftElse):
			if len(parts) > 0 {
				tests = append(tests, c.swiftCondition(parts)...)
			}
			parts = nil
		case !k.node.IsExtra() && !k.node.IsError():
			if k.field == swiftConditionField.name {
				k.field = ""
			}
			parts = append(parts, k)
		}
		if k.field == "" && k.node.is(swiftBrace, swiftElse) {
			break
		}
	}
	if len(tests) > 1 {
		span := tests[0].Span
		span.End = tests[len(tests)-1].Span.End
		tests = []*Draft{{Kind: OperatorNode, Span: span, Attrs: map[Attr]string{AttrOps: string(OpAnd)}, Parts: map[Part][]*Draft{PartOperands: tests}}}
	}
	holder := out[0]
	if arms := holder.Parts[PartArms]; len(arms) > 0 {
		holder = arms[0]
	}
	if len(tests) > 0 && (holder.Kind == Arm || holder.Kind == Loop) {
		holder.put(PartTest, tests)
	}
	return out
}

// swiftCondition reads `x > 1`, `let x = y`, `let x` or `case .a(let x) = y`.
func (c *converter) swiftCondition(parts []kid) []*Draft {
	find := func(kind kindRef) int {
		return slices.IndexFunc(parts, func(k kid) bool { return k.node.is(kind) })
	}
	binds, matches := find(swiftBinding) >= 0, find(swiftCase) >= 0
	values := parts
	if binds || matches {
		equal := find(swiftEqual)
		values, parts = nil, slices.Clone(parts)
		if equal >= 0 {
			values, parts = parts[equal+1:], parts[:equal]
		}
	} else {
		parts = nil
	}
	var value []*Draft
	for _, k := range values {
		if k.node.IsNamed() {
			value = append(value, c.convert(c.open(k.node))...)
		}
	}
	if parts == nil {
		return value
	}
	span := spanOf(item{kids: append(slices.Clone(parts), values...)})
	var typ []*Draft
	if i := find(swiftAnnotation); i >= 0 {
		typ = c.convert(c.open(parts[i].node))
		parts = slices.Delete(parts, i, i+1)
	}
	group := item{kids: parts}
	pattern := c.kinds[swiftPattern.name]
	i := slices.IndexFunc(pattern.Cases, func(r *rule) bool { return r.Escape == "" && c.holds(group, r.When) })
	read := c.make(group, pattern.Cases[i])
	if len(read) != 1 {
		return []*Draft{opaque(span, "a condition with a pattern", append(read, value...))}
	}
	if binds {
		read[0].bindNames()
	}
	if len(typ) > 0 && read[0].Attrs[AttrForm] == "bind" {
		read[0].put(PartType, typ)
	}
	if !matches { // let takes an optional apart
		if name := read[0].Attrs[AttrName]; len(value) == 0 && name != "" {
			value = []*Draft{{Kind: Name, Span: read[0].Span, Attrs: map[Attr]string{AttrText: name}}}
		}
		read = []*Draft{{Kind: Pattern, Span: read[0].Span, Attrs: map[Attr]string{AttrForm: "present"}, Parts: map[Part][]*Draft{PartParts: read}}}
	}
	read = keep(read, c.unread(group, c.ignored(pattern.Cases[i])))
	if len(value) != 1 {
		return []*Draft{opaque(span, "a condition without a value", append(read, value...))}
	}
	return []*Draft{{Kind: Conversion, Span: span, Attrs: map[Attr]string{AttrForm: "test"}, Parts: map[Part][]*Draft{PartValue: value, PartPattern: read}}}
}

// swiftItems puts together what the grammar leaves apart in a list of items: a
// label with the statement after it, and `#if` with all up to its `#endif`.
func swiftItems(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.plain(it, rest)
	s := sections{}
	for _, k := range it.kids {
		if k.node.is(swiftDirective, swiftLabelled) {
			s.marks = append(s.marks, k.node)
		}
	}
	if len(out) == 1 && out[0].Kind == Module {
		s.items = out[0].Parts[PartItems]
		out[0].Parts[PartItems] = s.read(0)
		return out
	}
	s.items = out
	return s.read(0)
}

// sections holds the items that are left, and the directives and labels that
// stand among them, both in source order.
type sections struct {
	marks []*node
	items []*Draft
}

// at reports whether the next item is a directive with that word, or a label.
func (s *sections) at(word kindRef) bool {
	at := s.items[0].Span
	for len(s.marks) > 0 && int(s.marks[0].end) < at.End {
		s.marks = s.marks[1:]
	}
	if len(s.marks) == 0 || at.Start < int(s.marks[0].start) {
		return false
	}
	return s.marks[0].is(word) || s.marks[0].is(swiftDirective) && s.marks[0].Child(0).is(word)
}

// marked reports whether the next item is one that this escape puts together.
func (s *sections) marked() bool {
	return slices.ContainsFunc([]kindRef{swiftDirective, swiftLabelled}, s.at)
}

func (s *sections) next() *Draft {
	d := s.items[0]
	s.items = s.items[1:]
	return d
}

// read returns the items up to a directive that ends or continues a section.
func (s *sections) read(depth int) []*Draft {
	var out []*Draft
	for len(s.items) > 0 {
		switch {
		case s.at(swiftBuildIf):
			out = append(out, s.branch(depth))
			if len(s.items) > 0 && s.at(swiftBuildEnd) {
				s.next()
			}
		case s.at(swiftBuildElseIf), s.at(swiftBuildElse), s.at(swiftBuildEnd):
			if depth > 0 {
				return out
			}
			d := s.next() // it has no #if
			out = append(out, &Draft{Kind: Loss, Span: d.Span, Attrs: map[Attr]string{AttrForm: "error"}})
		case s.at(swiftLabelled):
			label := s.next()
			if len(s.items) > 0 && !s.marked() {
				label.put(PartItems, s.items[:1])
				label.Span.End = s.next().Span.End
			}
			out = append(out, label)
		default:
			out = append(out, s.next())
		}
	}
	return out
}

// branch reads from #if or #elseif up to #endif, which it leaves.
func (s *sections) branch(depth int) *Draft {
	if depth > maxDepth {
		return s.skip()
	}
	test := s.next()
	block := func(items []*Draft) *Draft {
		b := &Draft{Kind: Block, Span: test.Span, Parts: map[Part][]*Draft{PartItems: items}}
		if len(items) > 0 {
			b.Span = items[0].Span
			b.Span.End = items[len(items)-1].Span.End
		}
		return b
	}
	arms := []*Draft{{Kind: Arm, Span: test.Span, Parts: map[Part][]*Draft{PartTest: {test}, PartBody: {block(s.read(depth + 1))}}}}
	if len(s.items) > 0 {
		switch {
		case s.at(swiftBuildElseIf):
			inner := s.branch(depth + 1)
			arms = append(arms, &Draft{Kind: Arm, Span: inner.Span, Parts: map[Part][]*Draft{PartBody: {block([]*Draft{inner})}}})
		case s.at(swiftBuildElse):
			s.next()
			body := block(s.read(depth + 1))
			arms = append(arms, &Draft{Kind: Arm, Span: body.Span, Parts: map[Part][]*Draft{PartBody: {body}}})
		}
	}
	for _, a := range arms {
		a.Span.End = max(a.Span.End, a.Parts[PartBody][0].Span.End)
	}
	span := test.Span
	span.End = arms[len(arms)-1].Span.End
	return &Draft{Kind: Branch, Span: span, Attrs: map[Attr]string{AttrDecided: "build"}, Parts: map[Part][]*Draft{PartArms: arms}}
}

// skip passes over a section that is nested too deep to read.
func (s *sections) skip() *Draft {
	span, open := s.items[0].Span, 1
	for s.next(); len(s.items) > 0; s.next() {
		switch {
		case s.at(swiftBuildIf):
			open++
		case s.at(swiftBuildEnd):
			open--
		}
		if open == 0 {
			break
		}
		span.End = s.items[0].Span.End
	}
	return tooDeep(span, false)
}
