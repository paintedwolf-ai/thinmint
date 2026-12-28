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

type builder[T width] struct {
	cursor spanCursor
	*arrays[T]
	tree *Tree
	text strings.Builder
	seen map[string]uint32 // one-based text IDs in build order
}

// Build makes a tree from drafts. A draft without the shape of its kind is an
// error. Handwritten drafts have no sizing pass and always use wide records.
func Build(path string, s *language.Surface, source string, root *Draft) (*Tree, error) {
	return (treeSize{seen: make(map[string]uint32)}).build(path, s, source, root)
}

const maxExtendedOffset = 1<<20 - 1

type spanCursor struct {
	line, offset int
	n            uint
}

func (c *spanCursor) next(s Span) bool {
	offset := s.Column - s.Start
	first := c.n%spanBlockSize == 0 || c.line != s.Line || c.offset != offset
	c.line, c.offset = s.Line, offset
	c.n++
	return first
}

type treeSize struct {
	cursor                spanCursor
	runs                  uint
	seen                  map[string]uint32
	nodes, attrs, payload uint
	coordinates, offsets  uint
}

// Every attribute needs a name and ID. Only distinct nonempty values need ends.
// Counts saturate beyond the parser limit.
func (size *treeSize) include(d *Draft) {
	size.nodes = min(size.nodes+1, math.MaxInt32+1)
	size.attrs = min(size.attrs+uint(len(d.Flags)), math.MaxInt32+1)
	size.attrs = min(size.attrs+uint(len(d.Attrs)), math.MaxInt32+1)
	size.coordinates |= uint(d.Span.Line | d.Span.Column)
	size.offsets |= uint(d.Span.Start | d.Span.End)
	for _, text := range d.Attrs {
		if _, found := size.seen[text]; text != "" && !found {
			if size.seen == nil {
				size.seen = make(map[string]uint32)
			}
			size.seen[text] = 0
			size.payload = min(size.payload+uint(len(text)), math.MaxInt32+1)
		}
	}
}

func (size treeSize) narrow() bool {
	return size.nodes != 0 && size.offsets <= maxExtendedOffset &&
		max(size.coordinates, size.nodes, size.attrs, size.payload) <= math.MaxUint16
}

func (size treeSize) reserve(b *parseBudget) bool {
	if size.narrow() {
		return (size.offsets <= math.MaxUint16 || b.reserve(size.nodes, 1)) &&
			reserveArrays[uint16](b, size)
	}
	return reserveArrays[uint32](b, size)
}

// Index runs only when their storage, including the index, beats direct access.
func coordinateSlots[T width](s treeSize) (origins, blocks uint) {
	if s.runs == 0 || s.runs >= s.nodes {
		return s.nodes, 0
	}
	blocks = (s.nodes + spanBlockSize - 1) / spanBlockSize
	if uint64(s.nodes-s.runs)*uint64(unsafe.Sizeof(spanOrigin[T]{})) <= uint64(blocks)*uint64(unsafe.Sizeof(spanBlock{})) {
		return s.nodes, 0
	}
	return s.runs, blocks
}

func reserveArrays[T width](b *parseBudget, size treeSize) bool {
	origins, blocks := coordinateSlots[T](size)
	return b.reserve(origins, unsafe.Sizeof(spanOrigin[T]{})) &&
		b.reserve(blocks, unsafe.Sizeof(spanBlock{})) &&
		b.reserve(size.payload, 1) &&
		b.reserve(size.nodes, unsafe.Sizeof(record[T]{})) &&
		b.reserve(size.attrs, 1+unsafe.Sizeof(T(0))) &&
		b.reserve(uint(len(size.seen)), unsafe.Sizeof(T(0)))
}

