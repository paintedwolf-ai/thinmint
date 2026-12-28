package engine

import (
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

type foreignRepoState struct {
	commits string
	refs    string
	index   string
	objects []string
	files   map[string]string
}

func snapshotForeignRepo(t *testing.T, dir string) foreignRepoState {
	t.Helper()
	readGit := func(args ...string) string {
		t.Helper()
		out, err := testgit.Command(dir, args...).CombinedOutput()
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
	var objects []string
	objRoot := filepath.Join(dir, ".git", "objects")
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
		objects = append(objects, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatalf("walk objects %s: %v", objRoot, err)
	}
	slices.Sort(objects)
	return foreignRepoState{
		commits: readGit("rev-list", "--all"),
		refs:    readGit("show-ref"),
		index:   readGit("ls-files", "--stage"),
		objects: objects,
		files:   files,
	}
}

func snapshotObjectsDir(t *testing.T, objRoot string) []string {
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
		objects = append(objects, filepath.ToSlash(rel))
		return nil
	}); err != nil {
		t.Fatalf("walk objects %s: %v", objRoot, err)
	}
	slices.Sort(objects)
	return objects
}

// TestEngineFixtureIsolationUnderInheritedGitEnv runs the actual engine
// fixture writers and paired in-process readers (storage, blob object-only
// writes, and support-file error recovery) under clean control, index-only
// override (both populated and empty valid alternate index), full repo routing,
// and distinct GIT_OBJECT_DIRECTORY overrides. Every foreign scratch root's
// commits, refs, index, loose objects, and working files must stay untouched.
func TestEngineFixtureIsolationUnderInheritedGitEnv(t *testing.T) {
	runActualEngineTests := func(t *testing.T) {
		t.Helper()
		t.Run("storage", TestScanStorageAcrossRevisions)
		t.Run("blobs", TestBlobDeliveryStopsOnRefusal)
		t.Run("errors", TestFailedSupportFile)
	}

	// Clean no-override control.
	t.Run("clean control", func(t *testing.T) {
		runActualEngineTests(t)
	})

	cases := []struct {
		name  string
		setup func(t *testing.T, foreign string) (extraObjDir string)
	}{
		{
			name: "index-only override",
			setup: func(t *testing.T, foreign string) string {
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
				return ""
			},
		},
		{
			name: "empty alternate index override",
			setup: func(t *testing.T, foreign string) string {
				alt := t.TempDir()
				testgit.Run(t, alt, "init", "-q")
				// Materialize an empty valid index file in alt.
				testgit.Run(t, alt, "read-tree", "--empty")
				t.Setenv("GIT_INDEX_FILE", filepath.Join(alt, ".git", "index"))
				return ""
			},
		},
		{
			name: "full routing and distinct object dir",
			setup: func(t *testing.T, foreign string) string {
				distinctObj := filepath.Join(t.TempDir(), "objects")
				if err := os.MkdirAll(distinctObj, 0o755); err != nil {
					t.Fatal(err)
				}
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
				t.Setenv("GIT_OBJECT_DIRECTORY", distinctObj)
				return distinctObj
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			foreign := t.TempDir()
			testgit.Run(t, foreign, "init", "-q")
			if err := os.WriteFile(filepath.Join(foreign, "foreign.go"), []byte("package foreign\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			testgit.Run(t, foreign, "add", ".")
			testgit.Run(t, foreign, "commit", "-qm", "foreign")
			before := snapshotForeignRepo(t, foreign)

			extraObjDir := tc.setup(t, foreign)
			var beforeExtraObj []string
			if extraObjDir != "" {
				beforeExtraObj = snapshotObjectsDir(t, extraObjDir)
			}

			runActualEngineTests(t)

			after := snapshotForeignRepo(t, foreign)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("foreign scratch repo mutated under %s:\nbefore: %+v\nafter:  %+v", tc.name, before, after)
			}
			if extraObjDir != "" {
				afterExtraObj := snapshotObjectsDir(t, extraObjDir)
				if !reflect.DeepEqual(beforeExtraObj, afterExtraObj) {
					t.Fatalf("distinct GIT_OBJECT_DIRECTORY mutated under %s: before=%v after=%v", tc.name, beforeExtraObj, afterExtraObj)
				}
			}
		})
	}
}

// TestProductionGitPreservesIntentionalAlternateIndex verifies that production
// gitCommand still honors an explicit caller-provided GIT_INDEX_FILE.
func TestProductionGitPreservesIntentionalAlternateIndex(t *testing.T) {
	dir := t.TempDir()
	testgit.Run(t, dir, "init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "tracked.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "add", "tracked.go")
	testgit.Run(t, dir, "commit", "-qm", "base")

	// Build a second index inside dir containing only alternate.go.
	altIndex := filepath.Join(t.TempDir(), "alt.index")
	if err := os.WriteFile(filepath.Join(dir, "alternate.go"), []byte("package p\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.RunWithEnv(t, dir, []string{"GIT_INDEX_FILE=" + altIndex}, "add", "alternate.go")

	t.Chdir(dir)
	testgit.IsolateProcess(t)
	t.Setenv("GIT_INDEX_FILE", altIndex)

	out, err := git("ls-files", "--cached")
	if err != nil {
		t.Fatalf("production git ls-files with intentional GIT_INDEX_FILE: %v", err)
	}
	if strings.TrimSpace(out) != "alternate.go" {
		t.Fatalf("production git ls-files = %q, want %q (intentional GIT_INDEX_FILE must be honored)", strings.TrimSpace(out), "alternate.go")
	}
}
