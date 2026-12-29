package index

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
)

func TestSupportStorageAcrossRevisions(t *testing.T) {
	t.Parallel()
	const text = "module shop\n"
	b := make([]byte, len(text), 4096)
	copy(b, text)
	storage := syntax.NewStorage(uint64(len(b)), syntax.ArrayLimit)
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

func TestBorrowedTreeRequiresNoNewStorage(t *testing.T) {
	t.Parallel()
	const path = "sample.go"
	data := []byte("package sample\nvar _ = \"same\"\nvar _ = \"same\"\n")
	head := New(nil, nil)
	if err := head.Add(path, data); err != nil {
		t.Fatal(err)
	}
	base := NewWithStorage(nil, nil, syntax.NewStorage(0, syntax.ArrayLimit))
	if !base.Reuse(head, path) || base.trees[path] == nil || base.trees[path] != head.trees[path] {
		t.Fatal("unchanged source needs the same tree")
	}
	if err := base.Add(path, append(data, '\n')); !errors.Is(err, syntax.ErrStorageLimit) {
		t.Fatalf("fresh source exceeded remaining storage: %v", err)
	}
}

func TestSourceIntegrityBeforeReuse(t *testing.T) {
	t.Parallel()
	const path = "settings.py"
	dir := t.TempDir()
	table := "framework: sample\nsurfaces: [py]\nbind: [{ambient: true}]\nsettings: [{file: settings.py, sections: [sample]}]\nnames:\n  check: {effect: check, kind: equal, operands: [{expected: 0}]}\n"
	if err := os.WriteFile(filepath.Join(dir, "sample.yaml"), []byte(table), 0600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Extended(dir)
	if err != nil {
		t.Fatal(err)
	}
	head, base := New(nil, set), New(nil, set)
	for _, s := range language.Surfaces() {
		p := "settings" + s.Extensions[0]
		if err := head.Add(p, []byte("x='\x00'")); err == nil || base.Reuse(head, p) {
			t.Fatalf("%s: retained unavailable source: %v", p, err)
		}
	}
	const escaped = "x='\\0'\n"
	if err := head.Add(path, []byte(escaped)); err != nil {
		t.Fatal(err)
	}
	if !base.Reuse(head, path) || base.trees[path] == nil || string(base.support[path]) != escaped {
		t.Fatal("both parsed source and settings must survive reuse")
	}
}

func TestDualPurposeArrayLimitDropsSupport(t *testing.T) {
	t.Parallel()
	const path = "settings.py"
	dir := t.TempDir()
	table := "framework: sample\nsurfaces: [py]\nbind: [{ambient: true}]\nsettings: [{file: settings.py, sections: [sample]}]\nnames:\n  check: {effect: check, kind: equal, operands: [{expected: 0}]}\n"
	if err := os.WriteFile(filepath.Join(dir, "sample.yaml"), []byte(table), 0o600); err != nil {
		t.Fatal(err)
	}
	set, err := frameworks.Extended(dir)
	if err != nil {
		t.Fatal(err)
	}
	storage := syntax.NewStorage(syntax.StorageLimit, 1)
	x := NewWithStorage(nil, set, storage)
	if err := x.Add(path, []byte("x = 1\n")); !errors.Is(err, syntax.ErrArrayLimit) {
		t.Fatalf("expected ErrArrayLimit, got %v", err)
	}
	if _, ok := x.support[path]; ok {
		t.Fatal("refused dual-purpose file was retained in support")
	}
}
