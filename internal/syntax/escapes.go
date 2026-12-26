package syntax

// escape is code for a construct of one language that no other shares. It gets
// the entry's last case, which reads the node as if the construct were absent.
// It reads a child by converting it or by marking it read, as a rule does. An
// opaque node that it makes is not complete unless it sets whole.
type escape func(c *converter, it item, rest *rule) []*Draft

// escapeNamed returns nil for a name that is not registered here. Each is
// described under Named escapes in docs/frontend.md.
func escapeNamed(name string) escape {
	return map[string]escape{
		"cpp_macro_body":    cppMacroBody,
		"go_build_line":     goBuildLine,
		"go_new_value":      goNewValue,
		"rust_token_tree":   rustTokenTree,
		"php_doc_tag":       phpDocTag,
		"python_parameters": pythonParameters,
		"python_spread":     pythonSpread,
	}[name]
}
