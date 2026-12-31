package syntax

import (
	"errors"
	"strings"
	"sync"
	"testing"
	"unsafe"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func arrayBytes[T width](a arrays[T]) uintptr {
	return uintptr(cap(a.origins))*unsafe.Sizeof(spanOrigin[T]{}) + uintptr(cap(a.nodes))*unsafe.Sizeof(record[T]{}) + uintptr(cap(a.names)) +
		(uintptr(cap(a.ids))+uintptr(cap(a.ends)))*unsafe.Sizeof(T(0))
}

func retainedArrays(tree *Tree) uintptr {
	return uintptr(cap(tree.blocks))*unsafe.Sizeof(spanBlock{}) + arrayBytes(tree.small) + arrayBytes(tree.large) + uintptr(cap(tree.high)) + uintptr(cap(tree.comments))*unsafe.Sizeof(Span{})
}

func TestCommentsCountTowardStorageLimit(t *testing.T) {
	t.Parallel()
	const path = "comments.go"
	s, _ := language.ForPath(path)

	var withComments strings.Builder
	withComments.WriteString("package p\n")
	for range 200 {
		withComments.WriteString("// c\n")
	}
	withComments.WriteString("var x = 1\n")
	commentSrc := []byte(withComments.String())

	want, err := Parse(path, s, commentSrc)
	if err != nil {
		t.Fatal(err)
	}
	if len(want.comments) != 200 {
		t.Fatalf("got %d comments, want 200", len(want.comments))
	}
	commentBytes := uint64(cap(want.comments)) * uint64(unsafe.Sizeof(Span{}))
	if commentBytes == 0 {
		t.Fatal("expected nonzero comment bytes")
	}
	exact := uint64(len(commentSrc)) + uint64(len(want.text)) + uint64(retainedArrays(want))

	// One byte below exact (which includes comments) must fail with ErrStorageLimit.
	if tree, err := NewStorage(exact-1, ArrayLimit).Parse(path, s, commentSrc); tree != nil || !errors.Is(err, ErrStorageLimit) {
		t.Fatalf("one byte short of comment-inclusive limit: tree=%t err=%v", tree != nil, err)
	}
	// Exact limit succeeds.
	if _, err := NewStorage(exact, ArrayLimit).Parse(path, s, commentSrc); err != nil {
		t.Fatalf("at exact comment-inclusive limit: %v", err)
	}
	// Control: a near-identical file with blank lines instead of comments fits
	// inside the budget without comment storage.
	blankSrc := []byte("package p\n" + strings.Repeat("\n", 200) + "var x = 1\n")
	if _, err := NewStorage(exact-commentBytes, ArrayLimit).Parse(path, s, blankSrc); err != nil {
		t.Fatalf("control without comments should fit without comment storage: %v", err)
	}
}

func TestFinalStorageAcrossFiles(t *testing.T) {
	t.Parallel()
	const body = "package p\nvar x = new(1)\n"
	checkStorage(t, []byte(body), true)
	checkStorage(t, []byte("//"+strings.Repeat("λ", 32768)+"\r\n"+body), true)
	checkStorage(t, []byte(strings.Repeat("\n", 65536)+body), false)
}

func checkStorage(t *testing.T, src []byte, narrow bool) {
	t.Helper()
	const path = "new.go"
	s, _ := language.ForPath(path)
	want, err := Parse(path, s, src)
	if err != nil {
		t.Fatal(err)
	}
	if (want.small.nodes != nil) != narrow {
		t.Fatalf("unexpected width for %d source bytes", len(src))
	}
	size := uint64(len(src)) + uint64(len(want.text)) + uint64(retainedArrays(want))
	for _, limit := range []uint64{2*size - 1, 2 * size} {
		storage := NewStorage(limit, ArrayLimit)
		for i := range 2 {
			tree, err := storage.Parse(path, s, src)
			if i == 1 && limit < 2*size {
				if tree != nil || !errors.Is(err, ErrStorageLimit) {
					t.Fatalf("one byte short: tree=%t error=%v", tree != nil, err)
				}
			} else if err != nil || outline(tree.Root()) != outline(want.Root()) {
				t.Fatalf("file %d at %d bytes: %v", i, limit, err)
			}
		}
	}
}

func TestConcurrentStorage(t *testing.T) {
	t.Parallel()
	s := NewStorage(100, ArrayLimit)
	var wg sync.WaitGroup
	results := make(chan error, 12)
	for range cap(results) {
		wg.Go(func() { results <- s.Reserve(10) })
	}
	wg.Wait()
	close(results)
	var accepted int
	for err := range results {
		if err == nil {
			accepted++
		} else if !errors.Is(err, ErrStorageLimit) {
			t.Fatal(err)
		}
	}
	if accepted != 10 || !errors.Is(s.Reserve(^uint64(0)), ErrStorageLimit) {
		t.Fatal("unexpected capacity", accepted)
	}
}

func TestInternedAttributeBytes(t *testing.T) {
	t.Parallel()
	for _, count := range []int{65535, 65536} {
		prefix := strings.Repeat("λ", 16384)
		tail := strings.Repeat("b", count-len(prefix))
		items := []*Draft{}
		for i, text := range []string{prefix, tail, prefix, tail} {
			items = append(items, &Draft{
				Kind:  Name,
				Span:  Span{Line: i + 1, Column: 1, Start: 2 * i, End: 2*i + 1},
				Attrs: map[Attr]string{AttrText: text},
			})
		}
		tree := sizedTree(t, &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: items}}, count == 65535)
		children := tree.Root().Children()
		if len(tree.text) != count || len(children) != len(items) {
			t.Fatalf("got %d bytes and %d names", len(tree.text), len(children))
		}
		for i, child := range children {
			if child.Name() != items[i].Attrs[AttrText] || child.Span() != items[i].Span {
				t.Errorf("name %d lost text or position at %d bytes", i, count)
			}
		}
	}
}

