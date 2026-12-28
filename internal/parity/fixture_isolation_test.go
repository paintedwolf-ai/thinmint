package parity

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func TestScanRealFixtureIsolatedFromInheritedGitEnv(t *testing.T) {
	files := map[string]string{
		"test_target.py": "def test_always_true():\n    assert True\n",
	}
	testgit.IsolateProcess(t)
	controlRep, _ := scanRealFixture(t, files, nil)
	if len(controlRep.Groups) != 1 || controlRep.Groups[0].Declaration.Path != "test_target.py" || controlRep.Groups[0].Test != "test_always_true" || len(controlRep.Groups[0].Findings) == 0 {
		t.Fatalf("clean control expected finding for test_target.py::test_always_true, got %+v", controlRep.Groups)
	}
	wantFindingID := controlRep.Groups[0].Findings[0].ID
	wantRuleID := controlRep.Groups[0].Findings[0].Rule.ID
	if wantFindingID == "" || wantRuleID == "" {
		t.Fatalf("clean control missing finding/rule identity: %+v", controlRep.Groups[0].Findings[0])
	}

	// Build a distinct foreign scratch repo containing the SAME relative path
	// with different contents (a decoy test name) so misrouting is observable.
	foreign := t.TempDir()
	testgit.Run(t, foreign, "init", "-q")
	if err := os.WriteFile(filepath.Join(foreign, "test_target.py"), []byte("def test_foreign_decoy():\n    assert True\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, foreign, "add", ".")
	testgit.Run(t, foreign, "commit", "-qm", "foreign")

	testgit.IsolateProcess(t)
	t.Setenv("GIT_DIR", filepath.Join(foreign, ".git"))
	t.Setenv("GIT_WORK_TREE", foreign)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(foreign, ".git", "index"))

	isolatedRep, _ := scanRealFixture(t, files, nil)
	if len(isolatedRep.Groups) != 1 {
		t.Fatalf("isolated scanRealFixture groups = %d (%+v), want 1", len(isolatedRep.Groups), isolatedRep.Groups)
	}
	g := isolatedRep.Groups[0]
	if g.Declaration.Path != "test_target.py" || g.Test != "test_always_true" || len(g.Findings) == 0 || g.Findings[0].ID != wantFindingID || g.Findings[0].Rule.ID != wantRuleID {
		t.Fatalf("isolated scanRealFixture group = %+v, want path=test_target.py test=test_always_true finding_id=%q rule_id=%q", g, wantFindingID, wantRuleID)
	}
}
