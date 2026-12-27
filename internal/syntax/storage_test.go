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
	return uintptr(cap(a.nodes))*unsafe.Sizeof(record[T]{}) + uintptr(cap(a.attrs))*unsafe.Sizeof(attr[T]{})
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
