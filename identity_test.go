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

	// 4. Adapter-resolved suite aliases vs shadowed calls, plus length-delimited
	//    container segments (["a::b"] vs ["a", "b"] must never collide).
	webSuiteJS := `import { describe as group, describe, it, expect } from "vitest";
group("a::b", () => {
  it("works", () => {
    expect(true).toBe(true);
  });
});
describe("a", () => {
  describe("b", () => {
    it("works", () => {
      expect(true).toBe(true);
    });
  });
});
`
	shadowedJS := `import { it, expect } from "vitest";
function describe(_label, fn) { fn(); }
describe("FakeSuiteA", () => {
  it("same", () => {
    expect(true).toBe(true);
  });
});
describe("FakeSuiteB", () => {
  it("same", () => {
    expect(true).toBe(true);
  });
});
`
	webDir := initIdentityRepo(t, map[string]string{
		"delim.test.js":  webSuiteJS,
		"shadow.test.js": shadowedJS,
	})
	webBaseSHA := strings.TrimSpace(runGit(t, webDir, "rev-parse", "HEAD"))
	if err := os.Chdir(webDir); err != nil {
		t.Fatal(err)
	}
	webRep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	delimIDs := map[string]bool{}
	for _, g := range webRep.Groups {
		if g.Declaration.Path == "delim.test.js" {
			delimIDs[g.ID] = true
		}
	}
	if len(delimIDs) != 2 {
		t.Fatalf("length-delimited containers [\"a::b\"] and [\"a\",\"b\"] (via alias and describe) must produce 2 distinct group IDs, got %d (%v)", len(delimIDs), delimIDs)
	}

	// Reorder the two suites and use static backtick label on one in --changed mode:
	// both must keep their exact IDs and pair with AmbiguousBase == false (proving no collapse!).
	reorderedSuiteJS := `import { describe as group, describe, it, expect } from "vitest";
describe("a", () => {
  describe(` + "`b`" + `, () => {
    it("works", () => {
      expect(true).toBe(true);
    });
  });
});
group("a::b", () => {
  it("works", () => {
    expect(true).toBe(true);
  });
});
`
	if err := os.WriteFile(filepath.Join(webDir, "delim.test.js"), []byte(reorderedSuiteJS), 0o644); err != nil {
		t.Fatal(err)
	}
	delimChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: webBaseSHA})
	if err != nil {
		t.Fatal(err)
	}
	reorderedIDs := map[string]bool{}
	for _, g := range delimChanged.Groups {
		if g.Declaration.Path != "delim.test.js" {
			continue
		}
		if g.AmbiguousBase {
			t.Fatalf("reordered [\"a::b\"] and [\"a\",\"b\"] suites must pair cleanly without AmbiguousBase: %+v", g)
		}
		reorderedIDs[g.ID] = true
	}
	for id := range reorderedIDs {
		if !delimIDs[id] {
			t.Fatalf("reordering [\"a::b\"] and [\"a\",\"b\"] (with static backtick label) changed group ID %s (before=%v after=%v)", id, delimIDs, reorderedIDs)
		}
	}
	if len(reorderedIDs) == 0 {
		t.Fatalf("expected changed groups for reordered delim.test.js")
	}

	// Shadowed local function describe(...) must NOT be treated as a resolved suite container,
	// so the two top-level it("same") declarations remain ambiguous under --changed!
	shadowedEdit := shadowedJS + "\n// touch file\n"
	if err := os.WriteFile(filepath.Join(webDir, "shadow.test.js"), []byte(shadowedEdit), 0o644); err != nil {
		t.Fatal(err)
	}
	webChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: webBaseSHA})
	if err != nil {
		t.Fatal(err)
	}
	shadowAmbiguous := false
	for _, g := range webChanged.Groups {
		if g.Declaration.Path == "shadow.test.js" && g.AmbiguousBase {
			shadowAmbiguous = true
		}
	}
	if !shadowAmbiguous {
		t.Fatalf("shadowed local describe() must NOT grant suite container identity; expected AmbiguousBase under --changed")
	}

	// 5. Combined #142 + #145 nested JS: aliased group.skip suppresses skipped suite
	//    findings, whitespace/comment around "." still resolves suite identity, and
	//    dynamic template labels stay uncontainerized (AmbiguousBase under --changed).
	combinedJS := `import { describe as group, describe, it, expect } from "vitest";
group /* comment */ . only("Active", () => {
  it("check", () => {
    expect(true).toBe(true);
  });
});
group.skip("SkippedSuite", () => {
  it("check", () => {
    expect(true).toBe(true);
  });
});
const dyn = "x";
describe(` + "`Dyn ${dyn}`" + `, () => {
  it("dyn_same", () => {
    expect(true).toBe(true);
  });
});
describe(` + "`Dyn ${dyn}`" + `, () => {
  it("dyn_same", () => {
    expect(true).toBe(true);
  });
});
`
	combDir := initIdentityRepo(t, map[string]string{"combined.test.js": combinedJS})
	combBase := strings.TrimSpace(runGit(t, combDir, "rev-parse", "HEAD"))
	if err := os.Chdir(combDir); err != nil {
		t.Fatal(err)
	}
	combRep, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	activeChecks := 0
	for _, g := range combRep.Groups {
		if g.Test == "check" {
			activeChecks++
		}
	}
	if activeChecks != 1 {
		t.Fatalf("expected exactly 1 active check finding (group.skip suppressed, group /* comment */ . only active), got %d (%+v)", activeChecks, combRep.Groups)
	}
	if err := os.WriteFile(filepath.Join(combDir, "combined.test.js"), []byte(combinedJS+"\n// touch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	combChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: combBase})
	if err != nil {
		t.Fatal(err)
	}
	dynAmbiguous := false
	for _, g := range combChanged.Groups {
		if strings.HasPrefix(g.Test, "dyn_same") && g.AmbiguousBase {
			dynAmbiguous = true
		}
		if g.Test == "check" && g.AmbiguousBase {
			t.Fatalf("resolved Active suite via group /* comment */ . only must pair cleanly without AmbiguousBase")
		}
	}
	if !dynAmbiguous {
		t.Fatalf("dynamic template suite labels must remain uncertain/uncontainerized (AmbiguousBase under --changed)")
	}

	// 6. Deep nested JS registration whose distinguishing outer suite lies beyond
	//    64 AST ancestors (e.g. 18 nested describe blocks = ~72+ ancestors, within
	//    the shared 256-step webEnclosingSuites traversal) must keep distinct IDs
	//    and pair cleanly without AmbiguousBase.
	wrapDeep := func(outer string) string {
		var sb strings.Builder
		sb.WriteString("describe(\"" + outer + "\", () => {\n")
		for range 18 {
			sb.WriteString("  describe(\"mid\", () => {\n")
		}
		sb.WriteString("    it(\"deep_leaf\", () => { expect(true).toBe(true); });\n")
		for range 18 {
			sb.WriteString("  });\n")
		}
		sb.WriteString("});\n")
		return sb.String()
	}
	deepJS := "import { describe, it, expect } from \"vitest\";\n" + wrapDeep("OuterA") + wrapDeep("OuterB")
	deepDir := initIdentityRepo(t, map[string]string{"deep.test.js": deepJS})
	deepBase := strings.TrimSpace(runGit(t, deepDir, "rev-parse", "HEAD"))
	if err := os.Chdir(deepDir); err != nil {
		t.Fatal(err)
	}
	deepBefore, err := engine.Scan(plan, engine.Options{Severity: "low"})
	if err != nil {
		t.Fatal(err)
	}
	deepIDs := map[string]bool{}
	for _, g := range deepBefore.Groups {
		deepIDs[g.ID] = true
	}
	if len(deepIDs) != 2 {
		t.Fatalf("deep nested suites (>64 ancestors) must have 2 distinct IDs via shared 256-step traversal, got %d (%v)", len(deepIDs), deepIDs)
	}
	// Reorder OuterB before OuterA in --changed mode: must preserve both IDs with AmbiguousBase == false.
	deepReordered := "import { describe, it, expect } from \"vitest\";\n" + wrapDeep("OuterB") + wrapDeep("OuterA")
	if err := os.WriteFile(filepath.Join(deepDir, "deep.test.js"), []byte(deepReordered), 0o644); err != nil {
		t.Fatal(err)
	}
	deepChanged, err := engine.Scan(plan, engine.Options{Severity: "low", Base: deepBase})
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range deepChanged.Groups {
		if g.AmbiguousBase {
			t.Fatalf("deep nested suites (>64 ancestors) must pair cleanly without AmbiguousBase: %+v", g)
		}
		if !deepIDs[g.ID] {
			t.Fatalf("reordering deep nested suites changed ID %s (before=%v)", g.ID, deepIDs)
		}
	}

	// 7. Confident top-level vs unresolved dynamic suite label vs exhausted outer chain:
	//    moving an acknowledged top-level test under an unresolved dynamic suite label or
	//    an exhausted outer chain (>256 ancestors) must NOT consume its old top-level ack,
	//    while an unrelated incomplete top-level declaration preserves its top-level ID.
	topJS := `import { describe, it, expect } from "vitest";
it("target", () => {
  expect("a").toContain("");
});
`
	moveDir := initIdentityRepo(t, map[string]string{"move_ack.test.js": topJS})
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

	// (a) Unresolved dynamic suite label must NOT consume topID.
	dynWrapJS := `import { describe, it, expect } from "vitest";
const label = getLabel();
describe(label, () => {
  it("target", () => {
    expect("a").toContain("");
  });
});
`
	if err := os.WriteFile(filepath.Join(moveDir, "move_ack.test.js"), []byte(dynWrapJS), 0o644); err != nil {
		t.Fatal(err)
	}
	dynRep, err := engine.Scan(plan, engine.Options{
		Severity:         "low",
		Acknowledgements: map[string]string{topID: "old top-level ack"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(dynRep.Groups) != 1 || len(dynRep.Groups[0].Findings) != 1 || dynRep.Groups[0].Findings[0].ID == topID {
		t.Fatalf("moving top-level test under unresolved dynamic suite label must NOT consume old top-level ack %s, got %+v", topID, dynRep.Groups)
	}

	// (b) Exhausted outer chain (>256 ancestors) must NOT consume topID.
	var exhSB strings.Builder
	exhSB.WriteString("import { describe, it, expect } from \"vitest\";\n")
	for range 80 {
		exhSB.WriteString("describe(\"d\", () => {\n")
	}
	exhSB.WriteString("it(\"target\", () => { expect(\"a\").toContain(\"\"); });\n")
	for range 80 {
		exhSB.WriteString("});\n")
	}
	if err := os.WriteFile(filepath.Join(moveDir, "move_ack.test.js"), []byte(exhSB.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	exhRep, err := engine.Scan(plan, engine.Options{
		Severity:         "low",
		Acknowledgements: map[string]string{topID: "old top-level ack"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(exhRep.Groups) != 1 || len(exhRep.Groups[0].Findings) != 1 || exhRep.Groups[0].Findings[0].ID == topID {
		t.Fatalf("moving top-level test under exhausted outer chain must NOT consume old top-level ack %s, got %+v", topID, exhRep.Groups)
	}
	if !exhRep.Groups[0].Incomplete {
		t.Fatalf("expected exhausted outer chain group to be marked Incomplete")
	}

	// (c) Control: unrelated incomplete top-level declaration preserves topID.
	incTopJS := `import { it, expect } from "vitest";
it("target", () => {
  unknownHelper();
  expect("a").toContain("");
});
`
	if err := os.WriteFile(filepath.Join(moveDir, "move_ack.test.js"), []byte(incTopJS), 0o644); err != nil {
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

	// Edit ONLY test_b (adding a comment inside test_b so only test_b is modified).
	editedFam := `from lib import bump

def test_a():
    assert bump(1) > 0

def test_b():
    # touched only test_b
    assert bump(2) > 0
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
