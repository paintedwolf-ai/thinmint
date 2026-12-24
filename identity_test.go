package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func initIdentityRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	for rel, body := range files {
		full := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")
	return dir
}

func scanIdentityDir(t *testing.T, dir string) *engine.Report {
	t.Helper()
	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })
	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestFindingIdentityStability(t *testing.T) {
	baseFile := `package sample

import "testing"

func TestWeak(t *testing.T) {
	items := []int{}
	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}

func TestUnrelated(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("bad")
	}
}
`
	editedFile := `package sample

import "testing"



func TestWeak(t *testing.T) {
	items := []int{}

	for _, x := range items {
		if x != 1 {
			t.Fatalf("got %d", x)
		}
	}
}

func TestUnrelatedRenamed(t *testing.T) {
	if 1+1 != 2 {
		t.Fatal("bad")
	}
}
`
	changedExprFile := `package sample

import "testing"

func TestWeak(t *testing.T) {
	if 1 == 1 {
		t.Log("changed")
	}
}
`

	scanIDs := func(src string) map[string]string {
		dir := initIdentityRepo(t, map[string]string{"sample_test.go": src})
		rep := scanIdentityDir(t, dir)
		out := map[string]string{}
		for _, g := range rep.Groups {
			if g.Test != "TestWeak" {
				continue
			}
			for _, f := range g.Findings {
				out[f.Rule.ID] = f.ID
			}
		}
		return out
	}

	baseIDs := scanIDs(baseFile)
	if len(baseIDs) == 0 {
		t.Fatal("expected findings on TestWeak")
	}
	editedIDs := scanIDs(editedFile)
	if len(editedIDs) != len(baseIDs) {
		t.Fatalf("edited findings count = %d, want %d", len(editedIDs), len(baseIDs))
	}
	for ruleID, id := range baseIDs {
		if editedIDs[ruleID] != id {
			t.Fatalf("rule %s identity changed across blank line/reformat/unrelated rename: %s -> %s", ruleID, id, editedIDs[ruleID])
		}
	}

	// Changing the checked expression changes the finding set/identity.
	changedIDs := scanIDs(changedExprFile)
	for ruleID, id := range changedIDs {
		if baseIDs[ruleID] == id {
			t.Fatalf("rule %s kept identical ID %s after checked expression changed", ruleID, id)
		}
	}

	// Duplicate bindings in one declaration must produce unique IDs in source order.
	dupFile := `def test_dup_bindings():
    assert True
    assert True
`
	dupDir := initIdentityRepo(t, map[string]string{"test_dup_bindings.py": dupFile})
	dupRep := scanIdentityDir(t, dupDir)
	seen := map[string]bool{}
	for _, g := range dupRep.Groups {
		for _, f := range g.Findings {
			if seen[f.ID] {
				t.Fatalf("duplicate finding ID %s in report", f.ID)
			}
			seen[f.ID] = true
		}
	}
	if len(seen) < 2 {
		t.Fatalf("expected at least 2 duplicate findings in dup_test.go, got %d", len(seen))
	}
}

