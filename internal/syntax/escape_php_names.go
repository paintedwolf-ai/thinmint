package syntax

import ts "github.com/tree-sitter/go-tree-sitter"

// phpUse writes on a name that `use function` or `use const` binds which kind of
// name it is. The word stands on the statement, or on one entry of a group. An
// import of a class says nothing, since its name also starts longer ones.
func phpUse(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.make(it, rest)
	space := phpSpace(it.node)
	if space == "" || len(out) != 1 {
		return out
	}
	entry := out[0]
	if entry.Kind == Entry && len(entry.Parts[PartValue]) == 1 && entry.Parts[PartValue][0].Kind == Import {
		entry = entry.Parts[PartValue][0] // a longer name in a group
	}
	if entry.Kind == Import {
		if len(entry.Parts[PartNames]) == 0 {
			entry.put(PartNames, []*Draft{{Kind: Entry, Span: entry.Span, Parts: map[Part][]*Draft{PartValue: {lastPart(c, it.node)}}}})
		}
		entry = entry.Parts[PartNames][0]
	}
	if entry.Attrs == nil {
		entry.Attrs = map[Attr]string{}
	}
	entry.Attrs[AttrSpace] = space
	return out
}

// phpSpace reads the word of one entry, of its group, or of the statement, where
// the grammar puts it into the first entry.
func phpSpace(n *ts.Node) string {
	for ; n != nil && n.Kind() != "program"; n = n.Parent() {
		word := n.ChildByFieldName("type")
		if up := n.Parent(); word == nil && up != nil && up.Kind() == "namespace_use_declaration" {
			for i := uint(0); i < up.NamedChildCount() && word == nil; i++ {
				word = up.NamedChild(i).ChildByFieldName("type")
			}
		}
		if word != nil {
			return map[string]string{"function": "function", "const": "value"}[word.Kind()]
		}
	}
	return ""
}

// lastPart is the name that an import without another name binds.
func lastPart(c *converter, n *ts.Node) *Draft {
	for {
		var last *ts.Node
		for i := range n.NamedChildCount() {
			if child := n.NamedChild(i); child.Kind() == "name" || child.Kind() == "qualified_name" {
				last = child
			}
		}
		if last == nil {
			break
		}
		n = last
	}
	span := spanOf(item{node: n})
	return &Draft{Kind: Name, Span: span, Attrs: map[Attr]string{AttrText: string(c.source[span.Start:span.End])}}
}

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
			names[len(names)-1] = name.Utf8Text(c.source)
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
