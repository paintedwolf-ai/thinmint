package syntax

import (
	"errors"
	"slices"
	"sync"

	ts "github.com/tree-sitter/go-tree-sitter"
)

// node is a grammar node. Every question to the parser is a call into C, some
// of which walk all children, so a parsed file is copied once and then read
// without the parser.
type node struct {
	symbol               *symbol
	parent               *node
	kids                 []kid
	start, end           uint32
	line, column         uint32 // from 0
	place, count         int32  // where it is among the children of parent, and how many it has
	depth                int32
	last                 int32 // the place of the last sibling that this one takes
	reach                int32 // the last place that it or one that it takes has taken
	extra, err, missing  bool
	read, passed, listed bool            // see converter
	claimed              *node           // the sibling that takes this node
	bodies               map[*node]*node // of a root: see heredocBody
	operand              *node           // see ranks.skip
	operandRank          int8
}

// kid is a child with the name of its field.
type kid struct {
	node  *node
	field string
}

// symbol is what the grammar says of all nodes of one kind.
type symbol struct {
	kind  string
	name  string // as mappings write it, with quotes for a token
	named bool
}

const errorKind = "ERROR"

func newSymbol(kind string, named bool) symbol {
	if named {
		return symbol{kind, kind, true}
	}
	return symbol{kind, "'" + kind + "'", false}
}

func (n *node) Kind() string           { return n.symbol.kind }
func (n *node) IsNamed() bool          { return n.symbol.named }
func (n *node) IsExtra() bool          { return n.extra }
func (n *node) IsError() bool          { return n.symbol.kind == errorKind }
func (n *node) IsMissing() bool        { return n.missing }
func (n *node) HasError() bool         { return n.err }
func (n *node) Parent() *node          { return n.parent }
func (n *node) StartByte() uint        { return uint(n.start) }
func (n *node) EndByte() uint          { return uint(n.end) }
func (n *node) ByteRange() (_, _ uint) { return uint(n.start), uint(n.end) }
func (n *node) ChildCount() uint       { return uint(len(n.kids)) }

func (n *node) Child(i uint) *node {
	if i >= uint(len(n.kids)) {
		return nil
	}
	return n.kids[i].node
}

func (n *node) NamedChild(i uint) *node {
	for _, k := range n.kids {
		if !k.node.IsNamed() {
			continue
		}
		if i == 0 {
			return k.node
		}
		i--
	}
	return nil
}

func (n *node) NamedChildCount() uint {
	count := uint(0)
	for _, k := range n.kids {
		if k.node.IsNamed() {
			count++
		}
	}
	return count
}

func (n *node) NextSibling() *node {
	if n.parent == nil {
		return nil
	}
	return n.parent.Child(uint(n.place) + 1)
}

func (n *node) PrevSibling() *node {
	if n.parent == nil || n.place == 0 {
		return nil
	}
	return n.parent.kids[n.place-1].node
}

// after is the node that follows n in source order within root, or within n if
// inside is set. Going through a tree this way takes no stack.
func (n *node) after(root *node, inside bool) *node {
	if inside && len(n.kids) > 0 {
		return n.kids[0].node
	}
	for ; n != root; n = n.parent {
		if next := n.NextSibling(); next != nil {
			return next
		}
	}
	return nil
}

// around returns the innermost node that holds a range.
func (n *node) around(start, end uint32) *node {
	for {
		i := slices.IndexFunc(n.kids, func(k kid) bool { return k.node.start <= start && end <= k.node.end })
		if i < 0 {
			return n
		}
		n = n.kids[i].node
	}
}

func (n *node) ChildByFieldName(field string) *node {
	for _, k := range n.kids {
		if k.field == field {
			return k.node
		}
	}
	return nil
}

// first finds a named node by its kind, in source order.
func first(root *node, kind string) *node {
	for n := root; n != nil; n = n.after(root, n.IsNamed()) {
		if n.IsNamed() && n.Kind() == kind {
			return n
		}
	}
	return nil
}

func (n *node) span() Span {
	return Span{int(n.line) + 1, int(n.column) + 1, int(n.start), int(n.end)}
}

// blocks holds the nodes of one file. No node outlives the conversion, and a
// Tree has nothing that could point at one, so the next file uses them again.
type blocks struct {
	nodes  []node
	kids   []kid
	fields []uint16
}

var spare = sync.Pool{New: func() any { return &blocks{} }}

// take returns room for n nodes, their children one after another, and their
// fields. Text that is parsed again gets what is left, or new blocks.
func (b *blocks) take(n int) ([]node, []kid, []uint16) {
	if cap(b.fields) < n {
		b.fields = make([]uint16, n)
	}
	if cap(b.nodes)-len(b.nodes) < n {
		size := max(n, 1024)
		b.nodes, b.kids = make([]node, 0, size), make([]kid, 0, size)
	}
	at := len(b.nodes)
	b.nodes, b.kids = b.nodes[:at+n], b.kids[:at+n]
	return b.nodes[at : at : at+n], b.kids[at : at+n : at+n], b.fields[:0]
}

// keptNodes is the most nodes that wait for the next file. Few files have more.
const keptNodes = 1 << 14

// release gives b to a later file, with nothing in it that keeps this one alive.
func (b *blocks) release() {
	if cap(b.nodes) > keptNodes {
		return
	}
	clear(b.nodes)
	clear(b.kids)
	b.nodes, b.kids = b.nodes[:0], b.kids[:0]
	spare.Put(b)
}

// copyTree returns the root of a parsed file. It loops, because source can nest
// deeper than a stack allows.
func (g *grammar) copyTree(t *ts.Tree, source []byte, in *blocks) (*node, error) {
	root := t.RootNode()
	broken := root.HasError() // most files need no such question for each node
	nodes, all, fields := in.take(int(root.DescendantCount()))
	cursor := root.Walk()
	defer cursor.Close()
	var line, lineStart, at uint32
	var parent *node
	for up := false; ; {
		if !up {
			if len(nodes) == cap(nodes) { // the nodes point at each other and cannot move
				return nil, errors.New("the parser gave more nodes than it counted")
			}
			n := cursor.Node()
			start, end := n.ByteRange()
			for ; at < uint32(start); at++ {
				if source[at] == '\n' {
					line, lineStart = line+1, at+1
				}
			}
			nodes, fields = append(nodes, node{
				symbol: &g.symbols[min(int(n.KindId()), len(g.symbols)-1)], parent: parent,
				start: uint32(start), end: uint32(end), line: line, column: uint32(start) - lineStart,
				extra: n.IsExtra(), err: broken && n.HasError(), missing: broken && n.IsMissing(),
			}), append(fields, cursor.FieldId())
			made := &nodes[len(nodes)-1]
			if parent != nil {
				made.place, made.depth = parent.count, parent.depth+1
				parent.count++
			}
			if cursor.GotoFirstChild() {
				parent = made
				continue
			}
		}
		if up = !cursor.GotoNextSibling(); up {
			if !cursor.GotoParent() {
				break
			}
			parent = parent.parent
		}
	}
	for i := range nodes {
		n := &nodes[i]
		n.kids, all = all[:0:n.count], all[n.count:]
		if n.parent != nil {
			n.parent.kids = append(n.parent.kids, kid{n, g.fieldNames[fields[i]]})
		}
	}
	return &nodes[0], nil
}
