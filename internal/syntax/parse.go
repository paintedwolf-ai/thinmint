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
	return NewStorage(StorageLimit).Parse(path, s, src)
}

func (storage *Storage) Parse(path string, s *language.Surface, src []byte) (*Tree, error) {
	budget := &parseBudget{bytes: arrayLimit, storage: storage}
	t, err := guarded(path, func() (*Tree, error) { return parse(path, s, src, budget) })
	if budget.refused {
		return nil, fmt.Errorf("%s: %w (%d MiB)", path, ErrArrayLimit, arrayLimit>>20)
	}
	return t, err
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

func parse(path string, s *language.Surface, src []byte, budget *parseBudget) (*Tree, error) {
	load, ok := mappings[s.Name+".yaml"]
	if !ok {
		return nil, fmt.Errorf("there is no mapping for %s", s.DisplayName)
	}
	m, err := load()
	if err != nil {
		return nil, err
	}
	return m.parse(path, s, src, budget)
}

func (m *mapping) parse(path string, s *language.Surface, src []byte, budget *parseBudget) (*Tree, error) {
	if len(src) > math.MaxInt32 {
		return nil, fmt.Errorf("%s: the file is too large", path)
	}
	budget.work = leastWork + workPerByte*len(src)
	c := &converter{mapping: m, path: path, source: src, budget: budget, parser: ts.NewParser()}
	defer c.parser.Close()
	if err := c.parser.SetLanguage(m.grammar.language); err != nil {
		return nil, err
	}
	for _, x := range c.kinds[m.grammar.root].Cases {
		if x.Escape != "" && slices.ContainsFunc(x.When, func(t *test) bool { return slices.Contains(t.Kind, "ERROR") }) {
			c.top = x
		}
	}
	root, err := c.parse(src)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.root = root.node
	out := c.convert(root)
	if budget.refused {
		return nil, ErrArrayLimit
	}
	if len(out) != 1 || out[0].Kind != Module {
		out = []*Draft{{Kind: Module, Span: spanOf(root), Parts: map[Part][]*Draft{PartItems: out}}}
	}
	trim(out[0], 1)
	normalize(out[0])
	var size treeSize
	size.settle(out[0])
	before := budget.bytes
	if !size.reserve(budget) {
		return nil, ErrArrayLimit
	}
	if budget.storage != nil {
		if err := budget.storage.Reserve(uint64(before-budget.bytes) + uint64(len(src))); err != nil {
			return nil, err
		}
	}
	t, err := size.build(path, s, string(src), out[0])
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
