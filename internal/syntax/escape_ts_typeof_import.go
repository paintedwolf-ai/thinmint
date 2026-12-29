package syntax

import (
	"bytes"
	"slices"
)

// tsTypeofImport reads TypeScript/TSX calls whose type argument list starts
// with `typeof import("...")` (for example `importOriginal<typeof import("./api")>()`),
// where tree-sitter-typescript mis-parses `<typeof ...>` as a comparison.
// Only called after the initial parse reports an error; files without both
// `typeof` and `import` skip the scan immediately.
func tsTypeofImport(c *converter, it item, rest *rule) []*Draft {
	if c.top != nil && (c.grammar.name == "ts" || c.grammar.name == "tsx" || c.grammar.name == "typescript") {
		c.top = nil // only once
		if source := tsReplaceTypeofImportTypeArgs(it.node, c.source); source != nil {
			if again, err := c.parse(source); err == nil {
				for _, k := range it.kids {
					k.node.read = true
				}
				return c.convert(again)
			}
		}
		if it.node.IsError() {
			return c.convert(it)
		}
	}
	return c.plain(it, rest)
}

func tsReplaceTypeofImportTypeArgs(root *node, source []byte) []byte {
	if !root.HasError() || !bytes.Contains(source, []byte("typeof")) || !bytes.Contains(source, []byte("import")) {
		return nil
	}
	var out []byte
	n := len(source)
	for i := 0; i < n; i++ {
		ch := source[i]
		// Skip comments and string/template literals.
		if ch == '/' && i+1 < n && source[i+1] == '/' {
			for i += 2; i < n && source[i] != '\n'; i++ {
			}
			continue
		}
		if ch == '/' && i+1 < n && source[i+1] == '*' {
			for i += 2; i+1 < n && !(source[i] == '*' && source[i+1] == '/'); i++ {
			}
			i++
			continue
		}
		if ch == '"' || ch == '\'' || ch == '`' {
			i = tsSkipQuoted(source, i, ch)
			continue
		}
		if ch != '<' {
			continue
		}
		// Require `<` followed by optional whitespace + `typeof` + whitespace + `import` + optional whitespace + `(`.
		j := tsSkipSpace(source, i+1)
		typeStart := j
		if !tsMatchWord(source, j, "typeof") {
			continue
		}
		j = tsSkipSpace(source, j+len("typeof"))
		if !tsMatchWord(source, j, "import") {
			continue
		}
		j = tsSkipSpace(source, j+len("import"))
		if j >= n || source[j] != '(' {
			continue
		}
		closeParen := tsMatchBalanced(source, j, '(', ')')
		if closeParen < 0 {
			continue
		}
		typeEnd := closeParen + 1
		// Allow optional member chain like `.default` or `.foo.bar`.
		for {
			k := tsSkipSpace(source, typeEnd)
			if k >= n || source[k] != '.' {
				break
			}
			k = tsSkipSpace(source, k+1)
			idEnd := tsScanIdentEnd(source, k)
			if idEnd == k {
				break
			}
			typeEnd = idEnd
		}
		// Find matching `>` for the enclosing type argument list.
		gt := tsFindClosingAngle(source, typeEnd)
		if gt < 0 {
			continue
		}
		// Must be a call's type argument list: `>` followed by optional whitespace and `(`.
		after := tsSkipSpace(source, gt+1)
		if after >= n || source[after] != '(' {
			continue
		}
		if out == nil {
			out = slices.Clone(source)
		}
		// Equal-length placeholder keeps every byte offset, line, and column intact.
		for k := typeStart; k < typeEnd; k++ {
			out[k] = ' '
		}
		out[typeStart] = 'T'
		i = gt
	}
	return out
}

func tsSkipSpace(s []byte, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

func tsSkipQuoted(s []byte, i int, quote byte) int {
	for i++; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		if s[i] == quote {
			return i
		}
	}
	return len(s) - 1
}

func tsIsIdentChar(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9') || b == '_' || b == '$'
}

func tsScanIdentEnd(s []byte, i int) int {
	for i < len(s) && tsIsIdentChar(s[i]) {
		i++
	}
	return i
}

func tsMatchWord(s []byte, i int, word string) bool {
	end := i + len(word)
	if end > len(s) || string(s[i:end]) != word {
		return false
	}
	if end < len(s) && tsIsIdentChar(s[end]) {
		return false
	}
	return true
}

func tsMatchBalanced(s []byte, start int, open, closeCh byte) int {
	depth := 0
	for i := start; i < len(s); i++ {
		ch := s[i]
		if ch == '"' || ch == '\'' || ch == '`' {
			i = tsSkipQuoted(s, i, ch)
			continue
		}
		if ch == open {
			depth++
		} else if ch == closeCh {
			depth--
			if depth == 0 {
				return i
			}
		}
	}
	return -1
}

func tsFindClosingAngle(s []byte, start int) int {
	depth := 1
	for i := start; i < len(s); i++ {
		ch := s[i]
		switch ch {
		case '"', '\'', '`':
			i = tsSkipQuoted(s, i, ch)
		case '(', '[', '{':
			var closeCh byte
			switch ch {
			case '(':
				closeCh = ')'
			case '[':
				closeCh = ']'
			case '{':
				closeCh = '}'
			}
			end := tsMatchBalanced(s, i, ch, closeCh)
			if end < 0 {
				return -1
			}
			i = end
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				return i
			}
		case ';':
			return -1
		}
	}
	return -1
}
