// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package testgit_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

type repoSnapshot struct {
	commits string
	refs    string
	index   string
	objects []string
	files   map[string]string
}

func snapshotRepo(t *testing.T, dir string) repoSnapshot {
	t.Helper()
	runRead := func(args ...string) string {
		t.Helper()
		out, err := testgit.Command(dir, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s failed: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, p)
		if err != nil {
			return err
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		files[filepath.ToSlash(rel)] = string(body)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	var objects []string
	objDir := filepath.Join(dir, ".git", "objects")
	_ = filepath.WalkDir(objDir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(objDir, p)
		if err == nil {
			objects = append(objects, filepath.ToSlash(rel))
		}
		return nil
	})
	return repoSnapshot{
		commits: runRead("rev-list", "--all"),
		refs:    runRead("show-ref"),
		index:   runRead("ls-files", "--stage"),
		objects: objects,
		files:   files,
	}
}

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
	buildFixture := func(t *testing.T, target string) (repoSnapshot, string) {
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
		return snapshotRepo(t, target), strings.TrimSpace(string(out))
	}

	// Clean no-override control.
	cleanDir := t.TempDir()
	cleanSnap, cleanStatus := buildFixture(t, cleanDir)
	if len(strings.Split(cleanSnap.commits, "\n")) != 1 || cleanSnap.commits == "" {
		t.Fatalf("clean control expected 1 commit, got %q", cleanSnap.commits)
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
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Two isolated disposable scratch roots.
			foreign := t.TempDir()
			testgit.Run(t, foreign, "init", "-q")
			writeFile(t, foreign, "foreign.txt", "foreign-base\n")
			testgit.Run(t, foreign, "add", ".")
			testgit.Run(t, foreign, "commit", "-q", "-m", "foreign-base")
			foreignBefore := snapshotRepo(t, foreign)

			tc.apply(t, foreign)

			target := t.TempDir()
			targetSnap, targetStatus := buildFixture(t, target)

			// Foreign scratch root must be completely untouched: commits, refs, index, and working files.
			foreignAfter := snapshotRepo(t, foreign)
			if !reflect.DeepEqual(foreignBefore, foreignAfter) {
				t.Fatalf("foreign scratch root mutated under %s:\nbefore: %+v\nafter:  %+v", tc.name, foreignBefore, foreignAfter)
			}

			// Target scratch root must match the clean control in index, files, and working-tree status.
			if targetSnap.index != cleanSnap.index {
				t.Errorf("target index = %q, want clean control %q", targetSnap.index, cleanSnap.index)
			}
			if !reflect.DeepEqual(targetSnap.files, cleanSnap.files) {
				t.Errorf("target files = %v, want clean control %v", targetSnap.files, cleanSnap.files)
			}
			if targetStatus != cleanStatus {
				t.Errorf("target status = %q, want clean control %q", targetStatus, cleanStatus)
			}
			if targetSnap.commits == "" || targetSnap.commits == foreignBefore.commits {
				t.Errorf("target commits = %q must be distinct from foreign %q", targetSnap.commits, foreignBefore.commits)
			}
			if targetSnap.refs == "" || targetSnap.refs == foreignBefore.refs {
				t.Errorf("target refs = %q must be distinct from foreign %q", targetSnap.refs, foreignBefore.refs)
			}
		})
	}
}
