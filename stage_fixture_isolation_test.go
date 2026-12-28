package main

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestScanRevisionsIsolatedFromInheritedGitObjectDir(t *testing.T) {
	base := map[string]string{
		"test_check.py": "def test_exact():\n    assert compute(1) == 2\n",
	}
	working := map[string]string{
		"test_check.py": "def test_exact():\n    assert compute(1) > 0\n",
	}

	testgit.IsolateProcess(t)
	control := scanRevisions(t, base, working, "T501")
	if len(control.Groups) != 1 || control.Groups[0].Declaration.Path != "test_check.py" || control.Groups[0].Test != "test_exact" || len(control.Groups[0].Findings) == 0 {
		t.Fatalf("clean control expected finding for test_check.py::test_exact, got %+v", control.Groups)
	}
	wantFindingID := control.Groups[0].Findings[0].ID
	wantRuleID := control.Groups[0].Findings[0].Rule.ID
	if wantFindingID == "" || wantRuleID == "" {
		t.Fatalf("clean control missing finding/rule identity: %+v", control.Groups[0].Findings[0])
	}

	cases := []struct {
		name  string
		apply func(t *testing.T, foreign string)
	}{
		{
			name: "inherited GIT_OBJECT_DIRECTORY",
			apply: func(t *testing.T, foreign string) {
				testgit.IsolateProcess(t)
				t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(foreign, ".git", "objects"))
			},
		},
		{
			name: "inherited GIT_OBJECT_DIRECTORY with dir worktree index common",
			apply: func(t *testing.T, foreign string) {
				testgit.IsolateProcess(t)
				t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_WORK_TREE", foreign)
				t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))
				t.Setenv("GIT_COMMON_DIR", filepath.Join(foreign, ".git"))
				t.Setenv("GIT_OBJECT_DIRECTORY", filepath.Join(foreign, ".git", "objects"))
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			foreign := t.TempDir()
			testgit.Run(t, foreign, "init", "-q")
			if err := os.WriteFile(filepath.Join(foreign, "test_check.py"), []byte("def test_foreign_decoy():\n    assert True\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			testgit.Run(t, foreign, "add", ".")
			testgit.Run(t, foreign, "commit", "-qm", "foreign")
			foreignBefore := testgit.SnapshotRepo(t, foreign)

			tc.apply(t, foreign)

			got := scanRevisions(t, base, working, "T501")
			if got.Run.Base == "" || got.Run.Base == foreignBefore.Commits {
				t.Fatalf("isolated scanRevisions base = %q, must be distinct from foreign %q", got.Run.Base, foreignBefore.Commits)
			}
			if len(got.Groups) != 1 {
				t.Fatalf("isolated scanRevisions groups = %d (%+v), want 1", len(got.Groups), got.Groups)
			}
			g := got.Groups[0]
			if g.Declaration.Path != "test_check.py" || g.Test != "test_exact" || len(g.Findings) == 0 || g.Findings[0].ID != wantFindingID || g.Findings[0].Rule.ID != wantRuleID {
				t.Fatalf("isolated scanRevisions group = %+v, want path=test_check.py test=test_exact finding_id=%q rule_id=%q", g, wantFindingID, wantRuleID)
			}

			foreignAfter := testgit.SnapshotRepo(t, foreign)
			if !reflect.DeepEqual(foreignBefore, foreignAfter) {
				t.Fatalf("foreign scratch repo mutated under %s:\nbefore: %+v\nafter:  %+v", tc.name, foreignBefore, foreignAfter)
			}
		})
	}
}