func (size treeSize) build(path string, s *language.Surface, source string, root *Draft) (*Tree, error) {
	if len(source) > math.MaxInt32 {
		return nil, fmt.Errorf("%s: the file is too large", path)
	}
	t := &Tree{path: path, surface: s, source: source}
	var err error
	if size.narrow() {
		if size.offsets > math.MaxUint16 {
			t.high = make([]byte, size.nodes)
		}
		err = t.small.build(t, size, root)
	} else {
		err = t.large.build(t, size, root)
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return t, nil
}

func (a *arrays[T]) build(t *Tree, size treeSize, root *Draft) error {
	if size.nodes > 0 {
		origins, blocks := coordinateSlots[T](size)
		a.origins = make([]spanOrigin[T], 0, origins)
		if blocks > 0 {
			t.blocks = make([]spanBlock, blocks)
		}
		a.nodes = make([]record[T], 0, size.nodes)
		a.names = make([]uint8, 0, size.attrs)
		a.ids = make([]T, 0, size.attrs)
		a.ends = make([]T, 0, len(size.seen))
	}
	b := builder[T]{arrays: a, tree: t, seen: size.seen}
	b.text.Grow(int(size.payload))
	if err := b.add(root, 0, 0, false); err != nil {
		return err
	}
	t.text = b.text.String()
	return nil
}

func (b *builder[T]) add(d *Draft, parent T, part uint8, inBody bool) error {
	if err := d.check(); err != nil {
		return fmt.Errorf("line %d: %w", d.Span.Line, err)
	}
	limit := uint64(^T(0))
	offsetLimit := limit
	if b.tree.high != nil {
		offsetLimit = maxExtendedOffset
	}
	if uint64(len(b.nodes)) >= min(limit, math.MaxInt32) || uint64(d.Span.Line|d.Span.Column) > limit ||
		uint64(d.Span.Start|d.Span.End) > offsetLimit {
		return fmt.Errorf("syntax tree exceeds its record width")
	}
	if d.Kind == Loss {
		b.tree.losses++
		if !inBody && b.tree.moduleLoss == (Position{}) {
			b.tree.moduleLoss = Position{int32(len(b.nodes)) + 1}
		}
	}
	at := T(len(b.nodes))
	if b.tree.blocks == nil || b.cursor.next(d.Span) {
		if b.tree.blocks != nil {
			h := &b.tree.blocks[at/spanBlockSize]
			if at%spanBlockSize == 0 {
				h.base = uint32(len(b.origins))
			}
			h.mask |= 1 << (at % spanBlockSize)
		}
		b.origins = append(b.origins, spanOrigin[T]{T(d.Span.Line), T(d.Span.Column - d.Span.Start)})
	}
	if b.tree.high != nil {
		b.tree.high[at] = byte(d.Span.Start>>16) | byte(d.Span.End>>16)<<4
	}
	r := record[T]{
		kind: number(kindNames, d.Kind), part: part, parent: parent,
		start: T(d.Span.Start), end: T(d.Span.End),
		attr: T(len(b.names)),
	}
	for _, f := range slices.Compact(slices.Sorted(slices.Values(d.Flags))) {
		if err := b.attribute(string(f), ""); err != nil {
			return err
		}
	}
	for _, a := range slices.Sorted(maps.Keys(d.Attrs)) {
		if err := b.attribute(string(a), d.Attrs[a]); err != nil {
			return err
		}
	}
	b.nodes = append(b.nodes, r)
	for _, p := range shapes[d.Kind].parts {
		for _, child := range d.Parts[p.name] {
			if err := b.add(child, at, number(partNames, p.name), inBody || d.Kind == Function && p.name == PartBody); err != nil {
				return err
			}
		}
	}
	b.nodes[at].after = T(len(b.nodes))
	return nil
}

func (b *builder[T]) attribute(name, text string) error {
	limit := uint64(^T(0))
	if uint64(len(b.names)) >= limit {
		return fmt.Errorf("attribute count exceeds its record width")
	}
	id := b.seen[text]
	if text != "" && id == 0 {
		if uint64(len(text))+uint64(b.text.Len()) > limit {
			return fmt.Errorf("attribute text exceeds its record width")
		}
		b.text.WriteString(text)
		b.ends = append(b.ends, T(b.text.Len()))
		id = uint32(len(b.ends))
		b.seen[text] = id
	}
	b.names = append(b.names, number(attrNames, name))
	b.ids = append(b.ids, T(id))
	return nil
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
