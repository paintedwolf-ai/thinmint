// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

package testgit_test

import (
	"os"
	"os/exec"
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

func TestSnapshotObjectsDirDetectsObjectsAndPacksWhileIgnoringMaintenanceLock(t *testing.T) {
	t.Parallel()
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q")
	writeFile(t, repo, "base.txt", "base\n")
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-q", "-m", "base")

	if got := testgit.Run(t, repo, "config", "--get", "maintenance.auto"); got != "false" {
		t.Fatalf("FixtureCommand maintenance.auto = %q, want false", got)
	}
	if got := testgit.Run(t, repo, "config", "--get", "gc.auto"); got != "0" {
		t.Fatalf("FixtureCommand gc.auto = %q, want 0", got)
	}

	before := testgit.SnapshotRepo(t, repo)
	if len(before.Objects) == 0 {
		t.Fatalf("expected committed objects in snapshot, got empty")
	}

	// Transient maintenance.lock must not disturb the object snapshot.
	lockPath := filepath.Join(repo, ".git", "objects", "maintenance.lock")
	if err := os.WriteFile(lockPath, []byte("lock\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	withLock := testgit.SnapshotRepo(t, repo)
	if !reflect.DeepEqual(before, withLock) {
		t.Fatalf("transient maintenance.lock changed snapshot:\nbefore: %+v\nafter:  %+v", before, withLock)
	}
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}

	// Non-object files left under .git/objects (tmp_obj and top-level stray file) must show.
	tmpObjDir := filepath.Join(repo, ".git", "objects", "ab")
	if err := os.MkdirAll(tmpObjDir, 0o755); err != nil {
		t.Fatal(err)
	}
	tmpObjPath := filepath.Join(tmpObjDir, "tmp_obj_x")
	strayPath := filepath.Join(repo, ".git", "objects", "stray.txt")
	if err := os.WriteFile(tmpObjPath, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(strayPath, []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	withStray := testgit.SnapshotObjectsDir(t, filepath.Join(repo, ".git", "objects"))
	hasTmpObj, hasStray := false, false
	for _, entry := range withStray {
		if entry == "ab/tmp_obj_x" {
			hasTmpObj = true
		}
		if entry == "stray.txt" {
			hasStray = true
		}
	}
	if !hasTmpObj || !hasStray {
		t.Fatalf("expected ab/tmp_obj_x and stray.txt in snapshot, got %v", withStray)
	}
	if err := os.Remove(tmpObjPath); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(strayPath); err != nil {
		t.Fatal(err)
	}

	// Positive loose-object write detection.
	cmd := testgit.FixtureCommand(repo, "hash-object", "-w", "--stdin")
	cmd.Stdin = strings.NewReader("loose object payload\n")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("hash-object failed: %v\n%s", err, out)
	}
	afterLoose := testgit.SnapshotRepo(t, repo)
	if reflect.DeepEqual(before.Objects, afterLoose.Objects) {
		t.Fatalf("loose object write was not detected in snapshot: %v", afterLoose.Objects)
	}

	// Positive pack coverage detection: require matching .pack and .idx, and an info/ entry.
	testgit.Run(t, repo, "repack", "-ad", "-q")
	afterPack := testgit.SnapshotRepo(t, repo)
	if reflect.DeepEqual(afterLoose.Objects, afterPack.Objects) {
		t.Fatalf("repack was not detected in snapshot: %v", afterPack.Objects)
	}
	packs := map[string]bool{}
	idxs := map[string]bool{}
	hasInfo := false
	for _, entry := range afterPack.Objects {
		switch {
		case strings.HasPrefix(entry, "pack/") && strings.HasSuffix(entry, ".pack"):
			packs[strings.TrimSuffix(entry, ".pack")] = true
		case strings.HasPrefix(entry, "pack/") && strings.HasSuffix(entry, ".idx"):
			idxs[strings.TrimSuffix(entry, ".idx")] = true
		case strings.HasPrefix(entry, "info/"):
			hasInfo = true
		}
	}
	hasPair := false
	for name := range packs {
		if idxs[name] {
			hasPair = true
			break
		}
	}
	if !hasPair {
		t.Fatalf("expected matching .pack and .idx under pack/, got %v", afterPack.Objects)
	}
	if !hasInfo {
		t.Fatalf("expected an entry under info/, got %v", afterPack.Objects)
	}
}

func TestCommandAndIsolateProcessDisableAutoMaintenanceAndGC(t *testing.T) {
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q")
	testgit.Run(t, repo, "config", "maintenance.auto", "true")
	testgit.Run(t, repo, "config", "gc.auto", "100")

	for key, want := range map[string]string{"maintenance.auto": "false", "gc.auto": "0"} {
		out, err := testgit.Command(repo, "config", "--get", key).Output()
		if err != nil {
			t.Fatalf("Command config --get %s: %v", key, err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Fatalf("Command %s = %q, want %q", key, got, want)
		}
	}

	testgit.IsolateProcess(t)
	for key, want := range map[string]string{"maintenance.auto": "false", "gc.auto": "0"} {
		out, err := exec.Command("git", "-C", repo, "config", "--get", key).Output()
		if err != nil {
			t.Fatalf("git after IsolateProcess config --get %s: %v", key, err)
		}
		if got := strings.TrimSpace(string(out)); got != want {
			t.Fatalf("IsolateProcess %s = %q, want %q", key, got, want)
		}
	}
}

func TestIsolationIgnoresXDGGlobalGitIgnore(t *testing.T) {
	xdg := t.TempDir()
	if err := os.MkdirAll(filepath.Join(xdg, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(xdg, "git", "ignore"), []byte("test_*.py\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", xdg)

	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "test_untracked.py"), []byte("def test_x():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Control: without XDG isolation, Git hides test_untracked.py via $XDG_CONFIG_HOME/git/ignore.
	ctrl := exec.Command("git", "-C", repo, "ls-files", "--others", "--exclude-standard")
	ctrl.Env = append(testgit.StripEnv(os.Environ()), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	ctrlOut, err := ctrl.CombinedOutput()
	if err != nil {
		t.Fatalf("control git ls-files failed: %v\n%s", err, ctrlOut)
	}
	if strings.TrimSpace(string(ctrlOut)) != "" {
		t.Fatalf("control failed to reproduce XDG global ignore: got %q, want empty", string(ctrlOut))
	}

	// testgit.Command (using testgit.Env) must not read $XDG_CONFIG_HOME/git/ignore.
	envOut, err := testgit.Command(repo, "ls-files", "--others", "--exclude-standard").CombinedOutput()
	if err != nil {
		t.Fatalf("testgit.Command ls-files failed: %v\n%s", err, envOut)
	}
	if got := strings.TrimSpace(string(envOut)); got != "test_untracked.py" {
		t.Fatalf("testgit.Env() leaked XDG global git ignore: got %q, want %q", got, "test_untracked.py")
	}

	// testgit.IsolateProcess must also shield in-process Git calls from $XDG_CONFIG_HOME/git/ignore.
	testgit.IsolateProcess(t)
	procOut, err := exec.Command("git", "-C", repo, "ls-files", "--others", "--exclude-standard").CombinedOutput()
	if err != nil {
		t.Fatalf("isolated process git ls-files failed: %v\n%s", err, procOut)
	}
	if got := strings.TrimSpace(string(procOut)); got != "test_untracked.py" {
		t.Fatalf("testgit.IsolateProcess() leaked XDG global git ignore: got %q, want %q", got, "test_untracked.py")
	}
}
