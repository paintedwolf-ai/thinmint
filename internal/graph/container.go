package graph

import (
	"crypto/sha256"
	"fmt"
	"hash"
	"slices"
	"strings"
)

const (
	maxContainerDepth = maxWebAncestorWalk

	// A NUL prefix keeps these states distinct from every source label.
	unresolvedContainer = "\x00unresolved"
	anonymousContainer  = "\x00anonymous"
	exhaustedContainer  = "\x00exhausted"
)

// enclosingContainer lists the named scopes around a test from outermost to
// innermost. A scope whose label cannot be resolved stays in the list so it
// is never mistaken for the file's top level.
func enclosingContainer(s source, n *node) ([]string, bool) {
	var parts []string
	for p, depth := n.Parent(), 0; p != nil; p, depth = p.Parent(), depth+1 {
		if depth >= maxContainerDepth {
			return []string{exhaustedContainer}, true
		}
		if label := containerLabel(s, p); label != "" {
			parts = append(parts, label)
		}
	}
	slices.Reverse(parts)
	return parts, false
}

func containerLabel(s source, p *node) string {
	switch kind(p) {
	case "class_definition", "class_declaration", "struct_declaration",
		"record_declaration", "interface_declaration", "enum_declaration",
		"object_declaration", "namespace_declaration", "protocol_declaration",
		"class_specifier", "struct_specifier", "namespace_definition",
		"class", "mod_item":
		if name := field(p, "name"); name != nil {
			return strings.TrimSpace(s.text(name))
		}
		return anonymousContainer
	case "module":
		// Python names its root node module as well.
		return strings.TrimSpace(s.text(field(p, "name")))
	case "impl_item":
		return strings.TrimSpace(s.text(field(p, "type")))
	case "companion_object":
		return "companion"
	}
	if s.adapter.suiteLabel != nil {
		return s.adapter.suiteLabel(s, p)
	}
	return ""
}

// suiteLabel joins the leading static labels of a resolved suite call.
// Trailing options are metadata. Any computed label is unresolved.
func suiteLabel(s source, args []*node) string {
	var labels []string
	for i, arg := range args {
		if kind(arg) == "argument" && arg.NamedChildCount() > 0 {
			arg = arg.NamedChild(0)
		}
		switch kind(arg) {
		case "string", "string_literal", "encapsed_string":
			for _, c := range children(arg) {
				if !strings.HasPrefix(kind(c), "string_") && kind(c) != "escape_sequence" {
					return unresolvedContainer
				}
			}
			labels = append(labels, trim(s.text(arg)))
		case "constant", "scope_resolution":
			labels = append(labels, s.text(arg))
		case "simple_symbol":
			if i == 0 {
				labels = append(labels, s.text(arg))
			}
		case "pair", "hash", "block_argument", "anonymous_function", "arrow_function", "comment":
		default:
			return unresolvedContainer
		}
	}
	if len(labels) == 0 {
		return unresolvedContainer
	}
	return strings.Join(labels, " ")
}

// describeDuplicates digests the syntax of tests sharing a name and container.
// Comments and formatting are left out. Unique tests do not need the digest.
func (b *builder) describeDuplicates() {
	groups := map[string][]int{}
	for i, u := range b.result {
		if u.test {
			key := fmt.Sprintf("%q", append(slices.Clone(u.container), u.name))
			groups[key] = append(groups[key], i)
		}
	}
	for _, group := range groups {
		if len(group) < 2 {
			continue
		}
		for _, i := range group {
			u := &b.result[i]
			h := sha256.New()
			n, body := b.declarations[u.Span][0], b.declarations[u.Span][1]
			if p := n.Parent(); p != nil && int(p.StartByte()) == u.head && p.EndByte() == n.EndByte() {
				n = p
			} else if u.head < int(n.StartByte()) {
				fmt.Fprintf(h, "%q", strings.Fields(string(b.data[u.head:n.StartByte()])))
			}
			b.digestSyntax(h, n)
			// A C++ registration macro leaves its body as a later sibling.
			if body.StartByte() >= n.EndByte() {
				b.digestSyntax(h, body)
			}
			u.syntax = fmt.Sprintf("%x", h.Sum(nil)[:12])
		}
	}
}

// digestSyntax writes node kinds, nesting and leaf text. Text a grammar leaves
// between children, such as string contents, is significant.
func (s source) digestSyntax(h hash.Hash, n *node) {
	switch kind(n) {
	case "comment", "line_comment", "block_comment", "multiline_comment":
		return
	}
	fmt.Fprintf(h, "(%s", kind(n))
	literal := strings.Contains(kind(n), "string")
	at := n.StartByte()
	gap := func(end uint) {
		if end > at {
			if text := string(s.data[at:end]); literal || strings.TrimSpace(text) != "" {
				fmt.Fprintf(h, "%q", text)
			}
		}
	}
	for i := uint(0); i < n.ChildCount(); i++ {
		c := n.Child(i)
		gap(c.StartByte())
		s.digestSyntax(h, c)
		at = max(at, c.EndByte())
	}
	gap(n.EndByte())
	h.Write([]byte(")"))
}
