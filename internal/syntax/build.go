package syntax

import (
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Draft is a node under construction. The converter and trees made by hand both
// become a Tree through Build.
type Draft struct {
	Kind  Kind
	Span  Span
	Flags []Flag
	Attrs map[Attr]string
	Parts map[Part][]*Draft

	whole string // for an opaque node, why Inside accounts for all of its source
}

// These tables turn names into the small numbers a Tree stores.
var (
	kindNames = slices.Sorted(maps.Keys(shapes))
	partNames = namesOf(func(s shape) (out []Part) {
		for _, p := range s.parts {
			out = append(out, p.name)
		}
		return out
	})
	attrNames = namesOf(func(s shape) (out []string) {
		for _, f := range s.flags {
			out = append(out, string(f))
		}
		for a := range s.attrs {
			out = append(out, string(a))
		}
		return out
	})
)

func namesOf[T ~string](of func(shape) []T) []T {
	var out []T
	for _, s := range shapes {
		out = append(out, of(s)...)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func number[T ~string](names []T, name T) uint8 {
	i, _ := slices.BinarySearch(names, name)
	return uint8(i)
}

type builder struct {
	tree *Tree
	text strings.Builder
	seen map[string]uint32 // where a text starts
}

// Build makes a tree from drafts. A draft without the shape of its kind is an
// error.
func Build(path string, s *language.Surface, source string, root *Draft) (*Tree, error) {
	return (treeSize{}).build(path, s, source, root)
}

// settle visits each surviving draft once. Each non-root draft has one
// incoming edge. Duplicate flags can only decrease the attribute count.
type treeSize struct{ nodes, attrs uint }

func (size treeSize) reserve(b *parseBudget) bool {
	return b.reserve(size.nodes, unsafe.Sizeof(record{})) &&
		b.reserve(size.nodes-1, unsafe.Sizeof(edge{})) &&
		b.reserve(size.attrs, unsafe.Sizeof(attr{}))
}

func (size treeSize) build(path string, s *language.Surface, source string, root *Draft) (*Tree, error) {
	if len(source) > math.MaxInt32 {
		return nil, fmt.Errorf("%s: the file is too large", path)
	}
	b := &builder{tree: &Tree{path: path, surface: s, source: source}, seen: map[string]uint32{}}
	if size.nodes > 0 {
		b.tree.nodes = make([]record, 0, size.nodes)
		b.tree.edges = make([]edge, 0, size.nodes-1)
		b.tree.attrs = make([]attr, 0, size.attrs)
	}
	if _, err := b.add(root, -1); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	b.tree.text = b.text.String()
	return b.tree, nil
}

func (b *builder) add(d *Draft, parent int32) (int32, error) {
	if err := d.check(); err != nil {
		return 0, fmt.Errorf("line %d: %w", d.Span.Line, err)
	}
	t := b.tree
	if d.Kind == Loss {
		t.hasLoss = true
	}
	at := int32(len(t.nodes))
	r := record{
		kind: number(kindNames, d.Kind), parent: parent,
		line: uint32(d.Span.Line), column: uint32(d.Span.Column), start: uint32(d.Span.Start), end: uint32(d.Span.End),
		attr: uint32(len(t.attrs)),
	}
	for _, f := range slices.Compact(slices.Sorted(slices.Values(d.Flags))) {
		t.attrs = append(t.attrs, attr{name: number(attrNames, string(f))})
	}
	for _, a := range slices.Sorted(maps.Keys(d.Attrs)) {
		start, end := b.intern(d.Attrs[a])
		t.attrs = append(t.attrs, attr{number(attrNames, string(a)), start, end})
	}
	r.attrEnd = uint32(len(t.attrs))
	t.nodes = append(t.nodes, r)
	var edges []edge
	for _, p := range shapes[d.Kind].parts {
		for _, child := range d.Parts[p.name] {
			c, err := b.add(child, at)
			if err != nil {
				return 0, err
			}
			edges = append(edges, edge{number(partNames, p.name), c})
		}
	}
	t.nodes[at].edge = uint32(len(t.edges))
	t.edges = append(t.edges, edges...)
	t.nodes[at].edgeEnd = uint32(len(t.edges))
	return at, nil
}

func (b *builder) intern(text string) (start, end uint32) {
	start, ok := b.seen[text]
	if !ok {
		start = uint32(b.text.Len())
		b.text.WriteString(text)
		b.seen[text] = start
	}
	return start, start + uint32(len(text))
}

// conditional reports whether the build decides which arm of d exists.
func (d *Draft) conditional() bool { return d.Kind == Branch && d.Attrs[AttrDecided] == "build" }

func (d *Draft) check() error {
	s, ok := shapes[d.Kind]
	if !ok {
		return fmt.Errorf("there is no kind %q", d.Kind)
	}
	for _, f := range d.Flags {
		if !slices.Contains(s.flags, f) {
			return fmt.Errorf("%s has no flag %q", d.Kind, f)
		}
	}
	for a, v := range d.Attrs {
		if !s.accepts(a, v) {
			return fmt.Errorf("%s does not take %s %q", d.Kind, a, v)
		}
	}
	for name, children := range d.Parts {
		p, ok := s.part(name)
		if !ok {
			return fmt.Errorf("%s has no part %q", d.Kind, name)
		}
		if !p.many && len(children) > 1 {
			return fmt.Errorf("%s takes one %s and has %d", d.Kind, name, len(children))
		}
		for _, c := range children {
			if !p.takes(c) {
				return fmt.Errorf("%s takes a %s in %s and not a %s", d.Kind, p.kind, name, c.Kind)
			}
		}
	}
	for _, p := range s.parts {
		if p.required && len(d.Parts[p.name]) == 0 {
			return fmt.Errorf("%s needs %s", d.Kind, p.name)
		}
	}
	return nil
}
