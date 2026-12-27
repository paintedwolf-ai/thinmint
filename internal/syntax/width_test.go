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
	bytes := arrayBytes(tree.small) + arrayBytes(tree.large) + uintptr(len(tree.text))
	room := fileBudget(bytes)
	if !size.reserve(room) || room.bytes != 0 || size.reserve(fileBudget(bytes-1)) {
		t.Fatalf("reservation differs from %d bytes of retained syntax", bytes)
	}
	return tree
}

func TestSubtreeEndWidth(t *testing.T) {
	for _, count := range []int{65535, 65536} {
		entry := &Draft{Kind: Name}
		items := make([]*Draft, count-1)
		for i := range items {
			items[i] = entry
		}
		items[len(items)-1] = &Draft{Kind: Loss, Attrs: map[Attr]string{AttrForm: "missing"}}
		tree := sizedTree(t, &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: items}}, count == 65535)
		children := tree.Root().Children()
		losses := tree.Losses()
		if len(children) != count-1 || len(losses) != 1 || children[count-2] != losses[0] ||
			losses[0].Parent() != tree.Root() || losses[0].Attr(AttrForm) != "missing" {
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
	// Width uses occurrences even when storage shares repeated strings.
	text := strings.Repeat("λ", 16384)
	d := &Draft{Kind: Name, Attrs: map[Attr]string{AttrText: text}}
	tree := sizedTree(t, &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: {d, d}}}, false)
	if tree.text != text || tree.Root().Children()[1].Name() != text {
		t.Fatal("interned text was copied or truncated")
	}
}

func TestIndependentSpanWidths(t *testing.T) {
	for _, span := range []Span{
		{65535, 65535, 65535, 65535},
		{Line: 65536}, {Column: 65536}, {Start: 65536}, {End: 65536},
	} {
		child := &Draft{Kind: Name, Span: span}
		root := &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: {child}}}
		tree := sizedTree(t, root, span.Line == 65535)
		if tree.Root().Span() != (Span{}) || tree.Root().One(PartItems).Span() != span {
			t.Fatal("position changed", span)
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