// Moving source across the offset boundary moves the call and any missing
// syntax by the same number of bytes, independently of the line count.
func TestExtendedSourcePositions(t *testing.T) {
	t.Parallel()
	const lines = 32768
	padding := strings.Repeat("\r\n", lines)
	for _, s := range language.Surfaces() {
		t.Run(s.Name, func(t *testing.T) {
			w := around[s.Name]
			for _, expr := range []string{"target(1)", "target(1"} {
				src := w[0] + expr + w[1]
				base := surfaceTree(t, s.Name, src)
				moved := surfaceTree(t, s.Name, padding+src)
				if len(moved.high) != moved.count() || outline(base.Root()) != outline(moved.Root()) {
					t.Fatal("expected the same syntax with extended byte offsets", expr)
				}
				if expr == "target(1)" {
					if moved.HasLoss() || !has(moved.Root(), func(n Node) bool {
						return n.Kind() == Call && moved.Source(n.Span()) == expr
					}) {
						t.Fatal("call span did not recover the expression")
					}
					continue
				}
				before, after := base.Losses(), moved.Losses()
				if len(before) == 0 || len(after) != len(before) {
					t.Fatal("expected matching syntax losses")
				}
				for i, n := range before {
					want := n.Span()
					want.Line += lines
					want.Start += len(padding)
					want.End += len(padding)
					if got := after[i].Span(); got != want {
						t.Errorf("loss moved to %+v, want %+v", got, want)
					}
				}
			}
		})
	}
}

// The same value can appear under different names. Empty and missing values
// must remain distinguishable even beside duplicate flags.
func TestSharedTextBoundaries(t *testing.T) {
	t.Parallel()
	for _, line := range []int{1, 65536} {
		items := []*Draft{
			{Kind: Name, Span: Span{Line: line}, Attrs: map[Attr]string{AttrText: "α"}},
			{Kind: Literal, Flags: []Flag{IsComplete, IsComplete}, Attrs: map[Attr]string{AttrValue: ""}},
			{Kind: Literal, Attrs: map[Attr]string{AttrValue: "αβ"}},
			{Kind: Literal, Attrs: map[Attr]string{AttrValue: "α"}},
			{Kind: Literal},
		}
		root := &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: items}}
		tree := sizedTree(t, root, line == 1)
		if cap(tree.small.ends)+cap(tree.large.ends) != 2 || len(tree.text) != len("ααβ") {
			t.Fatal("expected one end and one copy per distinct nonempty text")
		}
		manual, err := Build("sample", nil, "", root)
		if err != nil {
			t.Fatal(err)
		}
		singleItems := append([]*Draft(nil), items...)
		singleItems[1] = &Draft{Kind: Literal, Flags: []Flag{IsComplete}, Attrs: map[Attr]string{AttrValue: ""}}
		singleRoot := &Draft{Kind: Module, Parts: map[Part][]*Draft{PartItems: singleItems}}
		singleTree := sizedTree(t, singleRoot, line == 1)
		singleNode := singleTree.Root().All(PartItems)[1]
		for _, tr := range []*Tree{tree, manual} {
			nodes := tr.Root().All(PartItems)
			empty, present := nodes[1].lookup(string(AttrValue))
			_, hasValue := nodes[4].lookup(string(AttrValue))
			if nodes[0].Name() != "α" || !nodes[1].Has(IsComplete) || !present || empty != "" || hasValue ||
				nodes[2].Literal().Value != "αβ" || nodes[3].Literal().Value != "α" {
				t.Fatal(outline(tr.Root()))
			}
			if nodes[1].Attributes() != singleNode.Attributes() {
				t.Fatalf("duplicate flags were not normalized: got %q, want %q", nodes[1].Attributes(), singleNode.Attributes())
			}
			if len(tr.small.names)+len(tr.large.names) != len(singleTree.small.names)+len(singleTree.large.names) {
				t.Fatalf("duplicate flags left extra attribute slots: got %d, want %d", len(tr.small.names)+len(tr.large.names), len(singleTree.small.names)+len(singleTree.large.names))
			}
		}
	}
}

