package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// TestEngineFixtureIsolationUnderInheritedGitEnv runs the actual engine
// fixture writers and paired in-process readers (storage, blob object-only
// writes, and support-file error recovery) under clean control, index-only
// override (both populated and empty valid alternate index), full repo routing,
// and distinct GIT_OBJECT_DIRECTORY overrides. Every foreign scratch root's
// commits, refs, index, loose objects, and working files — plus any alternate
// index or distinct object store — must stay untouched.
func TestEngineFixtureIsolationUnderInheritedGitEnv(t *testing.T) {
	runActualEngineTests := func(t *testing.T) {
		t.Helper()
		t.Run("storage", TestScanStorageAcrossRevisions)
		t.Run("blobs", TestBlobDeliveryStopsOnRefusal)
		t.Run("errors", TestFailedSupportFile)
		t.Run("python_multiline", TestPythonMultilineParametrizeIdentityAndPairing)
	}

	// Clean no-override control with unrelated ambient GIT_* stripped first.
	t.Run("clean control", func(t *testing.T) {
		testgit.IsolateProcess(t)
		runActualEngineTests(t)
	})

	cases := []struct {
		name  string
		setup func(t *testing.T, foreign string) (verify func(t *testing.T))
	}{
		{
			name: "index-only override",
			setup: func(t *testing.T, foreign string) func(t *testing.T) {
				testgit.IsolateProcess(t)
				idx := filepath.Join(foreign, ".git", "index")
				beforeIdx := testgit.SnapshotIndex(t, foreign, idx)
				t.Setenv("GIT_INDEX_FILE", idx)
				return func(t *testing.T) {
					if afterIdx := testgit.SnapshotIndex(t, foreign, idx); afterIdx != beforeIdx {
						t.Fatalf("foreign index mutated under index-only override:\nbefore: %q\nafter:  %q", beforeIdx, afterIdx)
					}
				}
			},
		},
		{
			name: "empty alternate index override",
			setup: func(t *testing.T, foreign string) func(t *testing.T) {
				testgit.IsolateProcess(t)
				alt := t.TempDir()
				testgit.Run(t, alt, "init", "-q")
				testgit.Run(t, alt, "read-tree", "--empty")
				altIdx := filepath.Join(alt, ".git", "index")
				beforeAlt := testgit.SnapshotRepo(t, alt)
				beforeAltIdx := testgit.SnapshotIndex(t, alt, altIdx)
				t.Setenv("GIT_INDEX_FILE", altIdx)
				return func(t *testing.T) {
					if afterAlt := testgit.SnapshotRepo(t, alt); !reflect.DeepEqual(beforeAlt, afterAlt) {
						t.Fatalf("alternate index repo mutated:\nbefore: %+v\nafter:  %+v", beforeAlt, afterAlt)
					}
					if afterAltIdx := testgit.SnapshotIndex(t, alt, altIdx); afterAltIdx != beforeAltIdx {
						t.Fatalf("alternate index mutated:\nbefore: %q\nafter:  %q", beforeAltIdx, afterAltIdx)
					}
				}
			},
		},
		{
			name: "full routing and distinct object dir",
			setup: func(t *testing.T, foreign string) func(t *testing.T) {
				testgit.IsolateProcess(t)
				distinctObj := filepath.Join(t.TempDir(), "objects")
				if err := os.MkdirAll(distinctObj, 0o755); err != nil {
					t.Fatal(err)
				}
				beforeExtraObj := testgit.SnapshotObjectsDir(t, distinctObj)
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
				t.Setenv("GIT_OBJECT_DIRECTORY", distinctObj)
				return func(t *testing.T) {
					afterExtraObj := testgit.SnapshotObjectsDir(t, distinctObj)
					if !reflect.DeepEqual(beforeExtraObj, afterExtraObj) {
						t.Fatalf("distinct GIT_OBJECT_DIRECTORY mutated: before=%v after=%v", beforeExtraObj, afterExtraObj)
					}
				}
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
			before := testgit.SnapshotRepo(t, foreign)

			verifyExtra := tc.setup(t, foreign)
			runActualEngineTests(t)

			after := testgit.SnapshotRepo(t, foreign)
			if !reflect.DeepEqual(before, after) {
				t.Fatalf("foreign scratch repo mutated under %s:\nbefore: %+v\nafter:  %+v", tc.name, before, after)
			}
			verifyExtra(t)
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

	out, err := git("ls-files", "--cached", "-z")
	if err != nil {
		t.Fatalf("production git ls-files with intentional GIT_INDEX_FILE: %v", err)
	}
	if got := strings.TrimRight(out, "\x00"); got != "alternate.go" {
		t.Fatalf("production git ls-files = %q, want %q (intentional GIT_INDEX_FILE must be honored)", got, "alternate.go")
	}
}
