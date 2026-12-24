package syntax

var (
	pythonKeywordSep    = pythonNames.kind("keyword_separator")
	pythonPositionalSep = pythonNames.kind("positional_separator")
)

// pythonParameters records Python's `/` (positional-only) and `*` / `*args`
// (keyword-only) parameter separators as by=position and by=name on the
// affected Parameter nodes without inserting synthetic separator parameters.
func pythonParameters(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.make(it, rest)
	var posEnd, kwStart int
	for _, ch := range children(it.node) {
		start, end := ch.ByteRange()
		switch {
		case ch.is(pythonPositionalSep):
			posEnd = int(start)
		case ch.is(pythonKeywordSep):
			if kwStart == 0 {
				kwStart = int(end)
			}
		}
	}
	afterListSplat := false
	for _, p := range out {
		if p.Kind != Parameter {
			continue
		}
		if p.Attrs[AttrVariadic] == "list" {
			afterListSplat = true
			continue
		}
		if p.Attrs[AttrVariadic] != "" {
			continue
		}
		if posEnd > 0 && p.Span.End <= posEnd {
			if p.Attrs == nil {
				p.Attrs = map[Attr]string{}
			}
			p.Attrs[AttrBy] = "position"
		} else if afterListSplat || (kwStart > 0 && p.Span.Start >= kwStart) {
			if p.Attrs == nil {
				p.Attrs = map[Attr]string{}
			}
			p.Attrs[AttrBy] = "name"
		}
	}
	return out
}