// Each block is independently addressable, even when a run crosses its
// boundary or when the same line appears with a different column origin.
func TestSpanOrigins(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		nodes, line, start int
		dense, indexed     bool
	}{
		{3, 0, 0, false, false}, // saving two narrow pairs would only pay for the mask and base
		{4, 0, 0, false, true},
		{2, 65536, 0x100000, false, false}, // wide coordinates: root + 1 origin leaves 0 entries saved (not indexed)
		{3, 65536, 0x100000, false, false}, // neighbour: 2 origins leave 1 entry saved, too few to beat the block index
		{4, 65536, 0x100000, false, true},  // wide coordinates: 2 origins leave 2 entries saved, enough to index
		{67, 1, 0, true, false},
		{67, 65536, 0, true, false},
		{67, 3, 65530, false, true},
		{67, 65536, 0x100000, false, true},
	} {
		root := &Draft{Kind: Module, Parts: map[Part][]*Draft{}}
		want := make([]Span, tc.nodes)
		for i := 1; i < tc.nodes; i++ {
			col := i % 17
			start := tc.start + col
			s := Span{Line: tc.line, Column: col, Start: start, End: start + 2}
			if tc.dense {
				s.Line += i
			} else {
				switch i {
				case 31, 33:
					s.Column = 65535
				case 45:
					s.Line++
				case 63:
					s = Span{}
				case 64:
					s = Span{Column: 7}
				}
			}
			want[i] = s
			root.Parts[PartItems] = append(root.Parts[PartItems], &Draft{Kind: Name, Span: s})
		}
		tr := sizedTree(t, root, tc.line < 65536)
		if (tr.blocks != nil) != tc.indexed || len(tr.small.origins) != cap(tr.small.origins) || len(tr.large.origins) != cap(tr.large.origins) {
			t.Fatalf("unexpected coordinate storage for %+v", tc)
		}
		manual, err := Build("manual", nil, "", root)
		if err != nil {
			t.Fatal(err)
		}
		for _, tree := range []*Tree{tr, manual} {
			for i := len(want) - 1; i >= 0; i-- {
				if got := tree.At(Position{int32(i + 1)}).Span(); got != want[i] {
					t.Fatalf("%+v node %d: got %+v want %+v", tc, i, got, want[i])
				}
			}
		}
	}
}

func TestCallCoordinatesAcrossBlocks(t *testing.T) {
	t.Parallel()
	eachSurface(t, func(t *testing.T, parse func(string) *Tree) {
		type wantCall struct {
			start, end int
			text       string
		}
		var b strings.Builder
		b.WriteString("target(\n")
		var inner []wantCall
		for i := range 25 {
			b.WriteString("  ")
			start := b.Len()
			callText := "f(\"λ" + string(rune('a'+i)) + "\")"
			b.WriteString(callText)
			end := b.Len()
			inner = append(inner, wantCall{start: start, end: end, text: callText})
			b.WriteString(",\n")
		}
		b.WriteString("  ")
		lastStart := b.Len()
		b.WriteString("last()")
		lastEnd := b.Len()
		b.WriteString("\n)")
		src := b.String()
		want := append([]wantCall{{start: 0, end: len(src), text: src}}, inner...)
		want = append(want, wantCall{start: lastStart, end: lastEnd, text: "last()"})

		tree := parse(src)
		if tree.HasLoss() || len(tree.blocks) < 2 {
			t.Fatal("expected complete calls across multiple blocks")
		}
		base := strings.Index(tree.source, src)
		if base < 0 {
			t.Fatalf("wrapper source missing %q", src)
		}
		var got []wantCall
		for _, n := range tree.Preorder() {
			if n.Kind() != Call {
				continue
			}
			span := n.Span()
			prefix := tree.source[:span.Start]
			if span.Column != len(prefix)-strings.LastIndexByte(prefix, '\n') || span.Line != strings.Count(prefix, "\n")+1 {
				t.Fatalf("call position %+v for %q", span, tree.Source(span))
			}
			got = append(got, wantCall{start: span.Start, end: span.End, text: tree.Source(span)})
		}
		if len(got) != len(want) {
			t.Fatalf("got %d calls, want %d", len(got), len(want))
		}
		for i := range want {
			w := wantCall{start: base + want[i].start, end: base + want[i].end, text: want[i].text}
			if got[i] != w {
				t.Fatalf("call %d: got %+v, want %+v", i, got[i], w)
			}
		}
	})
}
