package syntax

import (
	"bytes"
	"slices"
)

// tsTypeofImport reads TypeScript/TSX calls whose type argument list contains
// `typeof import("...")` (for example `importOriginal<typeof import("./api")>()`),
// where tree-sitter-typescript mis-parses `<typeof ...>` as a comparison.
// Only called after the initial parse reports an error; it reads the token
// sequence from the parsed tree itself (including inside ERROR nodes) and
// keeps the re-parse only when it strictly reduces the error count.
func tsTypeofImport(c *converter, it item, rest *rule) []*Draft {
	if c.top != nil && (c.grammar.name == "ts" || c.grammar.name == "tsx" || c.grammar.name == "typescript") {
		c.top = nil // only once
		if source := tsReplaceTypeofImportTypeArgs(it.node, c.source); source != nil {
			if again, err := c.parse(source); err == nil && countTreeErrors(again.node) < countTreeErrors(it.node) {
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

func countTreeErrors(n *node) int {
	if n == nil {
		return 0
	}
	total := 0
	if n.IsError() || n.IsMissing() {
		total++
	}
	for i := range n.ChildCount() {
		total += countTreeErrors(n.Child(i))
	}
	return total
}

func tsCollectTokens(n *node, out *[]*node) {
	if n == nil || n.IsExtra() {
		return
	}
	if kindName(n) == "string" || n.ChildCount() == 0 {
		*out = append(*out, n)
		return
	}
	for i := range n.ChildCount() {
		tsCollectTokens(n.Child(i), out)
	}
}

func tsConsumeString(toks []*node, i int) int {
	if i >= len(toks) {
		return -1
	}
	if kindName(toks[i]) == "string" {
		return i + 1
	}
	q := kindName(toks[i])
	if q != "\"" && q != "'" {
		return -1
	}
	j := i + 1
	if j < len(toks) && kindName(toks[j]) == "string_fragment" {
		j++
	}
	if j < len(toks) && kindName(toks[j]) == q {
		return j + 1
	}
	return -1
}

func tsReplaceTypeofImportTypeArgs(root *node, source []byte) []byte {
	if !root.HasError() || !bytes.Contains(source, []byte("typeof")) || !bytes.Contains(source, []byte("import")) {
		return nil
	}
	var toks []*node
	tsCollectTokens(root, &toks)
	var out []byte
	for i := 0; i+4 < len(toks); i++ {
		if k := kindName(toks[i]); k != "<" && k != "," {
			continue
		}
		if kindName(toks[i+1]) != "typeof" || kindName(toks[i+2]) != "import" || kindName(toks[i+3]) != "(" {
			continue
		}
		j := tsConsumeString(toks, i+4)
		if j < 0 || j >= len(toks) || kindName(toks[j]) != ")" {
			continue
		}
		end := toks[j].EndByte()
		j++
		for j+1 < len(toks) && kindName(toks[j]) == "." {
			nm := kindName(toks[j+1])
			if nm != "identifier" && nm != "property_identifier" {
				break
			}
			end = toks[j+1].EndByte()
			j += 2
		}
		start := toks[i+1].StartByte()
		if out == nil {
			out = slices.Clone(source)
		}
		for k := start; k < end; k++ {
			if out[k] != '\n' && out[k] != '\r' {
				out[k] = ' '
			}
		}
		out[start] = 'T'
		i = j - 1
	}
	return out
}
