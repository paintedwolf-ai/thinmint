// Package syntax turns source into the common tree. It is the only package
// that sees the parser. docs/frontend.md describes the tree and the mappings.
package syntax

import (
	"fmt"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Span locates source text. Lines and columns start at 1, and columns count
// bytes. Start and End are byte offsets.
type Span struct{ Line, Column, Start, End int }

// Tree is one file. It is immutable and holds no parser state.
type Tree struct {
	path    string
	surface *language.Surface
	source  string
	text    string // the attribute values, joined
	nodes   []record
	attrs   []attr
	hasLoss bool
}

// The records hold no pointers, so a large project costs the garbage collector
// a few arrays for each file.
type record struct {
	kind, part               uint8
	parent                   int32
	line, column, start, end uint32
	after                    int32  // first record beyond this subtree
	attr                     uint32 // first attribute of this node
}

type attr struct {
	name       uint8
	start, end uint32
}

// Node is a tree and an index. It is comparable and can be a map key.
type Node struct {
	tree *Tree
	at   int32
}

func (t *Tree) Path() string               { return t.path }
func (t *Tree) Surface() *language.Surface { return t.surface }
func (t *Tree) Root() Node                 { return Node{t, 0} }

// Source returns the text of a span to show to a reader.
func (t *Tree) Source(s Span) string { return t.source[s.Start:s.End] }

// HasLoss reports whether any part of the file was unreadable.
func (t *Tree) HasLoss() bool { return t.hasLoss }

// Losses returns the places the parser did not understand.
func (t *Tree) Losses() []Node {
	if !t.hasLoss {
		return nil
	}
	var out []Node
	for i := range t.nodes {
		if n := (Node{t, int32(i)}); n.Kind() == Loss {
			out = append(out, n)
		}
	}
	return out
}

func (n Node) Valid() bool     { return n.tree != nil }
func (n Node) Tree() *Tree     { return n.tree }
func (n Node) Kind() Kind      { return kindNames[n.record().kind] }
func (n Node) record() *record { return &n.tree.nodes[n.at] }

// IsElement distinguishes construction of an element from invocation of its tag.
func (n Node) IsElement() bool {
	return n.Valid() && n.Kind() == Call && n.Attr(AttrForm) == "element"
}

func (n Node) Span() Span {
	r := n.record()
	return Span{int(r.line), int(r.column), int(r.start), int(r.end)}
}

// Parent is not Valid at the root.
func (n Node) Parent() Node {
	if p := n.record().parent; p >= 0 {
		return Node{n.tree, p}
	}
	return Node{}
}

// Records are in preorder. Skip each child's subtree to find its sibling.
func (n Node) children(yield func(Node) bool) {
	for i, end := n.at+1, n.record().after; i < end; i = n.tree.nodes[i].after {
		if !yield(Node{n.tree, i}) {
			return
		}
	}
}

// Children returns every child in the order they are evaluated.
func (n Node) Children() []Node {
	count := 0
	for range n.children {
		count++
	}
	out := make([]Node, 0, count)
	for child := range n.children {
		out = append(out, child)
	}
	return out
}

// All returns what a part holds, in order.
func (n Node) All(p Part) []Node {
	var out []Node
	for child := range n.children {
		if partNames[child.record().part] == p {
			out = append(out, child)
		}
	}
	return out
}

// One returns what a part holds. It is not Valid when the part is absent.
func (n Node) One(p Part) Node {
	for child := range n.children {
		if partNames[child.record().part] == p {
			return child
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
	for child := range n.children {
		if p := partNames[child.record().part]; len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	return out
}

func (n Node) attributes() []attr {
	end := uint32(len(n.tree.attrs))
	if next := int(n.at) + 1; next < len(n.tree.nodes) {
		end = n.tree.nodes[next].attr
	}
	return n.tree.attrs[n.record().attr:end]
}

// Attributes prints the flags and attributes to show to a reader.
func (n Node) Attributes() string {
	var b strings.Builder
	for _, a := range n.attributes() {
		b.WriteString(" " + attrNames[a.name])
		if _, valued := shapes[n.Kind()].attrs[Attr(attrNames[a.name])]; valued {
			fmt.Fprintf(&b, "=%q", n.tree.text[a.start:a.end])
		}
	}
	return b.String()
}

func (n Node) lookup(name string) (string, bool) {
	for _, a := range n.attributes() {
		if attrNames[a.name] == name {
			return n.tree.text[a.start:a.end], true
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
