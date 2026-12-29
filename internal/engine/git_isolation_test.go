package engine

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/query"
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

	out, err := git("ls-files", "", "--cached", "-z")
	if err != nil {
		t.Fatalf("production git ls-files with intentional GIT_INDEX_FILE: %v", err)
	}
	if got := strings.TrimRight(out, "\x00"); got != "alternate.go" {
		t.Fatalf("production git ls-files = %q, want %q (intentional GIT_INDEX_FILE must be honored)", got, "alternate.go")
	}
}

// TestScanOptionsDirIgnoresProcessWorkingDirectory verifies that Options.Dir
// scans the specified repository even when the process working directory is a
// different Git repository.
func TestScanOptionsDirIgnoresProcessWorkingDirectory(t *testing.T) {
	initRepo := func(file, body string) string {
		dir := t.TempDir()
		testgit.Run(t, dir, "init", "-q")
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", file)
		testgit.Run(t, dir, "commit", "-qm", "base")
		return dir
	}
	repoA := initRepo("test_cwd.py", "def test_from_cwd():\n    assert True\n")
	repoB := initRepo("test_target.py", "def test_from_dir():\n    assert True\n")

	t.Chdir(repoA)
	testgit.IsolateProcess(t)

	plan, err := query.Compile([]query.Source{{
		Name: "const.yaml",
		Data: []byte("schema: thinmint.rules/v1\nrules:\n- id: C1\n  title: Constant\n  scope: test\n  severity: high\n  claim: cannot_fail\n  select: {from: test.checks, as: c, where: {fact: [check_operator, c, constant]}}\n  witness: source_span\n  risk: Constant.\n  advice: Check value.\n"),
	}}, Registry())
	if err != nil {
		t.Fatal(err)
	}

	rep, err := Scan(plan, Options{Dir: repoB, Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB}) failed: %v", err)
	}
	if len(rep.Groups) != 1 || rep.Groups[0].Declaration.Path != "test_target.py" || rep.Groups[0].Test != "test_from_dir" {
		t.Fatalf("Scan(Options{Dir: repoB}) = %+v, want only test_target.py::test_from_dir (not cwd repoA)", rep.Groups)
	}

	// Hostile inherited Git local env vars (including GIT_COMMON_DIR) pointing to repoA
	// must not redirect Options.Dir away from repoB (including base-commit lookup).
	if err := os.WriteFile(filepath.Join(repoB, "test_target.py"), []byte("def test_from_dir():\n    assert 1 == 1\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, repoB, "add", "test_target.py")
	t.Setenv("GIT_COMMON_DIR", filepath.Join(repoA, ".git"))
	t.Setenv("GIT_DIR", filepath.Join(repoA, ".git"))
	t.Setenv("GIT_WORK_TREE", repoA)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(repoA, ".git", "index"))
	t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(repoA, ".git", "objects"))
	repEnv, err := Scan(plan, Options{Dir: repoB, Base: "HEAD", Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB, Base: HEAD}) under hostile GIT_COMMON_DIR failed: %v", err)
	}
	if len(repEnv.Groups) != 1 || repEnv.Groups[0].Declaration.Path != "test_target.py" || repEnv.Groups[0].Test != "test_from_dir" {
		t.Fatalf("Scan(Options{Dir: repoB, Base: HEAD}) under hostile GIT_COMMON_DIR = %+v, want only test_target.py::test_from_dir", repEnv.Groups)
	}
}
