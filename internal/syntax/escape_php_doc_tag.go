package syntax

import (
	"regexp"
	"strings"
)

var (
	docLine = regexp.MustCompile(`(?m)^[ \t]*(?:/\*\*|\*/|\*)?[ \t]*`)
	docTag  = regexp.MustCompile(`(?m)^[ \t]*(?:/\*\*|\*)[ \t]*(@[A-Za-z][\w\\-]*)`)
)

// phpDocTag puts the tags of the documentation comment above a declaration in
// front of its attributes. `@dataProvider rows` becomes a call of a keyword, so
// only a table row gives it a meaning. Its arguments are the first word and, if there
// is more, the whole text, as @testWith takes it.
func phpDocTag(c *converter, it item, _ groups, rest *rule) []*Draft {
	out := c.make(it, rest)
	if len(out) != 1 || out[0].Kind != Function && out[0].Kind != Class {
		return out
	}
	comment := it.node.PrevSibling()
	if comment == nil || comment.Kind() != "comment" {
		return out
	}
	span := spanOf(item{node: comment})
	text := string(c.source[span.Start:span.End])
	if !strings.HasPrefix(text, "/**") {
		return out
	}
	var tags []*Draft
	found := docTag.FindAllStringSubmatchIndex(text, -1)
	for i, at := range found {
		end := len(text)
		if i+1 < len(found) {
			end = found[i+1][0]
		}
		// The tag's own text may go over several lines.
		words := strings.TrimSpace(docLine.ReplaceAllString(strings.TrimSuffix(text[at[3]:end], "*/"), ""))
		here := Span{
			Line:   span.Line + strings.Count(text[:at[2]], "\n"),
			Column: at[2] - strings.LastIndexByte(text[:at[2]], '\n'),
			Start:  span.Start + at[2],
			End:    span.Start + at[3],
		}
		if here.Line == span.Line {
			here.Column = span.Column + at[2]
		}
		call := &Draft{Kind: Call, Span: here, Attrs: map[Attr]string{AttrForm: "plain"}}
		call.put(PartCallee, []*Draft{{Kind: Name, Span: here, Attrs: map[Attr]string{AttrText: text[at[2]:at[3]], AttrSpace: "keyword"}}})
		first, whole := words, ""
		if i := strings.IndexAny(words, " \t\n"); i >= 0 {
			first, whole = words[:i], words
		}
		for _, w := range []string{first, whole} {
			if w != "" {
				value := &Draft{Kind: Literal, Span: here, Flags: []Flag{IsComplete}, Attrs: map[Attr]string{AttrForm: "text", AttrValue: w}}
				call.put(PartArguments, []*Draft{{Kind: Argument, Span: here, Parts: map[Part][]*Draft{PartValue: {value}}}})
			}
		}
		tags = append(tags, &Draft{Kind: Annotation, Span: here, Parts: map[Part][]*Draft{PartValue: {call}}})
	}
	if len(tags) > 0 {
		written := out[0].Parts[PartAnnotations]
		out[0].Parts[PartAnnotations] = nil
		out[0].put(PartAnnotations, append(tags, written...))
	}
	return out
}
