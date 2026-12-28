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
	return uintptr(cap(a.nodes))*unsafe.Sizeof(record[T]{}) + uintptr(cap(a.names)) +
		(uintptr(cap(a.ids))+uintptr(cap(a.ends)))*unsafe.Sizeof(T(0))
}

func retainedArrays(tree *Tree) uintptr {
	return arrayBytes(tree.small) + arrayBytes(tree.large) + uintptr(cap(tree.high))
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
		storage := NewStorage(limit)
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
	s := NewStorage(100)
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
