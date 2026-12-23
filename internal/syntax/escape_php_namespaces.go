package syntax

// phpNamespaces gives each namespace of a file its own node if the file has
// several without braces. Each reaches to the next one.
func phpNamespaces(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.make(it, rest)
	var starts []Span
	var names []string
	for i := range it.node.NamedChildCount() {
		n := it.node.NamedChild(i)
		if n.Kind() != "namespace_definition" || n.ChildByFieldName("body") != nil {
			continue
		}
		starts, names = append(starts, spanOf(item{node: n})), append(names, "")
		if name := n.ChildByFieldName("name"); name != nil {
			names[len(names)-1] = c.text(item{node: name})
		}
	}
	if len(starts) < 2 || len(out) != 1 || out[0].Kind != Module {
		return out
	}
	file := out[0]
	delete(file.Attrs, AttrName)
	items := file.Parts[PartItems]
	file.Parts[PartItems] = nil
	at := 0
	for ; at < len(items) && items[at].Span.Start < starts[0].Start; at++ {
		file.put(PartItems, items[at:at+1])
	}
	for i, span := range starts {
		own := &Draft{Kind: Class, Span: span, Attrs: map[Attr]string{AttrForm: "namespace", AttrName: names[i]}}
		for ; at < len(items) && (i+1 == len(starts) || items[at].Span.Start < starts[i+1].Start); at++ {
			own.put(PartMembers, items[at:at+1])
			own.Span.End = items[at].Span.End
		}
		file.put(PartItems, []*Draft{own})
	}
	return out
}
