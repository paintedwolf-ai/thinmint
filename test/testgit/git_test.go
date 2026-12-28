// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package testgit_test

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func writeFile(t *testing.T, root, rel, body string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestFixtureIsolationPreservesOtherScratchRootUnderInheritedOverrides verifies
// that per-command Git isolation keeps fixture writes and paired reads scoped
// to their target scratch repository across:
//   - a clean no-override control,
//   - an index-only override (GIT_INDEX_FILE only),
//   - a full override (GIT_DIR, GIT_WORK_TREE, GIT_INDEX_FILE), and
//   - a normal working-tree control with uncommitted/untracked files.
func TestFixtureIsolationPreservesOtherScratchRootUnderInheritedOverrides(t *testing.T) {
	buildFixture := func(t *testing.T, target string) (testgit.Snapshot, string) {
		t.Helper()
		testgit.Run(t, target, "init", "-q")
		writeFile(t, target, "pkg/a.go", "package pkg\n\nfunc A() int { return 1 }\n")
		testgit.Run(t, target, "add", ".")
		testgit.Run(t, target, "commit", "-q", "-m", "initial")
		// Normal working-tree changes: modified tracked file + untracked file.
		writeFile(t, target, "pkg/a.go", "package pkg\n\nfunc A() int { return 2 }\n")
		writeFile(t, target, "pkg/untracked.go", "package pkg\n\nfunc U() int { return 3 }\n")
		out, err := testgit.Command(target, "status", "--porcelain").CombinedOutput()
		if err != nil {
			t.Fatalf("git status failed: %v\n%s", err, out)
		}
		return testgit.SnapshotRepo(t, target), strings.TrimSpace(string(out))
	}

	// Clean no-override control (strip any unrelated ambient GIT_* first).
	testgit.IsolateProcess(t)
	cleanDir := t.TempDir()
	cleanSnap, cleanStatus := buildFixture(t, cleanDir)
	if len(strings.Split(cleanSnap.Commits, "\n")) != 1 || cleanSnap.Commits == "" {
		t.Fatalf("clean control expected 1 commit, got %q", cleanSnap.Commits)
	}
	if !strings.Contains(cleanStatus, "M pkg/a.go") || !strings.Contains(cleanStatus, "?? pkg/untracked.go") {
		t.Fatalf("unexpected clean working-tree status:\n%s", cleanStatus)
	}

	cases := []struct {
		name  string
		apply func(t *testing.T, foreign string)
	}{
		{
			name: "index-only override",
			apply: func(t *testing.T, foreign string) {
				testgit.IsolateProcess(t)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
			},
		},
		{
			name: "full override with distinct object dir",
			apply: func(t *testing.T, foreign string) {
				testgit.IsolateProcess(t)
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
				t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(foreign, ".git", "objects"))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Two isolated disposable scratch roots.
			foreign := t.TempDir()
			testgit.Run(t, foreign, "init", "-q")
			writeFile(t, foreign, "foreign.txt", "foreign-base\n")
			testgit.Run(t, foreign, "add", ".")
			testgit.Run(t, foreign, "commit", "-q", "-m", "foreign-base")
			foreignBefore := testgit.SnapshotRepo(t, foreign)

			distinctObjDir := t.TempDir()
			tc.apply(t, foreign)
			if tc.name == "full override with distinct object dir" {
				t.Setenv("GIT_OBJECT_DIRECTORY", distinctObjDir)
			}

			target := t.TempDir()
			targetSnap, targetStatus := buildFixture(t, target)

			// Foreign scratch root and distinct object dir must be completely untouched.
			foreignAfter := testgit.SnapshotRepo(t, foreign)
			if !reflect.DeepEqual(foreignBefore, foreignAfter) {
				t.Fatalf("foreign scratch root mutated under %s:\nbefore: %+v\nafter:  %+v", tc.name, foreignBefore, foreignAfter)
			}
			if got := testgit.SnapshotObjectsDir(t, distinctObjDir); len(got) != 0 {
				t.Fatalf("distinct GIT_OBJECT_DIRECTORY mutated under %s: %v", tc.name, got)
			}

			// Target scratch root must match the clean control in index, files, and working-tree status.
			if targetSnap.Index != cleanSnap.Index {
				t.Errorf("target index = %q, want clean control %q", targetSnap.Index, cleanSnap.Index)
			}
			if !reflect.DeepEqual(targetSnap.Files, cleanSnap.Files) {
				t.Errorf("target files = %v, want clean control %v", targetSnap.Files, cleanSnap.Files)
			}
			if targetStatus != cleanStatus {
				t.Errorf("target status = %q, want clean control %q", targetStatus, cleanStatus)
			}
			if targetSnap.Commits == "" || targetSnap.Commits == foreignBefore.Commits {
				t.Errorf("target commits = %q must be distinct from foreign %q", targetSnap.Commits, foreignBefore.Commits)
			}
			if targetSnap.Refs == "" || targetSnap.Refs == foreignBefore.Refs {
				t.Errorf("target refs = %q must be distinct from foreign %q", targetSnap.Refs, foreignBefore.Refs)
			}
		})
	}
}
