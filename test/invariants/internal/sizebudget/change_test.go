// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package sizebudget

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	return testgit.Run(t, dir, args...)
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

func TestComputeChangeSetIsolatedFromInheritedGitEnv(t *testing.T) {
	write := func(t *testing.T, dir, rel, content string) {
		t.Helper()
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runExercise := func(t *testing.T, dir string) *ChangeSet {
		t.Helper()
		runGit(t, dir, "init", "-q")
		write(t, dir, "pkg/a.go", "package pkg\n\nfunc A() int { return 1 }\n")
		runGit(t, dir, "add", ".")
		runGit(t, dir, "commit", "-q", "-m", "base")
		base := runGit(t, dir, "rev-parse", "HEAD")
		write(t, dir, "pkg/a.go", "package pkg\n\nfunc A() int { return 2 }\n")
		write(t, dir, "pkg/new.go", "package pkg\n\nfunc N() int { return 3 }\n")
		cs, err := ComputeChangeSet(dir, base, "", nil)
		if err != nil {
			t.Fatalf("ComputeChangeSet: %v", err)
		}
		return cs
	}

	// Clean no-override control.
	controlCS := runExercise(t, t.TempDir())

	for _, tc := range []struct {
		name  string
		apply func(t *testing.T, foreign string)
	}{
		{
			name: "index-only override",
			apply: func(t *testing.T, foreign string) {
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
			},
		},
		{
			name: "full override",
			apply: func(t *testing.T, foreign string) {
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			foreign := t.TempDir()
			runGit(t, foreign, "init", "-q")
			write(t, foreign, "foreign.go", "package foreign\n")
			runGit(t, foreign, "add", ".")
			runGit(t, foreign, "commit", "-q", "-m", "foreign")
			beforeCommits := runGit(t, foreign, "rev-list", "--all")
			beforeRefs := runGit(t, foreign, "show-ref")
			beforeIndex := runGit(t, foreign, "ls-files", "--stage")

			tc.apply(t, foreign)

			got := runExercise(t, t.TempDir())
			if !reflect.DeepEqual(got.Lines, controlCS.Lines) || !reflect.DeepEqual(got.Added, controlCS.Added) || !reflect.DeepEqual(got.Removed, controlCS.Removed) {
				t.Fatalf("isolated ChangeSet differs from clean control:\ngot:  lines=%v added=%v removed=%v\nwant: lines=%v added=%v removed=%v",
					got.Lines, got.Added, got.Removed, controlCS.Lines, controlCS.Added, controlCS.Removed)
			}
			if got := runGit(t, foreign, "rev-list", "--all"); got != beforeCommits {
				t.Errorf("foreign commits changed: got %q, want %q", got, beforeCommits)
			}
			if got := runGit(t, foreign, "show-ref"); got != beforeRefs {
				t.Errorf("foreign refs changed: got %q, want %q", got, beforeRefs)
			}
			if got := runGit(t, foreign, "ls-files", "--stage"); got != beforeIndex {
				t.Errorf("foreign index changed: got %q, want %q", got, beforeIndex)
			}
			if raw, err := os.ReadFile(filepath.Join(foreign, "foreign.go")); err != nil || strings.TrimSpace(string(raw)) != "package foreign" {
				t.Errorf("foreign working file changed: err=%v body=%q", err, string(raw))
			}
		})
	}
}
