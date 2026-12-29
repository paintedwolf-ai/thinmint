// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package testgit

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Snapshot captures observable Git repository state (commits, refs, staged
// index entries, loose/packed object files under .git/objects, and working
// tree files) for behavioral isolation checks.
type Snapshot struct {
	Commits string
	Refs    string
	Index   string
	Objects []string
	Files   map[string]string
}

// SnapshotRepo captures the observable state of a Git repository rooted at dir
// using isolated read commands and checked filesystem walks.
func SnapshotRepo(t testing.TB, dir string) Snapshot {
	t.Helper()
	readGit := func(args ...string) string {
		t.Helper()
		out, err := Command(dir, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v in %s: %v\n%s", args, dir, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	files := map[string]string{}
	if err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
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
	}); err != nil {
		t.Fatalf("walk %s: %v", dir, err)
	}
	return Snapshot{
		Commits: readGit("rev-list", "--all"),
		Refs:    readGit("for-each-ref"),
		Index:   readGit("ls-files", "--stage"),
		Objects: SnapshotObjectsDir(t, filepath.Join(dir, ".git", "objects")),
		Files:   files,
	}
}

// SnapshotObjectsDir returns the sorted relative paths of files under
// objRoot, ignoring only the transient top-level maintenance.lock file while
// failing t on any walk error.
func SnapshotObjectsDir(t testing.TB, objRoot string) []string {
	t.Helper()
	var objects []string
	if err := filepath.WalkDir(objRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(objRoot, p)
		if err != nil {
			return err
		}
		slash := filepath.ToSlash(rel)
		if slash == "maintenance.lock" {
			return nil
		}
		objects = append(objects, slash)
		return nil
	}); err != nil {
		t.Fatalf("walk objects %s: %v", objRoot, err)
	}
	slices.Sort(objects)
	return objects
}

// SnapshotIndex returns the staged entries of indexPath as observed by git
// ls-files --stage scoped to repoDir.
func SnapshotIndex(t testing.TB, repoDir, indexPath string) string {
	t.Helper()
	cmd := Command(repoDir, "ls-files", "--stage")
	cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+indexPath)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git ls-files --stage with GIT_INDEX_FILE=%s: %v\n%s", indexPath, err, out)
	}
	return strings.TrimSpace(string(out))
}
