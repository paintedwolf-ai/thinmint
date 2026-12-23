package syntax

import "regexp"

// escape is code for a construct of one language that no other shares. It gets
// the entry's last case, which reads the node as if the construct were absent.
// It reads a child by converting it or by marking it read, as a rule does. An
// opaque node that it makes is not complete unless it sets whole.
// given has the kinds that the mapping names for it.
type escape func(c *converter, it item, given groups, rest *rule) []*Draft

// escapeNamed returns nil for a name that is not registered here. Each is
// described under Named escapes in docs/frontend.md.
func escapeNamed(name string) escape {
	return map[string]escape{
		"cpp_macro_body":   cppMacroBody,
		"go_build_line":    goBuildLine,
		"rust_token_tree":  rustTokenTree,
		"php_doc_tag":      phpDocTag,
		"bound_names":      boundNames,
		"swift_conditions": swiftConditions,
		"swift_items":      swiftItems,
		"grouping":         group,
	}[name]
}

// escapeGiven has the names of the kinds that an escape can be given.
var escapeGiven = map[string]*regexp.Regexp{
	"grouping": regexp.MustCompile(`^(kinds|prefix|types|right|rank_[1-9][0-9]*)$`),
}
