// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package sizebudget

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test",
		"GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test",
		"GIT_COMMITTER_EMAIL=test@example.com",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func TestComputeChangeSetTracksEditsMovesDeletionsAndUntracked(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runGit(t, dir, "init", "-q")
	write := func(rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	write("pkg/keep.go", "package pkg\n\nfunc A() int { return 1 }\n\nfunc B() int { return 2 }\n")
	write("pkg/move.go", "package pkg\n\nfunc M() int { return 3 }\n")
	write("pkg/drop.go", "package pkg\n\nfunc D() int { return 4 }\n")
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-q", "-m", "base")
	base := runGit(t, dir, "rev-parse", "HEAD")

	// Edit line 3 of keep.go, rename move.go -> moved/move.go, delete drop.go, add untracked new.go.
	write("pkg/keep.go", "package pkg\n\nfunc A() int { return 10 }\n\nfunc B() int { return 2 }\n")
	if err := os.Remove(filepath.Join(dir, "pkg", "move.go")); err != nil {
		t.Fatal(err)
	}
	write("moved/move.go", "package moved\n\nfunc M() int { return 3 }\n")
	if err := os.Remove(filepath.Join(dir, "pkg", "drop.go")); err != nil {
		t.Fatal(err)
	}
	write("pkg/untracked.go", "package pkg\n\nfunc U() int { return 5 }\n")

	cs, err := ComputeChangeSet(dir, base, "", nil)
	if err != nil {
		t.Fatalf("ComputeChangeSet: %v", err)
	}
	if !cs.TouchesLines("pkg/keep.go", 3, 3) {
		t.Errorf("expected line 3 of pkg/keep.go touched; lines = %v", cs.Lines["pkg/keep.go"])
	}
	if cs.TouchesLines("pkg/keep.go", 5, 5) {
		t.Errorf("unexpected touch on line 5 of pkg/keep.go; lines = %v", cs.Lines["pkg/keep.go"])
	}
	if !reflect.DeepEqual(cs.Added, []string{"moved/move.go", "pkg/untracked.go"}) {
		t.Errorf("added = %v, want [moved/move.go pkg/untracked.go]", cs.Added)
	}
	if !reflect.DeepEqual(cs.Removed, []string{"pkg/drop.go", "pkg/move.go"}) {
		t.Errorf("removed = %v, want [pkg/drop.go pkg/move.go]", cs.Removed)
	}
	if !cs.TouchesDirectory("moved") || !cs.TouchesDirectory("pkg") {
		t.Errorf("expected both moved and pkg directories touched")
	}

	// Missing or invalid base must fail closed.
	if _, err := ComputeChangeSet(dir, "", "", nil); err == nil {
		t.Error("empty base should fail")
	}
	if _, err := ComputeChangeSet(dir, "deadbeefdeadbeefdeadbeefdeadbeefdeadbeef", "", nil); err == nil {
		t.Error("unknown base commit should fail")
	}
}
