package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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
	initRepo := func(file, body, helperBody string) string {
		dir := t.TempDir()
		testgit.Run(t, dir, "init", "-q")
		if err := os.WriteFile(filepath.Join(dir, file), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "mixed"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "mixed", "helper.py"), []byte(helperBody), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", file, "mixed/helper.py")
		testgit.Run(t, dir, "commit", "-qm", "base")
		return dir
	}
	repoA := initRepo("test_cwd.py", "def test_from_cwd():\n    assert True\n", "def helper():\n    return 1\n")
	repoB := initRepo("test_target.py", "def test_from_dir():\n    assert True\n", "def helper():\n    return 2\n")
	repoBHead := strings.TrimSpace(testgit.Run(t, repoB, "rev-parse", "HEAD"))

	// Make repoA dirty with an uncommitted test change and untracked test files
	// so any fallback to the process working directory leaks into repoB's scan.
	if err := os.WriteFile(filepath.Join(repoA, "test_cwd.py"), []byte("def test_from_cwd():\n    assert 1 == 1\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoA, "test_untracked_a.py"), []byte("def test_untracked_a():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repoA, "mixed", "test_mixed_a.py"), []byte("def test_mixed_a():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Chdir(repoA)
	testgit.IsolateProcess(t)

	plan, err := query.Compile([]query.Source{{
		Name: "const.yaml",
		Data: []byte("schema: thinmint.rules/v1\nrules:\n- id: C1\n  title: Constant\n  scope: test\n  severity: high\n  claim: cannot_fail\n  select: {from: test.checks, as: c, where: {fact: [check_operator, c, constant]}}\n  witness: source_span\n  risk: Constant.\n  advice: Check value.\n"),
	}}, Registry())
	if err != nil {
		t.Fatal(err)
	}

	// Clean repoB without Base: only repoB's test, no uncommitted test changes,
	// and no untracked warnings from repoA.
	repClean, err := Scan(plan, Options{Dir: repoB, Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB}) failed: %v", err)
	}
	if len(repClean.Groups) != 1 || repClean.Groups[0].Declaration.Path != "test_target.py" || repClean.Groups[0].Test != "test_from_dir" {
		t.Fatalf("Scan(Options{Dir: repoB}) = %+v, want only test_target.py::test_from_dir (not cwd repoA)", repClean.Groups)
	}
	if repClean.Run.UncommittedTestChanges {
		t.Fatalf("Scan(Options{Dir: repoB}) on clean B reported UncommittedTestChanges=true")
	}
	if len(repClean.Run.Warnings) != 0 {
		t.Fatalf("Scan(Options{Dir: repoB}) on B without untracked files reported warnings=%v, want none", repClean.Run.Warnings)
	}

	// Unchanged repoB with Base=HEAD: Run.Base matches repoB's HEAD and no group is reported.
	repUnchanged, err := Scan(plan, Options{Dir: repoB, Base: "HEAD", Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB, Base: HEAD}) on unchanged B failed: %v", err)
	}
	if repUnchanged.Run.Base != repoBHead {
		t.Fatalf("Scan(Options{Dir: repoB, Base: HEAD}) Run.Base = %q, want repoB HEAD %q", repUnchanged.Run.Base, repoBHead)
	}
	if len(repUnchanged.Groups) != 0 {
		t.Fatalf("Scan(Options{Dir: repoB, Base: HEAD}) on unchanged B = %+v, want no groups", repUnchanged.Groups)
	}

	// Named folder with mixed content when repoB has no untracked test in it:
	// Run.UnanalyzedPaths must be empty (must not report repoA's mixed/test_mixed_a.py).
	repMixedClean, err := Scan(plan, Options{Dir: repoB, Paths: []string{"mixed"}, Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB, Paths: [mixed]}) on clean B failed: %v", err)
	}
	if len(repMixedClean.Run.UnanalyzedPaths) != 0 {
		t.Fatalf("Scan(Options{Dir: repoB, Paths: [mixed]}) without untracked test in B reported UnanalyzedPaths=%+v, want none", repMixedClean.Run.UnanalyzedPaths)
	}

	// Put a different untracked test file in repoB's root and in repoB/mixed:
	// warnings and Run.UnanalyzedPaths must name ONLY repoB's files.
	if err := os.WriteFile(filepath.Join(repoB, "test_untracked_b.py"), []byte("def test_untracked_b():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repUntracked, err := Scan(plan, Options{Dir: repoB, Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB}) with untracked file in B failed: %v", err)
	}
	if len(repUntracked.Run.Warnings) != 1 || !strings.Contains(repUntracked.Run.Warnings[0], "test_untracked_b.py") || strings.Contains(repUntracked.Run.Warnings[0], "test_untracked_a.py") {
		t.Fatalf("Scan(Options{Dir: repoB}) warnings = %v, want only test_untracked_b.py", repUntracked.Run.Warnings)
	}

	if err := os.WriteFile(filepath.Join(repoB, "mixed", "test_mixed_b.py"), []byte("def test_mixed_b():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repMixedUntracked, err := Scan(plan, Options{Dir: repoB, Paths: []string{"mixed"}, Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB, Paths: [mixed]}) with untracked test in B failed: %v", err)
	}
	if len(repMixedUntracked.Run.UnanalyzedPaths) != 1 ||
		repMixedUntracked.Run.UnanalyzedPaths[0].Path != "mixed" ||
		!strings.Contains(repMixedUntracked.Run.UnanalyzedPaths[0].Reason, "mixed/test_mixed_b.py") ||
		strings.Contains(repMixedUntracked.Run.UnanalyzedPaths[0].Reason, "mixed/test_mixed_a.py") {
		t.Fatalf("Scan(Options{Dir: repoB, Paths: [mixed]}) UnanalyzedPaths = %+v, want only mixed/test_mixed_b.py", repMixedUntracked.Run.UnanalyzedPaths)
	}

	// Modify repoB's tracked test file: without Base, UncommittedTestChanges must be true.
	if err := os.WriteFile(filepath.Join(repoB, "test_target.py"), []byte("def test_from_dir():\n    assert 1 == 1\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	repDirty, err := Scan(plan, Options{Dir: repoB, Severity: "low"})
	if err != nil {
		t.Fatalf("Scan(Options{Dir: repoB}) on changed B failed: %v", err)
	}
	if !repDirty.Run.UncommittedTestChanges {
		t.Fatalf("Scan(Options{Dir: repoB}) on changed B reported UncommittedTestChanges=false, want true")
	}

	// Hostile inherited Git local env vars (including GIT_COMMON_DIR) pointing to repoA
	// must not redirect Options.Dir away from repoB (including base-commit lookup).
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
	if repEnv.Run.Base != repoBHead {
		t.Fatalf("Scan(Options{Dir: repoB, Base: HEAD}) Run.Base = %q, want repoB HEAD %q", repEnv.Run.Base, repoBHead)
	}
	if len(repEnv.Groups) != 1 || repEnv.Groups[0].Declaration.Path != "test_target.py" || repEnv.Groups[0].Test != "test_from_dir" || repEnv.Groups[0].Change != "modified" {
		t.Fatalf("Scan(Options{Dir: repoB, Base: HEAD}) under hostile GIT_COMMON_DIR = %+v, want modified test_target.py::test_from_dir", repEnv.Groups)
	}

	// Same relative untracked filename in both repoA and repoB (a test in one
	// and plain code in the other, in both directions), checked under the
	// hostile foreign GIT_* environment above and then without foreign GIT_*
	// variables.
	checkUntrackedIsolation := func(t *testing.T, label string) {
		t.Helper()
		// Root untracked warning must name repoB's untracked file and never repoA's.
		repRoot, err := Scan(plan, Options{Dir: repoB, Severity: "low"})
		if err != nil {
			t.Fatalf("%s: root scan failed: %v", label, err)
		}
		if len(repRoot.Run.Warnings) != 1 || !strings.Contains(repRoot.Run.Warnings[0], "test_untracked_b.py") || strings.Contains(repRoot.Run.Warnings[0], "test_untracked_a.py") {
			t.Fatalf("%s: root warnings = %v, want only test_untracked_b.py", label, repRoot.Run.Warnings)
		}

		// Remove mixed/test_mixed_b.py so only shared_candidate.py differentiates A vs B.
		_ = os.Remove(filepath.Join(repoB, "mixed", "test_mixed_b.py"))
		_ = os.Remove(filepath.Join(repoA, "mixed", "test_mixed_a.py"))

		// Direction 1: same filename mixed/shared_candidate.py is a unittest file
		// in repoA and plain code in repoB -> repoB must report no UnanalyzedPaths.
		const (
			testBody  = "import unittest\nclass SharedTest(unittest.TestCase):\n    def test_shared(self):\n        self.assertTrue(True)\n"
			plainBody = "def helper_only():\n    return 1\n"
		)
		if err := os.WriteFile(filepath.Join(repoA, "mixed", "shared_candidate.py"), []byte(testBody), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoB, "mixed", "shared_candidate.py"), []byte(plainBody), 0o600); err != nil {
			t.Fatal(err)
		}
		repDir1, err := Scan(plan, Options{Dir: repoB, Paths: []string{"mixed"}, Severity: "low"})
		if err != nil {
			t.Fatalf("%s: direction 1 scan failed: %v", label, err)
		}
		if len(repDir1.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("%s: direction 1 (A=test, B=plain) reported UnanalyzedPaths=%+v, want none", label, repDir1.Run.UnanalyzedPaths)
		}

		// Direction 2: same filename mixed/shared_candidate.py is plain code in
		// repoA and a unittest file in repoB -> repoB must report mixed/shared_candidate.py.
		if err := os.WriteFile(filepath.Join(repoA, "mixed", "shared_candidate.py"), []byte(plainBody), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(repoB, "mixed", "shared_candidate.py"), []byte(testBody), 0o600); err != nil {
			t.Fatal(err)
		}
		repDir2, err := Scan(plan, Options{Dir: repoB, Paths: []string{"mixed"}, Severity: "low"})
		if err != nil {
			t.Fatalf("%s: direction 2 scan failed: %v", label, err)
		}
		if len(repDir2.Run.UnanalyzedPaths) != 1 ||
			repDir2.Run.UnanalyzedPaths[0].Path != "mixed" ||
			!strings.Contains(repDir2.Run.UnanalyzedPaths[0].Reason, "mixed/shared_candidate.py") {
			t.Fatalf("%s: direction 2 (A=plain, B=test) UnanalyzedPaths=%+v, want mixed/shared_candidate.py", label, repDir2.Run.UnanalyzedPaths)
		}
	}

	// Hostile foreign GIT_* env is active here (pointing to repoA).
	checkUntrackedIsolation(t, "hostile GIT_* env")

	// Also verify the same-filename both-directions checks with clean process Git env.
	t.Run("clean process git env", func(t *testing.T) {
		testgit.IsolateProcess(t)
		checkUntrackedIsolation(t, "clean env")
	})
}

