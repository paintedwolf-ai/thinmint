package syntax

// Python can parse [*f().items] with the star on f. Only a spread at the
// start of the element belongs to the entry. Calls can have their own spreads.
func pythonSpread(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.plain(it, rest)
	for _, d := range out {
		for _, entry := range d.Parts[PartEntries] {
			values := entry.Parts[PartValue]
			if entry.Kind == Entry && len(values) == 1 && entry.Attrs[AttrSpread] == "" && unpackPrefix(values[0]) {
				entry.Attrs = map[Attr]string{AttrSpread: "list"}
			}
		}
	}
	return out
}

// unpackPrefix removes the nested spread and restores the start of each
// enclosing expression to the first operand after the star.
func unpackPrefix(d *Draft) bool {
	var part Part
	switch d.Kind {
	case Call:
		part = PartCallee
	case Member, Index:
		part = PartObject
	case OperatorNode:
		part = PartOperands
	default:
		return false
	}
	first := d.Parts[part]
	if len(first) == 0 || first[0].Span.Start != d.Span.Start {
		return false
	}
	if x := first[0]; x.Kind == Entry && x.Attrs[AttrSpread] == "list" && len(x.Parts[PartValue]) == 1 {
		first[0] = x.Parts[PartValue][0]
	} else if !unpackPrefix(x) {
		return false
	}
	at := first[0].Span
	span := Span{at.Line, at.Column, at.Start, d.Span.End}
	// A tuple of subscript keys shares its index's span.
	for _, key := range d.Parts[PartKeys] {
		if key.Span == d.Span {
			key.Span = span
		}
	}
	d.Span = span
	return true
}
