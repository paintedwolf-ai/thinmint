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

func TestFinalStorageAcrossFiles(t *testing.T) {
	t.Parallel()
	const body = "package p\nvar x = new(1)\n"
	for _, prefix := range []string{"", "//" + strings.Repeat("λ", 32768) + "\r\n"} {
		checkStorage(t, []byte(prefix+body), prefix == "")
	}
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
	size := uint64(len(src)) + uint64(len(want.text)) + uint64(arrayBytes(want.small)+arrayBytes(want.large))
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