// TestUncommittedTestChangesAcrossObjectFormats verifies that blob OID matching
// against HEAD and base-revision reuse work in both SHA-1 and SHA-256 Git
// repositories.
func TestUncommittedTestChangesAcrossObjectFormats(t *testing.T) {
	plan, err := query.Compile([]query.Source{{
		Name: "const.yaml",
		Data: []byte("schema: thinmint.rules/v1\nrules:\n- id: C1\n  title: Constant\n  scope: test\n  severity: high\n  claim: cannot_fail\n  select: {from: test.checks, as: c, where: {fact: [check_operator, c, constant]}}\n  witness: source_span\n  risk: Constant.\n  advice: Check value.\n"),
	}}, Registry())
	if err != nil {
		t.Fatal(err)
	}

	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			dir := t.TempDir()
			testgit.Run(t, dir, "init", "-q", "--object-format="+format)
			testFile := filepath.Join(dir, "test_sample.py")
			if err := os.WriteFile(testFile, []byte("def test_const():\n    assert True\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			testgit.Run(t, dir, "add", "test_sample.py")
			testgit.Run(t, dir, "commit", "-qm", "base")

			clean, err := Scan(plan, Options{Dir: dir, Severity: "low"})
			if err != nil {
				t.Fatalf("clean %s scan failed: %v", format, err)
			}
			if clean.Run.UncommittedTestChanges {
				t.Fatalf("clean %s checkout reported UncommittedTestChanges=true, want false", format)
			}

			unchanged, err := Scan(plan, Options{Dir: dir, Base: "HEAD", Severity: "low"})
			if err != nil {
				t.Fatalf("unchanged %s Base=HEAD scan failed: %v", format, err)
			}
			if len(unchanged.Groups) != 0 {
				t.Fatalf("unchanged %s Base=HEAD scan reported %+v, want no groups", format, unchanged.Groups)
			}

			if err := os.WriteFile(testFile, []byte("def test_const():\n    assert 1 == 1\n    assert True\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			dirty, err := Scan(plan, Options{Dir: dir, Severity: "low"})
			if err != nil {
				t.Fatalf("changed %s scan failed: %v", format, err)
			}
			if !dirty.Run.UncommittedTestChanges {
				t.Fatalf("changed %s checkout reported UncommittedTestChanges=false, want true", format)
			}
		})
	}
}

func TestUncommittedTestChangesDetectsDeletedAndEmptiedTests(t *testing.T) {
	testgit.IsolateProcess(t)

	plan, err := query.Compile([]query.Source{{
		Name: "const.yaml",
		Data: []byte("schema: thinmint.rules/v1\nrules:\n- id: C1\n  title: Constant\n  scope: test\n  severity: high\n  claim: cannot_fail\n  select: {from: test.checks, as: c, where: {fact: [check_operator, c, constant]}}\n  witness: source_span\n  risk: Constant.\n  advice: Check value.\n"),
	}}, Registry())
	if err != nil {
		t.Fatal(err)
	}

	const (
		testA = "import unittest\nclass ATests(unittest.TestCase):\n    def test_a(self):\n        self.assertEqual(1 + 1, 2)\n"
		testB = "import unittest\nclass BTests(unittest.TestCase):\n    def test_b(self):\n        self.assertEqual(2 + 2, 4)\n"
		plain = "def helper():\n    return 42\n"
	)

	newRepo := func(t *testing.T) string {
		t.Helper()
		dir := t.TempDir()
		testgit.Run(t, dir, "init", "-q")
		if err := os.MkdirAll(filepath.Join(dir, "keep"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "other"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep", "suite_a.py"), []byte(testA), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "other", "suite_b.py"), []byte(testB), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep", "plain.py"), []byte(plain), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "base")
		return dir
	}

	t.Run("deleting committed test file sets UncommittedTestChanges", func(t *testing.T) {
		dir := newRepo(t)
		if err := os.Remove(filepath.Join(dir, "other", "suite_b.py")); err != nil {
			t.Fatal(err)
		}
		rep, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after deleting test file failed: %v", err)
		}
		if !rep.Run.UncommittedTestChanges {
			t.Fatalf("UncommittedTestChanges = false after deleting committed test file, want true")
		}
	})

	t.Run("deleting only plain file keeps UncommittedTestChanges false", func(t *testing.T) {
		dir := newRepo(t)
		if err := os.Remove(filepath.Join(dir, "keep", "plain.py")); err != nil {
			t.Fatal(err)
		}
		rep, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after deleting plain file failed: %v", err)
		}
		if rep.Run.UncommittedTestChanges {
			t.Fatalf("UncommittedTestChanges = true after deleting only plain file, want false")
		}
	})

	t.Run("removing all tests from committed test file sets UncommittedTestChanges", func(t *testing.T) {
		dir := newRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "keep", "suite_a.py"), []byte(plain), 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after emptying test file failed: %v", err)
		}
		if !rep.Run.UncommittedTestChanges {
			t.Fatalf("UncommittedTestChanges = false after removing all tests from committed test file, want true")
		}
	})

	t.Run("deleting test file outside Paths keeps UncommittedTestChanges false", func(t *testing.T) {
		dir := newRepo(t)
		if err := os.Remove(filepath.Join(dir, "other", "suite_b.py")); err != nil {
			t.Fatal(err)
		}
		rep, err := Scan(plan, Options{Dir: dir, Paths: []string{"keep"}, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan with Paths after deleting outside test file failed: %v", err)
		}
		if rep.Run.UncommittedTestChanges {
			t.Fatalf("UncommittedTestChanges = true when deleted test file is outside Paths, want false")
		}
	})

	t.Run("editing production file inheriting from another file classifies only changed file with no warning", func(t *testing.T) {
		dir := newRepo(t)
		const (
			baseMod  = "class BaseWidget:\n    pass\n"
			childMod = "from base_mod import BaseWidget\nclass ChildWidget(BaseWidget):\n    def value(self):\n        return 1\n"
		)
		if err := os.WriteFile(filepath.Join(dir, "keep", "base_mod.py"), []byte(baseMod), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep", "child_mod.py"), []byte(childMod), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add production inheritance")

		if err := os.WriteFile(filepath.Join(dir, "keep", "child_mod.py"), []byte(childMod+"\n# edit\n"), 0o600); err != nil {
			t.Fatal(err)
		}

		// Directly verify only the changed file is scheduled for HEAD classification.
		cur, err := snapshotOf(dir, "", nil, 1, nil, nil, newScanStorage())
		if err != nil {
			t.Fatalf("snapshotOf failed: %v", err)
		}
		head, err := commitRevision(dir, "HEAD")
		if err != nil {
			t.Fatalf("commitRevision failed: %v", err)
		}
		headEntries, headBad, err := baseTreeOIDs(dir, head, nil)
		if err != nil {
			t.Fatalf("baseTreeOIDs failed: %v", err)
		}
		candidates := headCandidatesForUncommittedCheck(cur, headEntries, headBad)
		if len(candidates) != 1 || candidates[0] != "keep/child_mod.py" {
			t.Fatalf("headCandidatesForUncommittedCheck = %v, want only [keep/child_mod.py]", candidates)
		}

		rep, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after editing inherited production file failed: %v", err)
		}
		if rep.Run.UncommittedTestChanges {
			t.Fatalf("UncommittedTestChanges = true after editing production file, want false")
		}
		if len(rep.Run.Warnings) != 0 {
			t.Fatalf("Warnings = %v, want none for existing production file", rep.Run.Warnings)
		}
	})

	t.Run("replacing imported-base test class with plain code warns", func(t *testing.T) {
		dir := newRepo(t)
		const (
			baseCase    = "import unittest\nclass SharedCase(unittest.TestCase):\n    pass\n"
			derivedCase = "from shared_case import SharedCase\nclass DerivedCase(SharedCase):\n    def test_inherited(self):\n        self.assertTrue(True)\n"
		)
		if err := os.WriteFile(filepath.Join(dir, "keep", "shared_case.py"), []byte(baseCase), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep", "derived_case.py"), []byte(derivedCase), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add inherited test class")

		if err := os.WriteFile(filepath.Join(dir, "keep", "derived_case.py"), []byte(plain), 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after replacing inherited test class with plain code failed: %v", err)
		}
		foundWarning := false
		for _, w := range rep.Run.Warnings {
			if strings.Contains(w, "keep/derived_case.py") {
				foundWarning = true
				break
			}
		}
		if !foundWarning {
			t.Fatalf("Warnings = %v, want warning naming keep/derived_case.py when imported-base test class is replaced with plain code", rep.Run.Warnings)
		}
	})

	t.Run("runner settings python_files applies to deleted and untracked check_ files", func(t *testing.T) {
		dir := newRepo(t)
		const (
			pytestIni = "[pytest]\npython_files = check_*.py\n"
			checkAPI  = "def test_api():\n    assert 1 + 1 == 2\n"
		)
		if err := os.WriteFile(filepath.Join(dir, "pytest.ini"), []byte(pytestIni), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep", "check_api.py"), []byte(checkAPI), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add pytest.ini and check_api.py")

		// 1. Deleting committed check_api.py (classified via pytest.ini python_files) sets UncommittedTestChanges.
		if err := os.Remove(filepath.Join(dir, "keep", "check_api.py")); err != nil {
			t.Fatal(err)
		}
		repDel, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after deleting check_api.py failed: %v", err)
		}
		if !repDel.Run.UncommittedTestChanges {
			t.Fatalf("UncommittedTestChanges = false after deleting check_api.py matched by pytest.ini, want true")
		}

		// 2. Restore check_api.py and add an untracked check_extra.py in a directory with no tracked tests
		// -> must be reported in UnanalyzedPaths as possible tests.
		testgit.Run(t, dir, "checkout", "--", "keep/check_api.py")
		if err := os.MkdirAll(filepath.Join(dir, "untracked_dir"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "untracked_dir", "plain.py"), []byte(plain), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", "untracked_dir/plain.py")
		testgit.Run(t, dir, "commit", "-qm", "add untracked_dir plain file")
		if err := os.WriteFile(filepath.Join(dir, "untracked_dir", "check_extra.py"), []byte(checkAPI), 0o600); err != nil {
			t.Fatal(err)
		}
		repUntracked, err := Scan(plan, Options{Dir: dir, Paths: []string{"untracked_dir"}, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan with untracked check_extra.py failed: %v", err)
		}
		foundUntracked := false
		for _, u := range repUntracked.Run.UnanalyzedPaths {
			if strings.Contains(u.Reason, "untracked_dir/check_extra.py") {
				foundUntracked = true
				break
			}
		}
		if !foundUntracked {
			t.Fatalf("untracked untracked_dir/check_extra.py matched by pytest.ini was not reported in UnanalyzedPaths: %+v",
				repUntracked.Run.UnanalyzedPaths)
		}
	})

	t.Run("broken pyproject.toml only leaves governed files unknown", func(t *testing.T) {
		dir := newRepo(t)
		const (
			brokenToml = "[tool.pytest.ini_options\npython_files = [unterminated\n"
			goHelper   = "package helper\n\nfunc Value() int { return 1 }\n"
		)
		if err := os.MkdirAll(filepath.Join(dir, "fixtures", "broken"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(dir, "elsewhere"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fixtures", "broken", "pyproject.toml"), []byte(brokenToml), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "fixtures", "broken", "seed.py"), []byte(plain), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "elsewhere", "seed.py"), []byte(plain), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add broken pyproject.toml fixture")

		// Plain untracked Go and Python files in another folder must NOT be treated as possible tests.
		if err := os.WriteFile(filepath.Join(dir, "elsewhere", "helper.go"), []byte(goHelper), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "elsewhere", "util.py"), []byte(plain), 0o600); err != nil {
			t.Fatal(err)
		}
		repElsewhere, err := Scan(plan, Options{Dir: dir, Paths: []string{"elsewhere"}, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan elsewhere with broken pyproject.toml elsewhere failed: %v", err)
		}
		if len(repElsewhere.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("UnanalyzedPaths for elsewhere = %+v, want none when broken pyproject.toml is in fixtures/broken",
				repElsewhere.Run.UnanalyzedPaths)
		}

		// Plain untracked Python file (non-test_* name containing a test_ function whose
		// selection depends on python_files) below the broken pyproject.toml IS unknown.
		const candidatePy = "def test_under_broken_config():\n    assert 1 + 1 == 2\n"
		if err := os.WriteFile(filepath.Join(dir, "fixtures", "broken", "util.py"), []byte(candidatePy), 0o600); err != nil {
			t.Fatal(err)
		}
		repBroken, err := Scan(plan, Options{Dir: dir, Paths: []string{"fixtures/broken"}, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan fixtures/broken failed: %v", err)
		}
		foundBelow := false
		for _, u := range repBroken.Run.UnanalyzedPaths {
			if strings.Contains(u.Reason, "fixtures/broken/util.py") {
				foundBelow = true
				break
			}
		}
		if !foundBelow {
			t.Fatalf("fixtures/broken/util.py below broken pyproject.toml was not reported as unknown in UnanalyzedPaths: %+v",
				repBroken.Run.UnanalyzedPaths)
		}
	})

	t.Run("deleting file whose test class inherits from another file warns instead of staying silent", func(t *testing.T) {
		const (
			baseCase    = "import unittest\nclass SharedCase(unittest.TestCase):\n    pass\n"
			derivedCase = "from shared_case import SharedCase\nclass DerivedCase(SharedCase):\n    def test_inherited(self):\n        self.assertTrue(True)\n"
			wantWarn    = "could not determine whether it held tests at HEAD"
		)
		checkWarnOrFlag := func(t *testing.T, label string, rep *Report) {
			t.Helper()
			if rep.Run.UncommittedTestChanges {
				return
			}
			for _, w := range rep.Run.Warnings {
				if strings.Contains(w, "keep/derived_case.py") && strings.Contains(w, wantWarn) {
					return
				}
			}
			t.Fatalf("%s: UncommittedTestChanges = false and Warnings = %v, want warning naming keep/derived_case.py with %q or flag true", label, rep.Run.Warnings, wantWarn)
		}

		dir := newRepo(t)
		if err := os.WriteFile(filepath.Join(dir, "keep", "shared_case.py"), []byte(baseCase), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep", "derived_case.py"), []byte(derivedCase), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add inherited test class")

		// Unstaged deletion must still emit the exact HEAD uncertainty warning (or flag true).
		if err := os.Remove(filepath.Join(dir, "keep", "derived_case.py")); err != nil {
			t.Fatal(err)
		}
		repUnstaged, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after unstaged deletion of inherited test file failed: %v", err)
		}
		checkWarnOrFlag(t, "unstaged deletion", repUnstaged)

		// Staged deletion must also emit the exact HEAD uncertainty warning (or flag true).
		testgit.Run(t, dir, "rm", "-q", "keep/derived_case.py")
		repStaged, err := Scan(plan, Options{Dir: dir, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan after staged deletion of inherited test file failed: %v", err)
		}
		checkWarnOrFlag(t, "staged deletion", repStaged)
	})

	t.Run("unstaged deleted pytest.ini leaves governed untracked files unknown and incomplete", func(t *testing.T) {
		dir := newRepo(t)
		const (
			pytestIni = "[pytest]\npython_files = check_*.py\n"
			testAPI   = "def test_api():\n    assert 1 + 1 == 2\n"
		)
		for _, sub := range []string{"pkg", "util_pkg"} {
			if err := os.MkdirAll(filepath.Join(dir, sub), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, sub, "helper.py"), []byte(plain), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.WriteFile(filepath.Join(dir, "pytest.ini"), []byte(pytestIni), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add pytest.ini and tracked helper files")

		if err := os.WriteFile(filepath.Join(dir, "pkg", "test_api.py"), []byte(testAPI), 0o600); err != nil {
			t.Fatal(err)
		}
		// util.py is left out by pytest defaults (test_*.py), distinguishing
		// "unknown due to missing settings" from "default pytest settings".
		if err := os.WriteFile(filepath.Join(dir, "util_pkg", "util.py"), []byte(testAPI), 0o600); err != nil {
			t.Fatal(err)
		}

		hasUnanalyzed := func(rep *Report, folder, needle string) bool {
			for _, u := range rep.Run.UnanalyzedPaths {
				if u.Path == folder && strings.Contains(u.Reason, needle) {
					return true
				}
			}
			return false
		}

		// Control 1: with pytest.ini (check_*.py) present, neither test_api.py nor util.py is reported.
		for _, tc := range []struct{ folder, file string }{
			{"pkg", "pkg/test_api.py"},
			{"util_pkg", "util_pkg/util.py"},
		} {
			rep, err := Scan(plan, Options{Dir: dir, Paths: []string{tc.folder}, Severity: "low"})
			if err != nil {
				t.Fatalf("Scan %s with pytest.ini present failed: %v", tc.folder, err)
			}
			if hasUnanalyzed(rep, tc.folder, tc.file) {
				t.Fatalf("with pytest.ini present, %s was unexpectedly reported: %+v", tc.file, rep.Run.UnanalyzedPaths)
			}
		}

		// Control 2: delete pytest.ini from working tree without staging.
		// Working settings must record nil (unknown) rather than falling back to index or defaults:
		// BOTH pkg/test_api.py AND util_pkg/util.py must be reported and mark the run incomplete.
		if err := os.Remove(filepath.Join(dir, "pytest.ini")); err != nil {
			t.Fatal(err)
		}
		for _, tc := range []struct{ folder, file string }{
			{"pkg", "pkg/test_api.py"},
			{"util_pkg", "util_pkg/util.py"},
		} {
			rep, err := Scan(plan, Options{Dir: dir, Paths: []string{tc.folder}, Severity: "low"})
			if err != nil {
				t.Fatalf("Scan %s after unstaged deletion of pytest.ini failed: %v", tc.folder, err)
			}
			if !hasUnanalyzed(rep, tc.folder, tc.file) {
				t.Fatalf("after unstaged deletion of pytest.ini, %s was not reported in UnanalyzedPaths: %+v", tc.file, rep.Run.UnanalyzedPaths)
			}
			if !rep.Run.Incomplete(true) {
				t.Fatalf("after unstaged deletion of pytest.ini on %s, Run.Incomplete(true) = false, want true", tc.folder)
			}
		}

		// Control 3: stage the deletion of pytest.ini -> pytest defaults apply:
		// pkg/test_api.py is reported, while util_pkg/util.py is left out.
		testgit.Run(t, dir, "rm", "-q", "pytest.ini")
		repPkg, err := Scan(plan, Options{Dir: dir, Paths: []string{"pkg"}, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan pkg after staged deletion of pytest.ini failed: %v", err)
		}
		if !hasUnanalyzed(repPkg, "pkg", "pkg/test_api.py") {
			t.Fatalf("after staged deletion of pytest.ini, pkg/test_api.py was not reported in UnanalyzedPaths: %+v", repPkg.Run.UnanalyzedPaths)
		}
		if !repPkg.Run.Incomplete(true) {
			t.Fatalf("after staged deletion of pytest.ini on pkg, Run.Incomplete(true) = false, want true")
		}
		repUtil, err := Scan(plan, Options{Dir: dir, Paths: []string{"util_pkg"}, Severity: "low"})
		if err != nil {
			t.Fatalf("Scan util_pkg after staged deletion of pytest.ini failed: %v", err)
		}
		if hasUnanalyzed(repUtil, "util_pkg", "util_pkg/util.py") {
			t.Fatalf("after staged deletion of pytest.ini, util_pkg/util.py was unexpectedly reported under defaults: %+v", repUtil.Run.UnanalyzedPaths)
		}
	})

	t.Run("missing working file read from index uses index settings rather than working settings", func(t *testing.T) {
		const testAPI = "def test_api():\n    assert 1 + 1 == 2\n"

		// Forward: index has check_api.py + python_files=check_*.py; working tree deletes
		// check_api.py and changes pytest.ini to test_*.py. Naming check_api.py must use
		// index settings -> named gap and incomplete run.
		dirFwd := newRepo(t)
		if err := os.MkdirAll(filepath.Join(dirFwd, "idxpkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirFwd, "pytest.ini"), []byte("[pytest]\npython_files = check_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirFwd, "idxpkg", "check_api.py"), []byte(testAPI), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dirFwd, "add", ".")
		testgit.Run(t, dirFwd, "commit", "-qm", "commit check_api.py with check_*.py")
		if err := os.Remove(filepath.Join(dirFwd, "idxpkg", "check_api.py")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirFwd, "pytest.ini"), []byte("[pytest]\npython_files = test_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		repFwd, err := Scan(plan, Options{Dir: dirFwd, Paths: []string{"idxpkg/check_api.py"}, Severity: "low"})
		if err != nil {
			t.Fatalf("forward Scan failed: %v", err)
		}
		foundNamed := false
		for _, u := range repFwd.Run.UnanalyzedPaths {
			if u.Path == "idxpkg/check_api.py" {
				foundNamed = true
				break
			}
		}
		if !foundNamed {
			t.Fatalf("forward: expected idxpkg/check_api.py in UnanalyzedPaths using index settings, got %+v", repFwd.Run.UnanalyzedPaths)
		}
		if !repFwd.Run.Incomplete(true) {
			t.Fatalf("forward: Run.Incomplete(true) = false, want true")
		}

		// Reverse: index has check_api.py + python_files=test_*.py; working tree deletes
		// check_api.py and changes pytest.ini to check_*.py. Index settings leave check_api.py
		// out -> no gap and complete run.
		dirRev := newRepo(t)
		if err := os.MkdirAll(filepath.Join(dirRev, "idxpkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirRev, "pytest.ini"), []byte("[pytest]\npython_files = test_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirRev, "idxpkg", "check_api.py"), []byte(testAPI), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dirRev, "add", ".")
		testgit.Run(t, dirRev, "commit", "-qm", "commit check_api.py with test_*.py")
		if err := os.Remove(filepath.Join(dirRev, "idxpkg", "check_api.py")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirRev, "pytest.ini"), []byte("[pytest]\npython_files = check_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		repRev, err := Scan(plan, Options{Dir: dirRev, Paths: []string{"idxpkg/check_api.py"}, Severity: "low"})
		if err != nil {
			t.Fatalf("reverse Scan failed: %v", err)
		}
		if len(repRev.Run.UnanalyzedPaths) != 0 {
			t.Fatalf("reverse: expected no UnanalyzedPaths when index settings exclude check_api.py, got %+v", repRev.Run.UnanalyzedPaths)
		}
		if repRev.Run.Incomplete(true) {
			t.Fatalf("reverse: Run.Incomplete(true) = true, want false")
		}

		// Distinct HEAD, index, and working tree: index settings decide the outcome.
		// HEAD excludes check_api.py (test_*.py) while holding a test; index includes
		// check_api.py (check_*.py) with different test content; working tree removes
		// check_api.py and changes pytest.ini to spec_*.py. Reading index settings
		// reports check_api.py; reading HEAD or working settings would omit it.
		dirSettings := newRepo(t)
		if err := os.MkdirAll(filepath.Join(dirSettings, "idxpkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirSettings, "pytest.ini"), []byte("[pytest]\npython_files = test_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirSettings, "idxpkg", "check_api.py"), []byte("def test_head():\n    assert 1 + 1 == 2\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dirSettings, "add", ".")
		testgit.Run(t, dirSettings, "commit", "-qm", "commit head settings and file")
		if err := os.WriteFile(filepath.Join(dirSettings, "pytest.ini"), []byte("[pytest]\npython_files = check_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirSettings, "idxpkg", "check_api.py"), []byte("def test_index():\n    assert 2 + 2 == 4\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dirSettings, "add", "pytest.ini", "idxpkg/check_api.py")
		if err := os.Remove(filepath.Join(dirSettings, "idxpkg", "check_api.py")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirSettings, "pytest.ini"), []byte("[pytest]\npython_files = spec_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		repSettings, err := Scan(plan, Options{Dir: dirSettings, Paths: []string{"idxpkg/check_api.py"}, Severity: "low"})
		if err != nil {
			t.Fatalf("distinct HEAD/index/working settings Scan failed: %v", err)
		}
		foundSettings := false
		for _, u := range repSettings.Run.UnanalyzedPaths {
			if u.Path == "idxpkg/check_api.py" {
				foundSettings = true
				break
			}
		}
		if !foundSettings {
			t.Fatalf("distinct HEAD/index/working settings: expected idxpkg/check_api.py in UnanalyzedPaths using index settings, got %+v", repSettings.Run.UnanalyzedPaths)
		}
		if !repSettings.Run.Incomplete(true) {
			t.Fatalf("distinct HEAD/index/working settings: Run.Incomplete(true) = false, want true")
		}

		// Distinct HEAD, index, and working tree: index blob content decides the outcome.
		// HEAD and index pytest.ini both exclude check_api.py by filename (test_*.py vs
		// other_*.py), while HEAD has plain helper code and index stages a unittest
		// TestCase; working tree removes check_api.py and changes pytest.ini to spec_*.py.
		// Reading the index blob detects the unittest test and reports check_api.py;
		// reading the HEAD blob would omit it.
		dirContent := newRepo(t)
		if err := os.MkdirAll(filepath.Join(dirContent, "idxpkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirContent, "pytest.ini"), []byte("[pytest]\npython_files = test_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirContent, "idxpkg", "check_api.py"), []byte("HELPER = 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dirContent, "add", ".")
		testgit.Run(t, dirContent, "commit", "-qm", "commit head helper without tests")
		if err := os.WriteFile(filepath.Join(dirContent, "pytest.ini"), []byte("[pytest]\npython_files = other_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		const unittestIndex = "import unittest\n\nclass CheckAPITest(unittest.TestCase):\n    def test_index(self):\n        self.assertEqual(2 + 2, 4)\n"
		if err := os.WriteFile(filepath.Join(dirContent, "idxpkg", "check_api.py"), []byte(unittestIndex), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dirContent, "add", "pytest.ini", "idxpkg/check_api.py")
		if err := os.Remove(filepath.Join(dirContent, "idxpkg", "check_api.py")); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dirContent, "pytest.ini"), []byte("[pytest]\npython_files = spec_*.py\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		repContent, err := Scan(plan, Options{Dir: dirContent, Paths: []string{"idxpkg/check_api.py"}, Severity: "low"})
		if err != nil {
			t.Fatalf("distinct HEAD/index/working content Scan failed: %v", err)
		}
		foundContent := false
		for _, u := range repContent.Run.UnanalyzedPaths {
			if u.Path == "idxpkg/check_api.py" {
				foundContent = true
				break
			}
		}
		if !foundContent {
			t.Fatalf("distinct HEAD/index/working content: expected idxpkg/check_api.py in UnanalyzedPaths using index blob, got %+v", repContent.Run.UnanalyzedPaths)
		}
		if !repContent.Run.Incomplete(true) {
			t.Fatalf("distinct HEAD/index/working content: Run.Incomplete(true) = false, want true")
		}
	})

	t.Run("HEAD blob check streams without holding all changed files and stops on first test", func(t *testing.T) {
		dir := newRepo(t)
		const totalFiles = 40
		pad := strings.Repeat("x", 16<<10)
		for i := range totalFiles {
			name := fmt.Sprintf("mod_%02d.py", i)
			content := fmt.Sprintf("VALUE_%d = %q\n", i, pad)
			if err := os.WriteFile(filepath.Join(dir, "other", name), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add 40 plain files")

		// Modify all 40 files so all 40 are changed HEAD candidates.
		for i := range totalFiles {
			name := fmt.Sprintf("mod_%02d.py", i)
			if err := os.WriteFile(filepath.Join(dir, "other", name), []byte("VALUE = 1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
		}

		cur, err := snapshotOf(dir, "", nil, 1, nil, nil, newScanStorage())
		if err != nil {
			t.Fatalf("snapshotOf failed: %v", err)
		}

		// After each delivered blob, wait up to a bounded deadline for earlier buffers'
		// asynchronous cleanups to run; fail only if the deadline expires with >1 live.
		waitUntilReleased := func(live *atomic.Int64, limit int64, timeout time.Duration) bool {
			deadline := time.Now().Add(timeout)
			for live.Load() > limit {
				runtime.GC()
				runtime.Gosched()
				if live.Load() <= limit {
					return true
				}
				if time.Now().After(deadline) {
					return false
				}
				time.Sleep(time.Millisecond)
			}
			return true
		}

		var live atomic.Int64
		var delivered atomic.Int64
		var releaseErr error
		trackingReader := func(d string, count int, source func(int) (string, int), emit func(int, []byte) error) error {
			return blobs(d, count, source, func(i int, b []byte) error {
				delivered.Add(1)
				if len(b) > 0 {
					live.Add(1)
					runtime.AddCleanup(&b[0], func(_ struct{}) {
						live.Add(-1)
					}, struct{}{})
				}
				err := emit(i, b)
				b = nil
				if err == nil && !waitUntilReleased(&live, 1, 2*time.Second) {
					releaseErr = fmt.Errorf("file index %d (delivered=%d): earlier HEAD blob buffers were not released within deadline (live=%d)", i, delivered.Load(), live.Load())
					return releaseErr
				}
				return err
			})
		}

		uncommitted, warnings, err := checkUncommittedTestChangesWithBlobs(Options{Dir: dir, Severity: "low"}, cur, newScanStorage(), trackingReader)
		if releaseErr != nil {
			t.Fatal(releaseErr)
		}
		if err != nil {
			t.Fatalf("checkUncommittedTestChangesWithBlobs failed: %v", err)
		}
		if uncommitted || len(warnings) != 0 {
			t.Fatalf("got uncommitted=%v warnings=%v, want false and no warnings", uncommitted, warnings)
		}
		if got := delivered.Load(); got != totalFiles {
			t.Fatalf("delivered = %d, want %d", got, totalFiles)
		}

		// Early-stop check: delete the first test file (keep/suite_a.py sorts before other/mod_00.py)
		// and verify streaming stops after judging keep/suite_a.py without reading all 40 other/mod_* files.
		testgit.Run(t, dir, "rm", "-q", "keep/suite_a.py")
		cur2, err := snapshotOf(dir, "", nil, 1, nil, nil, newScanStorage())
		if err != nil {
			t.Fatalf("snapshotOf after deleting suite_a.py failed: %v", err)
		}
		delivered.Store(0)
		uncommitted2, _, err := checkUncommittedTestChangesWithBlobs(Options{Dir: dir, Severity: "low"}, cur2, newScanStorage(), trackingReader)
		if err != nil {
			t.Fatalf("checkUncommittedTestChangesWithBlobs early-stop failed: %v", err)
		}
		if !uncommitted2 {
			t.Fatal("uncommitted = false after deleting keep/suite_a.py, want true")
		}
		if got := delivered.Load(); got != 1 {
			t.Fatalf("delivered = %d after first candidate held tests, want 1 (early stop)", got)
		}
	})

	t.Run("HEAD blob hitting storage limit warns without stopping the scan", func(t *testing.T) {
		dir := newRepo(t)
		const pad = 32 << 10
		big := "import unittest\nclass BigTests(unittest.TestCase):\n    def test_big(self):\n        self.assertEqual(1, 1)" + strings.Repeat(" ", pad) + "\n"
		if err := os.WriteFile(filepath.Join(dir, "other", "big_suite.py"), []byte(big), 0o600); err != nil {
			t.Fatal(err)
		}
		testgit.Run(t, dir, "add", ".")
		testgit.Run(t, dir, "commit", "-qm", "add large test file")

		testgit.Run(t, dir, "rm", "-q", "other/big_suite.py")
		// Tight storage fits the remaining small files in current, but classifying
		// HEAD's large deleted blob hits the storage limit.
		rep, err := scan(plan, Options{Dir: dir, Severity: "low", Workers: 1}, syntax.NewStorage(pad/2, syntax.ArrayLimit), graph.FileLimit)
		if err != nil {
			t.Fatalf("scan stopped on HEAD blob limit: %v", err)
		}
		foundWarning := false
		for _, w := range rep.Run.Warnings {
			if strings.Contains(w, "other/big_suite.py") {
				foundWarning = true
				break
			}
		}
		if !foundWarning {
			t.Fatalf("Warnings = %v, want warning naming other/big_suite.py when HEAD blob hits limit", rep.Run.Warnings)
		}
	})
}