func TestRM04ContainerIdentityPairingAndNoAckTransferOnInsertion(t *testing.T) {
	plan := bundledPlanForTests(t)

	// 1. Same-named methods in distinct Python classes and JS describe suites
	//    must have distinct stable IDs, pair cleanly under --changed (not ambiguous),
	//    and survive inserting an unrelated class/suite above them.
	basePy := `class TestAlpha:
    def test_x(self):
        assert True

class TestBeta:
    def test_x(self):
        assert 1 + 1 == 2
`
	baseJS := `import { describe, it, expect } from "vitest";
describe("Alpha", () => {
  it("works", () => {
    expect(true).toBe(true);
  });
});
describe("Beta", () => {
  it("works", () => {
    expect(true).toBe(true);
  });
});
`
	dir := initIdentityRepo(t, map[string]string{
		"test_classes.py": basePy,
		"suites.test.js":  baseJS,
	})
	baseSHA := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	repBefore, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	alphaIDBefore := ""
	jsIDsBefore := map[string]bool{}
	for _, g := range repBefore.Groups {
		for _, f := range g.Findings {
			if g.Declaration.Path == "test_classes.py" && f.Rule.ID == "T405" {
				alphaIDBefore = f.ID
			}
			if g.Declaration.Path == "suites.test.js" && f.Rule.ID == "T405" {
				jsIDsBefore[f.ID] = true
			}
		}
	}
	if alphaIDBefore == "" {
		t.Fatalf("expected T405 on TestAlpha.test_x")
	}
	if _, jsWaiting := language.WaitingFor("suites.test.js"); jsWaiting {
		if len(jsIDsBefore) != 0 {
			t.Fatalf("waiting JS surface must emit 0 T405 IDs, got %d", len(jsIDsBefore))
		}
		if !slices.ContainsFunc(repBefore.Run.Warnings, func(w string) bool { return strings.Contains(w, "not supported yet") }) {
			t.Fatalf("expected waiting-surface warning for suites.test.js, got %v", repBefore.Run.Warnings)
		}
	} else if len(jsIDsBefore) != 2 {
		t.Fatalf("expected 2 distinct T405 IDs across Alpha/Beta describe suites, got %d (%v)", len(jsIDsBefore), jsIDsBefore)
	}

	// Insert a brand-new class TestZero with the same method name at the top,
	// and introduce assert True inside TestBeta.test_x.
	editedPy := `class TestZero:
    def test_x(self):
        assert 2 + 2 == 4

class TestAlpha:
    def test_x(self):
        assert True

class TestBeta:
    def test_x(self):
        assert True
`
	if err := os.WriteFile(filepath.Join(dir, "test_classes.py"), []byte(editedPy), 0o644); err != nil {
		t.Fatal(err)
	}
	repAfter, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	foundAlphaSame := false
	betaID := ""
	for _, g := range repAfter.Groups {
		if g.Declaration.Path != "test_classes.py" {
			continue
		}
		for _, f := range g.Findings {
			if f.Rule.ID != "T405" {
				continue
			}
			if f.ID == alphaIDBefore {
				foundAlphaSame = true
			} else {
				betaID = f.ID
			}
		}
	}
	if !foundAlphaSame || betaID == "" {
		t.Fatalf("inserting TestZero.test_x must preserve TestAlpha.test_x ID (%s) and assign distinct ID to TestBeta.test_x (got alphaSame=%v betaID=%s)", alphaIDBefore, foundAlphaSame, betaID)
	}

	// Under --changed baseSHA, TestBeta.test_x must pair cleanly (AmbiguousBase=false)
	// and mark ONLY the newly added T405 in TestBeta as new.
	repChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: baseSHA, Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	betaNew := false
	for _, g := range repChanged.Groups {
		if g.Declaration.Path != "test_classes.py" {
			continue
		}
		if g.AmbiguousBase {
			t.Fatalf("distinct-class methods must NOT be ambiguous under --changed: %+v", g)
		}
		for _, f := range g.Findings {
			if f.ID == betaID && repChanged.IsNewFinding(g, f.ID) {
				betaNew = true
			}
			if f.ID == alphaIDBefore && repChanged.IsNewFinding(g, f.ID) {
				t.Fatalf("unchanged TestAlpha.test_x finding must not be marked new")
			}
		}
	}
	if !betaNew {
		t.Fatalf("expected TestBeta.test_x new finding %s to be marked new under --changed", betaID)
	}

	// 2. True same-container duplicate: inserting a new same-named test at the top
	//    must NEVER transfer an existing acknowledgement to the inserted test, and
	//    must remain explicitly AmbiguousBase under --changed.
	dupBase := `def test_dup():
    assert True

def test_dup():
    assert 1 == 1
`
	dupDir := initIdentityRepo(t, map[string]string{"test_dup.py": dupBase})
	dupBaseSHA := strings.TrimSpace(runGit(t, dupDir, "rev-parse", "HEAD"))
	if err := os.Chdir(dupDir); err != nil {
		t.Fatal(err)
	}
	dupBefore, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(dupBefore.Groups) < 1 || len(dupBefore.Groups[0].Findings) < 1 {
		t.Fatalf("expected finding on first test_dup, got %+v", dupBefore.Groups)
	}
	ackID := dupBefore.Groups[0].Findings[0].ID

	dupInserted := `def test_dup():
    assert "new_unacked"

def test_dup():
    assert True

def test_dup():
    assert 1 == 1
`
	if err := os.WriteFile(filepath.Join(dupDir, "test_dup.py"), []byte(dupInserted), 0o644); err != nil {
		t.Fatal(err)
	}
	dupAfter, err := engine.Scan(plan, engine.Options{
		Severity:         "low",
		Acknowledgements: map[string]string{ackID: "accepted old test_dup"},
	})
	if err != nil {
		t.Fatal(err)
	}
	foundNewUnacked := false
	for _, g := range dupAfter.Groups {
		for _, f := range g.Findings {
			if strings.Contains(f.Evidence, "new_unacked") {
				foundNewUnacked = true
			}
			if f.ID == ackID {
				t.Fatalf("acknowledged finding %s should remain suppressed", ackID)
			}
		}
	}
	if !foundNewUnacked {
		t.Fatalf("newly inserted same-named test_dup must NEVER inherit acknowledgement %s", ackID)
	}
	dupChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: dupBaseSHA})
	if err != nil {
		t.Fatal(err)
	}
	anyAmbiguous := false
	for _, g := range dupChanged.Groups {
		if g.AmbiguousBase {
			anyAmbiguous = true
		}
	}
	if !anyAmbiguous {
		t.Fatalf("true same-container duplicate tests must expose AmbiguousBase under --changed")
	}

	// 3. Formatting-only edit inside a duplicate declaration must preserve its ID
	//    (no churn from blank lines/comments), while still refusing ack transfer.
	dupFormatted := `def test_dup():
    # formatting-only comment

    assert True

def test_dup():
    assert 1 == 1
`
	if err := os.WriteFile(filepath.Join(dupDir, "test_dup.py"), []byte(dupFormatted), 0o644); err != nil {
		t.Fatal(err)
	}
	dupReformatted, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	keptAfterFormat := false
	for _, g := range dupReformatted.Groups {
		for _, f := range g.Findings {
			if f.ID == ackID {
				keptAfterFormat = true
			}
		}
	}
	if !keptAfterFormat {
		t.Fatalf("formatting-only edit inside duplicate test_dup must preserve ID %s", ackID)
	}

	// 4. Length-delimited nested container segments (["TestTop", "a::b"] vs
	//    ["TestTop", "a", "b"] must never collide, and reordering must preserve
	//    both exact IDs without AmbiguousBase).
	subtestGo := `package demo

import "testing"

func TestTop(t *testing.T) {
	t.Run("a::b", func(t *testing.T) {
		t.Run("works", func(t *testing.T) {
			if 1 != 1 {
				t.Fatal()
			}
		})
	})
	t.Run("a", func(t *testing.T) {
		t.Run("b", func(t *testing.T) {
			t.Run("works", func(t *testing.T) {
				if 1 != 1 {
					t.Fatal()
				}
			})
		})
	})
}
`
	goDir := initIdentityRepo(t, map[string]string{
		"go.mod":        "module example.com/demo\n",
		"delim_test.go": subtestGo,
	})
	goBaseSHA := strings.TrimSpace(runGit(t, goDir, "rev-parse", "HEAD"))
	if err := os.Chdir(goDir); err != nil {
		t.Fatal(err)
	}
	goRep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	delimIDs := map[string]bool{}
	for _, g := range goRep.Groups {
		if g.Declaration.Path == "delim_test.go" && strings.HasSuffix(g.Test, "works") {
			delimIDs[g.ID] = true
		}
	}
	if len(delimIDs) != 2 {
		t.Fatalf("length-delimited containers [\"a::b\"] and [\"a\",\"b\"] must produce 2 distinct group IDs, got %d (%v, groups=%+v)", len(delimIDs), delimIDs, goRep.Groups)
	}

	reorderedGo := `package demo

import "testing"

func TestTop(t *testing.T) {
	t.Run("a", func(t *testing.T) {
		t.Run("b", func(t *testing.T) {
			t.Run("works", func(t *testing.T) {
				if 1 != 1 {
					t.Fatal()
				}
			})
		})
	})
	t.Run("a::b", func(t *testing.T) {
		t.Run("works", func(t *testing.T) {
			if 1 != 1 {
				t.Fatal()
			}
		})
	})
}
`
	if err := os.WriteFile(filepath.Join(goDir, "delim_test.go"), []byte(reorderedGo), 0o644); err != nil {
		t.Fatal(err)
	}
	delimChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: goBaseSHA})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range delimChanged.Groups {
		if g.Declaration.Path != "delim_test.go" || !strings.HasSuffix(g.Test, "works") {
			continue
		}
		if g.AmbiguousBase {
			t.Fatalf("reordered [\"a::b\"] and [\"a\",\"b\"] subtests must pair cleanly without AmbiguousBase: %+v", g)
		}
		if !delimIDs[g.ID] {
			t.Fatalf("reordering [\"a::b\"] and [\"a\",\"b\"] changed group ID %s (before=%v)", g.ID, delimIDs)
		}
	}

	// 5. Moving an acknowledged top-level test into a container class must NOT
	//    consume its old top-level ack, while an unrelated incomplete top-level
	//    declaration preserves its top-level ID.
	topPy := "def test_target():\n    assert '' in 'a'\n"
	moveDir := initIdentityRepo(t, map[string]string{"test_move_ack.py": topPy})
	if err := os.Chdir(moveDir); err != nil {
		t.Fatal(err)
	}
	topRep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(topRep.Groups) != 1 || len(topRep.Groups[0].Findings) != 1 {
		t.Fatalf("expected 1 top-level finding, got %+v", topRep.Groups)
	}
	topID := topRep.Groups[0].Findings[0].ID

	wrappedPy := "class TestSuite:\n    def test_target(self):\n        assert '' in 'a'\n"
	if err := os.WriteFile(filepath.Join(moveDir, "test_move_ack.py"), []byte(wrappedPy), 0o644); err != nil {
		t.Fatal(err)
	}
	wrappedRep, err := engine.Scan(plan, engine.Options{
		Severity:         "low",
		Acknowledgements: map[string]string{topID: "old top-level ack"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(wrappedRep.Groups) != 1 || len(wrappedRep.Groups[0].Findings) != 1 || wrappedRep.Groups[0].Findings[0].ID == topID {
		t.Fatalf("moving top-level test into a class must NOT consume old top-level ack %s, got %+v", topID, wrappedRep.Groups)
	}

	incTopPy := "def test_target():\n    unknown_helper()\n    assert '' in 'a'\n"
	if err := os.WriteFile(filepath.Join(moveDir, "test_move_ack.py"), []byte(incTopPy), 0o644); err != nil {
		t.Fatal(err)
	}
	incTopRep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	if len(incTopRep.Groups) != 1 || len(incTopRep.Groups[0].Findings) != 1 || incTopRep.Groups[0].Findings[0].ID != topID {
		t.Fatalf("unrelated incomplete top-level declaration must preserve top-level ID %s, got %+v", topID, incTopRep.Groups)
	}
}

func TestRM04MovedFileAndSelectionIndependentFamilyIdentity(t *testing.T) {
	plan := bundledPlanForTests(t)

	// 1. Moved file: full scan and --changed scan must emit the EXACT same ID,
	//    and the pre-existing finding must NOT be marked new.
	dir := initIdentityRepo(t, map[string]string{
		"old_test.py": "def test_weak():\n    assert True\n",
	})
	baseSHA := strings.TrimSpace(runGit(t, dir, "rev-parse", "HEAD"))
	runGit(t, dir, "mv", "old_test.py", "new_test.py")

	orig, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	fullMove, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	changedMove, err := engine.Scan(plan, engine.Options{Severity: "low", Base: baseSHA})
	if err != nil {
		t.Fatal(err)
	}
	if len(fullMove.Groups) != 1 || len(changedMove.Groups) != 1 {
		t.Fatalf("expected 1 group in full (%d) and changed (%d) move scans", len(fullMove.Groups), len(changedMove.Groups))
	}
	if fullMove.Groups[0].ID != changedMove.Groups[0].ID || fullMove.Groups[0].Findings[0].ID != changedMove.Groups[0].Findings[0].ID {
		t.Fatalf("moved file ID must agree between full (%s/%s) and changed (%s/%s) scans",
			fullMove.Groups[0].ID, fullMove.Groups[0].Findings[0].ID,
			changedMove.Groups[0].ID, changedMove.Groups[0].Findings[0].ID)
	}
	if changedMove.IsNewFinding(changedMove.Groups[0], changedMove.Groups[0].Findings[0].ID) {
		t.Fatalf("pre-existing finding in moved file must NOT be marked new")
	}

	// 2. Family finding identity must be independent of selection (--changed --direct
	//    selecting only test_b), and comparable base families must prevent pre-existing
	//    family findings from being marked new.
	famDir := initIdentityRepo(t, map[string]string{
		"lib.py": "def bump(n):\n    return n + 1\n",
		"test_fam.py": `from lib import bump

def test_a():
    assert bump(1) > 0

def test_b():
    assert bump(2) > 0
`,
	})
	famBaseSHA := strings.TrimSpace(runGit(t, famDir, "rev-parse", "HEAD"))
	if err := os.Chdir(famDir); err != nil {
		t.Fatal(err)
	}

	famFull, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	var fullFamID string
	for _, g := range famFull.Groups {
		for _, f := range g.Findings {
			if f.Rule.Scope == "family" {
				fullFamID = f.ID
				break
			}
		}
	}
	if fullFamID == "" {
		t.Fatalf("expected a family-scope finding in full scan, got %+v", famFull.Groups)
	}

	// Edit ONLY test_b (changing its declaration so only test_b is modified under --direct).
	editedFam := `from lib import bump

def test_a():
    assert bump(1) > 0

def test_b():
    assert bump(3) > 0
`
	if err := os.WriteFile(filepath.Join(famDir, "test_fam.py"), []byte(editedFam), 0o644); err != nil {
		t.Fatal(err)
	}
	famChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: famBaseSHA, Direct: true})
	if err != nil {
		t.Fatal(err)
	}
	var changedFamID string
	var changedFamGroup *engine.Group
	for _, g := range famChanged.Groups {
		for _, f := range g.Findings {
			if f.Rule.Scope == "family" {
				changedFamID = f.ID
				changedFamGroup = g
				break
			}
		}
	}
	if changedFamID != fullFamID {
		t.Fatalf("family finding ID must be selection-independent: full=%s changed(--direct)=%s", fullFamID, changedFamID)
	}
	if famChanged.IsNewFinding(changedFamGroup, changedFamID) {
		t.Fatalf("pre-existing family finding %s must NOT be marked new under --changed", changedFamID)
	}
}
