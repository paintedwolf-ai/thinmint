package syntax

import (
	"fmt"
	"math"

	ts "github.com/tree-sitter/go-tree-sitter"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Parse reads a file into the common tree. Source that does not parse gives a
// tree with losses and no error.
func Parse(path string, s *language.Surface, src []byte) (*Tree, error) {
	load, ok := mappings[s.Name+".yaml"]
	if !ok {
		return nil, fmt.Errorf("there is no mapping for %s", s.DisplayName)
	}
	m, err := load()
	if err != nil {
		return nil, err
	}
	return m.parse(path, s, src)
}

func (m *mapping) parse(path string, s *language.Surface, src []byte) (*Tree, error) {
	if len(src) > math.MaxInt32 {
		return nil, fmt.Errorf("%s: the file is too large", path)
	}
	c := &converter{mapping: m, source: src, parser: ts.NewParser()}
	defer c.parser.Close()
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		return nil, err
	}
	root, err := c.parse(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := c.convert(root)
	if len(out) != 1 || out[0].Kind != Module {
		out = []*Draft{{Kind: Module, Span: spanOf(root), Parts: map[Part][]*Draft{PartItems: out}}}
	}
	trim(out[0], 1)
	join(out[0])
	settle(out[0])
	t, err := Build(path, s, string(src), out[0])
	if err != nil {
		return nil, err
	}
	t.comments = c.comments(root.node)
	return t, nil
}

// comments returns the trivia that can stand anywhere, in source order. It loops,
// because the grammar's tree can be deeper than a stack allows.
func (c *converter) comments(root *node) []Span {
	var out []Span
	for n := root; n != nil; {
		r := c.kinds[kindName(n)]
		comment := n.IsExtra() && r != nil && r.Transparent == "none"
		if comment {
			out = append(out, n.span())
		}
		if !comment && len(n.kids) > 0 {
			n = n.kids[0].node
			continue
		}
		for n != nil && (n.parent == nil || int(n.place)+1 == len(n.parent.kids)) {
			n = n.parent
		}
		if n != nil {
			n = n.parent.kids[n.place+1].node
		}
	}
	return out
}
