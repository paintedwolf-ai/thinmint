package syntax

import (
	"math"
	"strings"
	"testing"
)

// Exercise the same sizing and storage decisions as parsed input, with exact
// boundary shapes that do not depend on a grammar's choice of nodes.
func sizedTree(t *testing.T, root *Draft, narrow bool) *Tree {
	t.Helper()
	var size treeSize
	size.settle(root)
	tree, err := size.build("sample", nil, "", root)
	if err != nil {
		t.Fatal(err)
	}
	if (tree.small.nodes != nil) != narrow || (tree.large.nodes != nil) == narrow || rootEnd(tree) != tree.count() {
		t.Fatalf("expected narrow=%t for %+v", narrow, size)
	}
	bytes := retainedArrays(tree) + uintptr(len(tree.text))
	room := fileBudget(bytes)
	if !size.reserve(room) || room.bytes != 0 || size.reserve(fileBudget(bytes-1)) {
		t.Fatalf("reservation differs from %d bytes of retained syntax", bytes)
	}
	return tree
}

func TestLocalPositions(t *testing.T) {
	root := &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: {{Kind: Name}}}}
	tree, other := sizedTree(t, root, true), sizedTree(t, root, true)
	if tree.At(Position{}).Valid() || tree.Position(Node{}) != (Position{}) {
		t.Fatal("missing position acquired a node")
	}
	for pos, n := range tree.Preorder() {
		if tree.Position(n) != pos || tree.At(pos) != n || other.Position(n) != (Position{}) {
			t.Fatal("position lost its source", n.Kind())
		}
	}
}

func TestSubtreeEndWidth(t *testing.T) {
	for _, count := range []int{65535, 65536} {
		entry := &Draft{Kind: Name}
		items := make([]*Draft, count-1)
		for i := range items {
			items[i] = entry
		}
		missing := &Draft{Kind: Loss, Attrs: map[Attr]string{AttrForm: "missing"}}
		items[0], items[len(items)-1] = missing, missing
		tree := sizedTree(t, &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: items}}, count == 65535)
		children := tree.Root().Children()
		losses := tree.Losses()
		if !tree.HasLoss() || tree.LossCount() != 2 || len(losses) != tree.LossCount() {
			t.Fatalf("loss count %d, locations %d", tree.LossCount(), len(losses))
		}
		if len(children) != count-1 || children[0] != losses[0] || children[count-2] != losses[1] ||
			tree.At(tree.Position(losses[1])) != losses[1] || losses[1].Parent() != tree.Root() || losses[1].Attr(AttrForm) != "missing" {
			t.Fatal("wrong subtree end or missing last child", count)
		}
	}
}

func TestAttributeCountWidth(t *testing.T) {
	pair := &Draft{Kind: Literal, Flags: []Flag{IsComplete}, Attrs: map[Attr]string{AttrValue: ""}}
	items := make([]*Draft, 32768)
	for i := range items {
		items[i] = pair
	}
	for _, count := range []int{65535, 65536} {
		last := &Draft{Kind: Literal, Attrs: map[Attr]string{AttrValue: "last"}}
		if count == 65536 {
			last.Flags = []Flag{IsComplete}
		}
		items[len(items)-1] = last
		tree := sizedTree(t, &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: items}}, count == 65535)
		values := tree.Root().All(PartItems)
		if v, ok := values[0].lookup(string(AttrValue)); !ok || v != "" {
			t.Fatal("lost explicit empty value")
		}
		tail := values[len(values)-1].Literal()
		if tail.Value != "last" || tail.Complete != (count == 65536) {
			t.Fatal("attribute range reached the wrong boundary", tail)
		}
	}
}

func TestAttributeTextWidth(t *testing.T) {
	for _, count := range []int{65535, 65536} {
		text := strings.Repeat("a", count)
		d := &Draft{Kind: Literal, Flags: []Flag{IsComplete, IsComplete}, Attrs: map[Attr]string{AttrValue: text}}
		tree := sizedTree(t, d, count == 65535)
		if got := tree.Root().Literal(); !got.Complete || got.Value != text || tree.Root().Has(IsOptional) {
			t.Fatal("text or flags lost at", count)
		}
	}
}

func TestIndependentSpanWidths(t *testing.T) {
	for _, tc := range []struct {
		span   Span
		narrow bool
		high   bool
	}{
		{Span{65535, 65535, 65535, 65535}, true, false},
		{Span{Line: 65536}, false, false},
		{Span{Column: 65536}, false, false},
		{Span{Start: 65536}, true, true},
		{Span{End: 65536}, true, true},
		{Span{Start: 65535, End: 65536}, true, true},
		{Span{Start: 0x12345, End: 0xfffff}, true, true},
		{Span{Start: 0xfffff, End: 0xfffff}, true, true},
		{Span{Start: 0x100000}, false, false},
		{Span{End: 0x100000}, false, false},
		{Span{Line: 65536, End: 0xfffff}, false, false},
	} {
		child := &Draft{Kind: Name, Span: tc.span}
		root := &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: {child}}}
		tree := sizedTree(t, root, tc.narrow)
		if (tree.high != nil) != tc.high || tc.high && cap(tree.high) != tree.count() {
			t.Fatal("unexpected offset storage", tc.span)
		}
		if tree.Root().Span() != (Span{}) || tree.Root().One(PartItems).Span() != tc.span {
			t.Fatal("position changed", tc.span)
		}
	}
}

func TestSizingOverflow(t *testing.T) {
	size := treeSize{nodes: math.MaxInt32, attrs: math.MaxInt32}
	for range 2 {
		size.include(&Draft{Flags: []Flag{IsComplete}})
		if size.reserve(fileBudget(^uintptr(0))) || size.narrow() {
			t.Fatal("oversized tree accepted")
		}
	}
	if _, err := Build("sample", nil, "", &Draft{Kind: Name, Span: Span{Line: -1}}); err == nil {
		t.Fatal("negative line became an unsigned position")
	}
}
