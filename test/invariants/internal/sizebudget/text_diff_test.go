// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package sizebudget

import (
	"os"
	"path/filepath"
	"testing"
)

func TestComputeChangeSetAttributesSuppressedGoTextAndSkipsBinaries(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	writeBytes := func(rel string, content []byte) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	writeBytes(".gitattributes", []byte("*.go -diff\n*.bin binary\n"))
	writeBytes("pkg/suppressed.go", []byte("package pkg\n\nfunc Helper() int { return 1 }\n\ntype Keep struct {\n\tA int\n\tB int\n}\n"))
	writeBytes("pkg/unchanged.go", []byte("package pkg\n\nfunc Same() int { return 1 }\n"))
	writeBytes("pkg/raw.go", []byte{0x00, 0x01, 0x02, '\n'})
	writeBytes("assets/blob.bin", []byte{0x00, 0x01, 0x02, '\n'})
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	// Edit line 3 of suppressed.go (leaving Keep on lines 5..8 untouched) and
	// mutate both binary files.
	writeBytes("pkg/suppressed.go", []byte("package pkg\n\nfunc Helper() int { return 2 }\n\ntype Keep struct {\n\tA int\n\tB int\n}\n"))
	writeBytes("pkg/raw.go", []byte{0x00, 0x01, 0x02, '\n', 0x00, 0x03, '\n'})
	writeBytes("assets/blob.bin", []byte{0x00, 0x01, 0x02, '\n', 0x00, 0x03, '\n'})

	verify := func(label, head string) {
		t.Helper()
		cs, err := ComputeChangeSet(dir, base, head, nil)
		if err != nil {
			t.Fatalf("%s: ComputeChangeSet: %v", label, err)
		}
		if !cs.TouchesFile("pkg/suppressed.go") || !cs.TouchesLines("pkg/suppressed.go", 3, 3) {
			t.Errorf("%s: expected pkg/suppressed.go line 3 touched; lines=%v", label, cs.Lines["pkg/suppressed.go"])
		}
		if cs.TouchesLines("pkg/suppressed.go", 5, 8) {
			t.Errorf("%s: unedited Keep span (5..8) unexpectedly touched; lines=%v", label, cs.Lines["pkg/suppressed.go"])
		}
		if cs.TouchesFile("pkg/unchanged.go") {
			t.Errorf("%s: unchanged control pkg/unchanged.go unexpectedly touched; lines=%v", label, cs.Lines["pkg/unchanged.go"])
		}
		for _, binPath := range []string{"pkg/raw.go", "assets/blob.bin"} {
			if cs.TouchesFile(binPath) || len(cs.Lines[binPath]) != 0 {
				t.Errorf("%s: binary %q was unexpectedly diffed as text; lines=%v", label, binPath, cs.Lines[binPath])
			}
		}
	}

	verify("working-tree", "")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "edit")
	head := runGit(t, dir, "rev-parse", "HEAD")
	verify("committed", head)
}
