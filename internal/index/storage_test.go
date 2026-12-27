package index

import (
	"errors"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestSupportStorageAcrossRevisions(t *testing.T) {
	t.Parallel()
	const text = "module shop\n"
	b := make([]byte, len(text), 4096)
	copy(b, text)
	storage := syntax.NewStorage(uint64(len(b)))
	head := NewWithStorage(nil, nil, storage)
	if err := head.Add("go.mod", b); err != nil {
		t.Fatal(err)
	}
	b[0] = '!'
	raw := head.support["go.mod"]
	if string(raw) != text || cap(raw) != len(text) {
		t.Fatal("support kept caller storage")
	}
	base := NewWithStorage(nil, nil, storage)
	if !base.Reuse(head, "go.mod") || string(base.support["go.mod"]) != text {
		t.Fatal("shared support unavailable")
	}
	if err := base.Add("other/go.mod", b); !errors.Is(err, syntax.ErrStorageLimit) {
		t.Fatalf("fresh support over budget: %v", err)
	}
}
