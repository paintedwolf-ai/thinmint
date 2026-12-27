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
	*arrays[T]
	tree *Tree
	text strings.Builder
	seen map[string]uint32 // where a text starts
}

// Build makes a tree from drafts. A draft without the shape of its kind is an
// error. Handwritten drafts have no sizing pass and always use wide records.
func Build(path string, s *language.Surface, source string, root *Draft) (*Tree, error) {
	return (treeSize{seen: make(map[string]uint32)}).build(path, s, source, root)
}

// Sizing marks each distinct string once. The ordered build replaces
// the marker with its byte offset after storage is reserved.
const unplaced = math.MaxUint32

type treeSize struct {
	seen               map[string]uint32
	payload            uint
	nodes, attrs, text uint
	wideSpan           bool
}

// settle visits each surviving draft once. Counts saturate beyond the parser
// limit. Use all occurrences for width and interned bytes for storage.
func (size *treeSize) include(d *Draft) {
	size.nodes = min(size.nodes+1, math.MaxInt32+1)
	size.attrs = min(size.attrs+uint(len(d.Flags)), math.MaxInt32+1)
	size.attrs = min(size.attrs+uint(len(d.Attrs)), math.MaxInt32+1)
	size.wideSpan = size.wideSpan || !d.Span.fits(math.MaxUint16)
	for _, text := range d.Attrs {
		size.text = min(size.text+uint(len(text)), math.MaxUint16+1)
		if _, found := size.seen[text]; !found {
			if size.seen == nil {
				size.seen = make(map[string]uint32)
			}
			size.seen[text] = unplaced
			size.payload = min(size.payload+uint(len(text)), math.MaxInt32+1)
		}
	}
}

func (s Span) fits(limit uint64) bool {
	return uint64(s.Line|s.Column|s.Start|s.End) <= limit
}

func (size treeSize) narrow() bool {
	return size.nodes != 0 && !size.wideSpan && max(size.nodes, size.attrs, size.text) <= math.MaxUint16
}

func (size treeSize) reserve(b *parseBudget) bool {
	if !b.reserve(size.payload, 1) {
		return false
	}
	if size.narrow() {
		return b.reserve(size.nodes, unsafe.Sizeof(record[uint16]{})) &&
			b.reserve(size.attrs, unsafe.Sizeof(attr[uint16]{}))
	}
	return b.reserve(size.nodes, unsafe.Sizeof(record[uint32]{})) &&
		b.reserve(size.attrs, unsafe.Sizeof(attr[uint32]{}))
}

func (size treeSize) build(path string, s *language.Surface, source string, root *Draft) (*Tree, error) {
	if len(source) > math.MaxInt32 {
		return nil, fmt.Errorf("%s: the file is too large", path)
	}
	t := &Tree{path: path, surface: s, source: source}
	var err error
	if size.narrow() {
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
		a.nodes = make([]record[T], 0, size.nodes)
		a.attrs = make([]attr[T], 0, size.attrs)
	}
	b := builder[T]{arrays: a, tree: t, seen: size.seen}
	b.text.Grow(int(size.payload))
	if err := b.add(root, 0, 0); err != nil {
		return err
	}
	t.text = b.text.String()
	return nil
}

func (b *builder[T]) add(d *Draft, parent T, part uint8) error {
	if err := d.check(); err != nil {
		return fmt.Errorf("line %d: %w", d.Span.Line, err)
	}
	limit := uint64(^T(0))
	if uint64(len(b.nodes)) >= min(limit, math.MaxInt32) || !d.Span.fits(limit) {
		return fmt.Errorf("syntax tree exceeds its record width")
	}
	if d.Kind == Loss {
		b.tree.hasLoss = true
	}
	at := T(len(b.nodes))
	r := record[T]{
		kind: number(kindNames, d.Kind), part: part, parent: parent,
		line: T(d.Span.Line), column: T(d.Span.Column), start: T(d.Span.Start), end: T(d.Span.End),
		attr: T(len(b.attrs)),
	}
	for _, f := range slices.Compact(slices.Sorted(slices.Values(d.Flags))) {
		b.attrs = append(b.attrs, attr[T]{name: number(attrNames, string(f))})
	}
	for _, a := range slices.Sorted(maps.Keys(d.Attrs)) {
		text := d.Attrs[a]
		start, ok := b.seen[text]
		if !ok || start == unplaced {
			if uint64(len(text))+uint64(b.text.Len()) > limit {
				return fmt.Errorf("attribute text exceeds its record width")
			}
			start = uint32(b.text.Len())
			b.text.WriteString(text)
			b.seen[text] = start
		}
		b.attrs = append(b.attrs, attr[T]{number(attrNames, string(a)), T(start), T(start) + T(len(text))})
	}
	if uint64(len(b.attrs)) > limit {
		return fmt.Errorf("attribute count exceeds its record width")
	}
	b.nodes = append(b.nodes, r)
	for _, p := range shapes[d.Kind].parts {
		for _, child := range d.Parts[p.name] {
			if err := b.add(child, at, number(partNames, p.name)); err != nil {
				return err
			}
		}
	}
	b.nodes[at].after = T(len(b.nodes))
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
