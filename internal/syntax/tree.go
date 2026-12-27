// Package syntax turns source into the common tree. It is the only package
// that sees the parser. docs/frontend.md describes the tree and the mappings.
package syntax

import (
	"fmt"
	"slices"
	"strings"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

// Span locates source text. Lines and columns start at 1, and columns count
// bytes. Start and End are byte offsets.
type Span struct{ Line, Column, Start, End int }

// Tree is one file. It is immutable and holds no parser state.
type Tree struct {
	path     string
	surface  *language.Surface
	source   string
	text     string // the attribute values, joined
	nodes    []record
	edges    []edge
	attrs    []attr
	hasLoss  bool
	comments []Span // in source order
}

// The records hold no pointers, so a large project costs the garbage collector
// a few arrays for each file.
type record struct {
	kind                     uint8
	parent                   int32
	line, column, start, end uint32
	edge, edgeEnd            uint32
	attr, attrEnd            uint32
}

type edge struct {
	part uint8
	node int32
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

// Comments returns the comments that end on the line above n and those directly
// above them, in order.
func (t *Tree) Comments(n Node) []string {
	var out []string
	line := n.Span().Line
	i, _ := slices.BinarySearchFunc(t.comments, n.Span().Start, func(s Span, start int) int { return s.Start - start })
	for i--; i >= 0; i-- {
		s := t.comments[i]
		text := strings.TrimRight(t.Source(s), "\r\n")
		if s.Line+strings.Count(text, "\n")+1 != line {
			break
		}
		out, line = append(out, text), s.Line
	}
	slices.Reverse(out)
	return out
}

func (n Node) Valid() bool     { return n.tree != nil }
func (n Node) Tree() *Tree     { return n.tree }
func (n Node) Kind() Kind      { return kindNames[n.record().kind] }
func (n Node) record() *record { return &n.tree.nodes[n.at] }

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

// Children returns every child in the order they are evaluated.
func (n Node) Children() []Node {
	r := n.record()
	out := make([]Node, 0, r.edgeEnd-r.edge)
	for _, e := range n.tree.edges[r.edge:r.edgeEnd] {
		out = append(out, Node{n.tree, e.node})
	}
	return out
}

// All returns what a part holds, in order.
func (n Node) All(p Part) []Node {
	var out []Node
	r := n.record()
	for _, e := range n.tree.edges[r.edge:r.edgeEnd] {
		if partNames[e.part] == p {
			out = append(out, Node{n.tree, e.node})
		}
	}
	return out
}

// One returns what a part holds. It is not Valid when the part is absent.
func (n Node) One(p Part) Node {
	r := n.record()
	for _, e := range n.tree.edges[r.edge:r.edgeEnd] {
		if partNames[e.part] == p {
			return Node{n.tree, e.node}
		}
	}
	return Node{}
}

// Parts returns the parts that hold something, in the order they are evaluated.
func (n Node) Parts() []Part {
	var out []Part
	r := n.record()
	for _, e := range n.tree.edges[r.edge:r.edgeEnd] {
		if p := partNames[e.part]; len(out) == 0 || out[len(out)-1] != p {
			out = append(out, p)
		}
	}
	return out
}

// Attributes prints the flags and attributes to show to a reader.
func (n Node) Attributes() string {
	var b strings.Builder
	r := n.record()
	for _, a := range n.tree.attrs[r.attr:r.attrEnd] {
		b.WriteString(" " + attrNames[a.name])
		if _, valued := shapes[n.Kind()].attrs[Attr(attrNames[a.name])]; valued {
			fmt.Fprintf(&b, "=%q", n.tree.text[a.start:a.end])
		}
	}
	return b.String()
}

func (n Node) lookup(name string) (string, bool) {
	r := n.record()
	for _, a := range n.tree.attrs[r.attr:r.attrEnd] {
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
