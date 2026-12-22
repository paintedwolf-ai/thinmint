package syntax

import (
	"fmt"
	"math"
	"slices"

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
	left := leastWork + workPerByte*len(src)
	c := &converter{mapping: m, path: path, source: src, left: &left, parser: ts.NewParser(), read: map[uintptr]bool{}, chained: map[uintptr]bool{}, tights: map[uintptr]tight{}, passed: map[uintptr]bool{}, claimed: map[uintptr]uintptr{}, listed: map[uintptr]bool{}}
	defer func() {
		for _, t := range c.trees {
			t.Close()
		}
		c.parser.Close()
	}()
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		return nil, err
	}
	empty := c.parser.Parse(nil, nil)
	c.root = empty.RootNode().Kind()
	empty.Close()
	for _, x := range c.kinds[c.root].Cases {
		if x.Escape != "" && slices.ContainsFunc(x.When, func(t *test) bool { return slices.Contains(t.Kind, "ERROR") }) {
			c.top = x
		}
	}
	root, err := c.parse(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	out := c.convert(root)
	if len(out) != 1 || out[0].Kind != Module {
		out = []*Draft{{Kind: Module, Span: spanOf(root), Parts: map[Part][]*Draft{PartItems: out}}}
	}
	join(out[0])
	settle(out[0])
	t, err := Build(path, s, string(src), out[0])
	if err != nil {
		return nil, err
	}
	t.comments = c.comments(root.node, nil)
	return t, nil
}

// comments returns the trivia that can stand anywhere, in source order.
func (c *converter) comments(n *ts.Node, out []Span) []Span {
	if r := c.kinds[kindName(n)]; n.IsExtra() && r != nil && r.Transparent == "none" {
		return append(out, spanOf(item{node: n}))
	}
	for i := range n.ChildCount() {
		out = c.comments(n.Child(i), out)
	}
	return out
}
