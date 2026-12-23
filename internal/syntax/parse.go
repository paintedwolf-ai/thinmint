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
	return guarded(path, func() (*Tree, error) { return parse(path, s, src) })
}

// guarded turns a panic into the error of its file, so that one file cannot end
// the scan of the others.
func guarded(path string, read func() (*Tree, error)) (t *Tree, err error) {
	defer func() {
		if r := recover(); r != nil {
			t, err = nil, fmt.Errorf("%s: reading this file failed inside the scanner: %v", path, r)
		}
	}()
	return read()
}

func parse(path string, s *language.Surface, src []byte) (*Tree, error) {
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
	c, err := m.converter(path, src)
	if err != nil {
		return nil, err
	}
	defer c.close()
	return c.tree(s)
}

func (m *mapping) converter(path string, src []byte) (*converter, error) {
	if len(src) > math.MaxInt32 {
		return nil, fmt.Errorf("%s: the file is too large", path)
	}
	left := leastWork + workPerByte*len(src)
	c := &converter{mapping: m, path: path, source: src, left: &left, parser: ts.NewParser(), blocks: spare.Get().(*blocks)}
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		c.close()
		return nil, err
	}
	for _, x := range c.kinds[m.grammar.root].Cases {
		if x.Escape != "" && slices.ContainsFunc(x.When, func(t *test) bool { return slices.Contains(t.Kind, "ERROR") }) {
			c.top = x
		}
	}
	return c, nil
}

func (c *converter) close() {
	c.parser.Close()
	c.blocks.release()
}

func (c *converter) tree(s *language.Surface) (*Tree, error) {
	source := c.source
	root, err := c.parse(source)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.path, err)
	}
	c.root = root.node
	out := c.convert(root)
	if len(out) != 1 || out[0].Kind != Module {
		out = []*Draft{{Kind: Module, Span: spanOf(root), Parts: map[Part][]*Draft{PartItems: out}}}
	}
	trim(out[0], 1)
	join(out[0])
	settle(out[0])
	t, err := Build(c.path, s, string(source), out[0])
	if err != nil {
		return nil, err
	}
	t.comments = c.comments(c.root)
	return t, nil
}

// comments returns the trivia that can stand anywhere, in source order.
func (c *converter) comments(root *node) []Span {
	var out []Span
	comment := false
	for n := root; n != nil; n = n.after(root, !comment) {
		r := c.kinds[kindName(n)]
		if comment = n.IsExtra() && r != nil && r.Transparent == "none"; comment {
			out = append(out, n.span())
		}
	}
	return out
}
