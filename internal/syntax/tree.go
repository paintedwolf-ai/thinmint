// Package syntax turns source into the common tree. It is the only package
// that sees the parser. docs/frontend.md describes the tree and the mappings.
package syntax

import (
	"cmp"
	"fmt"
	"iter"
	"math/bits"
	"strconv"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Span locates source text. Lines and columns start at 1, and columns count
// bytes. Start and End are byte offsets.
type Span struct{ Line, Column, Start, End int }

// Tree is one file. It is immutable and holds no parser state.
type Tree struct {
	path       string
	surface    *language.Surface
	source     string
	text       string // the attribute values, joined
	small      arrays[uint16]
	large      arrays[uint32]
	blocks     []spanBlock
	high       []byte // optional high four bits of each start and end, one byte per narrow node
	losses     int32
	moduleLoss Position
}

type width interface{ uint16 | uint32 }

// Only the selected width is populated. Names and text IDs share an index.
type arrays[T width] struct {
	origins []spanOrigin[T]
	nodes   []record[T]
	names   []uint8
	ids     []T
	ends    []T // cumulative byte ends of distinct nonempty values in Tree.text
}

func (t *Tree) count() int { return len(t.small.nodes) + len(t.large.nodes) }

// The records hold no pointers, so a large project costs the garbage collector
// a few arrays for each file.
type record[T width] struct {
	kind, part uint8
	parent     T
	start, end T
	after      T // first record beyond this subtree
	attr       T // first attribute of this node
}

// Node is a tree and an index. It is comparable and can be a map key.
type Node struct {
	tree *Tree
	at   int32
}

func (t *Tree) Path() string               { return t.path }
func (t *Tree) Surface() *language.Surface { return t.surface }
func (t *Tree) Root() Node                 { return Node{t, 0} }

// Position identifies a node within a single tree.
// Its zero value represents an absent node, distinct from the root.
type Position struct{ index int32 }

// Compare orders positions within one tree by preorder, independent of source spans.
func (p Position) Compare(q Position) int { return cmp.Compare(p.index, q.index) }

// Position returns the local position of n, or zero if n is absent or foreign.
func (t *Tree) Position(n Node) Position {
	if n.tree == nil || n.tree != t {
		return Position{}
	}
	return Position{n.at + 1}
}

// At returns the node at a position obtained from this tree.
func (t *Tree) At(pos Position) Node {
	if pos.index == 0 {
		return Node{}
	}
	return Node{t, pos.index - 1}
}

// Preorder visits the root and every descendant in child order.
func (t *Tree) Preorder() iter.Seq2[Position, Node] {
	return func(yield func(Position, Node) bool) {
		for i := range t.count() {
			n := Node{t, int32(i)}
			if !yield(t.Position(n), n) {
				return
			}
		}
	}
}

// Source returns the text of a span to show to a reader.
func (t *Tree) Source(s Span) string { return t.source[s.Start:s.End] }

// HasLoss reports whether any part of the file was unreadable.
func (t *Tree) HasLoss() bool { return t.losses != 0 }

// LossCount counts unreadable places without collecting their locations.
func (t *Tree) LossCount() int { return int(t.losses) }

// ModuleLoss is the first unreadable place outside a function body.
// A damaged signature or default argument still belongs to the module.
func (t *Tree) ModuleLoss() Node { return t.At(t.moduleLoss) }

// Losses returns the places the parser did not understand.
func (t *Tree) Losses() []Node {
	if !t.HasLoss() {
		return nil
	}
	out := make([]Node, 0, t.losses)
	for i := range t.count() {
		if n := (Node{t, int32(i)}); n.Kind() == Loss {
			out = append(out, n)
		}
	}
	return out
}

func (n Node) Valid() bool { return n.tree != nil }
func (n Node) Tree() *Tree { return n.tree }

func (n Node) Kind() Kind {
	if n.tree.small.nodes != nil {
		return kindNames[n.tree.small.nodes[n.at].kind]
	}
	return kindNames[n.tree.large.nodes[n.at].kind]
}

// IsElement distinguishes construction of an element from invocation of its tag.
func (n Node) IsElement() bool {
	return n.Valid() && n.Kind() == Call && n.Attr(AttrForm) == "element"
}

// Neighbors can share both the line and the difference between column and start.
type spanOrigin[T width] struct{ line, offset T }

// Each set bit starts a run. The first bit is always set and owns origin base.
const spanBlockSize = 32

type spanBlock struct{ base, mask uint32 }

func (t *Tree) originAt(i int32) int32 {
	if t.blocks == nil {
		return i
	}
	b := t.blocks[uint32(i)/spanBlockSize]
	// Count run starts through i, including i itself.
	prefix := b.mask << (spanBlockSize - 1 - uint32(i)%spanBlockSize)
	return int32(b.base) + int32(bits.OnesCount32(prefix)) - 1
}

func (a *arrays[T]) span(i, origin int32) Span {
	r, p := a.nodes[i], a.origins[origin]
	// Unsigned addition recovers the column even when start has extra high bits.
	return Span{int(p.line), int(p.offset + r.start), int(r.start), int(r.end)}
}

func (n Node) Span() Span {
	if n.tree.small.nodes != nil {
		s := n.tree.small.span(n.at, n.tree.originAt(n.at))
		if n.tree.high != nil {
			b := n.tree.high[n.at]
			s.Start |= int(b&15) << 16
			s.End |= int(b>>4) << 16
		}
		return s
	}
	return n.tree.large.span(n.at, n.tree.originAt(n.at))
}

// Parent is not Valid at the root.
func (n Node) Parent() Node {
	if n.at == 0 {
		return Node{}
	}
	if n.tree.small.nodes != nil {
		return Node{n.tree, int32(n.tree.small.nodes[n.at].parent)}
	}
	return Node{n.tree, int32(n.tree.large.nodes[n.at].parent)}
}

func (n Node) step() (int32, uint8) {
	if n.tree.small.nodes != nil {
		r := &n.tree.small.nodes[n.at]
		return int32(r.after), r.part
	}
	r := &n.tree.large.nodes[n.at]
	return int32(r.after), r.part
}

type siblings struct {
	child Node
	end   int32
}

func (n Node) children() siblings {
	end, _ := n.step()
	return siblings{Node{n.tree, n.at + 1}, end}
}

func (s siblings) more() bool { return s.child.at < s.end }

// Records are in preorder. Skip each child's subtree to find its sibling.
func (s *siblings) next() (Node, uint8) {
	child := s.child
	next, part := child.step()
	s.child.at = next
	return child, part
}

// Children returns every child in the order they are evaluated.
func (n Node) Children() []Node {
	count := 0
	for s := n.children(); s.more(); {
		s.next()
		count++
	}
	out := make([]Node, 0, count)
	for s := n.children(); s.more(); {
		child, _ := s.next()
		out = append(out, child)
	}
	return out
}

// All returns what a part holds, in order.
func (n Node) All(p Part) []Node {
	var out []Node
	for s := n.children(); s.more(); {
		child, part := s.next()
		if partNames[part] == p {
			out = append(out, child)
		}
	}
	return out
}

// One returns what a part holds. It is not Valid when the part is absent.
func (n Node) One(p Part) Node {
	for s := n.children(); s.more(); {
		child, part := s.next()
		if partNames[part] == p {
			return child
		}
	}
	return Node{}
}

// IterationTargets applies the binding convention for keyed collections.
// It does not establish that the source is one (e.g. a Go channel).
func (n Node) IterationTargets() (key, item Node) {
	target := n.One(PartTarget)
	if !target.Valid() {
		return
	}
	entry := target
	if entry.Kind() == Binding {
		entry = entry.One(PartTargets)
	}
	if entry.Valid() && entry.Kind() == Entry && entry.One(PartKey).Valid() {
		return entry.One(PartKey), entry.One(PartValue)
	}
	by := n.Attr(AttrBinds)
	if by == string(language.Key) || by == "" && n.Tree().Surface().Rules.LoopSingle == language.Key {
		return target, Node{}
	}
	return Node{}, target
}

// ElementType selects a collection's value type. Arrays list the element
// before their length, maps list the key before their value.
func (n Node) ElementType() Node {
	if n.Valid() {
		switch n.Attr(AttrForm) {
		case "list", "array":
			return n.One(PartArguments)
		case "map":
			if args := n.All(PartArguments); len(args) == 2 {
				return args[1]
			}
		}
	}
	return Node{}
}

// IsTypeSignature distinguishes methods described by a type expression from
// declarations in the enclosing scope, including overloads without bodies.
func (n Node) IsTypeSignature() bool {
	return n.Kind() == Function && !n.One(PartBody).Valid() && n.Parent().Valid() && n.Parent().Kind() == Type
}

// Parts returns the parts that hold something, in the order they are evaluated.
func (n Node) Parts() []Part {
	var out []Part
	for s := n.children(); s.more(); {
		_, part := s.next()
		if p := partNames[part]; len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	return out
}

func (n Node) attributes(yield func(string, string) bool) {
	if n.tree.small.nodes != nil {
		n.tree.small.attributes(n, yield)
	} else {
		n.tree.large.attributes(n, yield)
	}
}

func (a *arrays[T]) attributes(n Node, yield func(string, string) bool) {
	end := len(a.names)
	if next := int(n.at) + 1; next < len(a.nodes) {
		end = int(a.nodes[next].attr)
	}
	for i := int(a.nodes[n.at].attr); i < end; i++ {
		var start, stop T
		if id := a.ids[i]; id != 0 {
			if id > 1 {
				start = a.ends[id-2]
			}
			stop = a.ends[id-1]
		}
		if !yield(attrNames[a.names[i]], n.tree.text[start:stop]) {
			return
		}
	}
}

// Attributes prints the flags and attributes to show to a reader.
func (n Node) Attributes() string {
	var b strings.Builder
	for name, value := range n.attributes {
		b.WriteString(" " + name)
		if _, valued := shapes[n.Kind()].attrs[Attr(name)]; valued {
			fmt.Fprintf(&b, "=%q", value)
		}
	}
	return b.String()
}

func (n Node) lookup(name string) (string, bool) {
	for key, value := range n.attributes {
		if key == name {
			return value, true
		}
	}
	return "", false
}

// Attr returns an attribute's value, or "" when the source does not state it.
func (n Node) Attr(a Attr) string {
	v, _ := n.lookup(string(a))
	return v
}

// Has reports whether a flag or modifier is set.
func (n Node) Has(f Flag) bool {
	_, ok := n.lookup(string(f))
	return ok
}

// HasKeyName distinguishes a bare name from a computed key. The
// collection type decides whether a bare name labels a field.
func (n Node) HasKeyName() bool {
	key := n.One(PartKey)
	return key.Valid() && key.Kind() == Name && !n.Has(IsComputed)
}

// Name returns the text of a name, or the name of a declaration or pattern.
func (n Node) Name() string {
	if n.Kind() == Name {
		return n.Attr(AttrText)
	}
	return n.Attr(AttrName)
}

func (n Node) Label() string { return n.Attr(AttrLabel) }

// Ops returns the operators of an operator node, or the one of a compound
// assignment.
func (n Node) Ops() []Operator {
	var out []Operator
	for _, op := range strings.Fields(n.Attr(AttrOps) + n.Attr(AttrOp)) {
		out = append(out, Operator(op))
	}
	return out
}

// LiteralValue is a decoded literal. Value means nothing if it is not Complete.
type LiteralValue struct {
	Form, Value string
	Number      string // what kind of number, where the language has several
	Type        string // the type that the source states, as in 1L
	Complete    bool
}

func (n Node) Literal() LiteralValue {
	return LiteralValue{n.Attr(AttrForm), n.Attr(AttrValue), n.Attr(AttrNumber), n.Attr(AttrType), n.Has(IsComplete)}
}

// AsKey keeps typed map keys distinct. Where keys name members, use the
// same text as a property read. Leave other conversions unproved.
func (l LiteralValue) AsKey(members language.Choice) LiteralValue {
	if members != language.Yes || !l.Complete || l.Form == "text" {
		return l
	}
	switch l.Form {
	case "number":
		// A safe integer has an exact decimal spelling. Larger doubles and
		// fractions can use a different precision or exponent on conversion.
		n, err := strconv.ParseInt(l.Value, 10, 64)
		if err != nil || n <= -(1<<53) || n >= 1<<53 {
			return LiteralValue{}
		}
		l.Value = strconv.FormatInt(n, 10)
	case "bool":
	case "null":
		if l.Value == "" {
			l.Value = "null"
		}
	default:
		return LiteralValue{}
	}
	return LiteralValue{Form: "text", Value: l.Value, Complete: true}
}
