package core

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func repeatedPyFindings(n int) string {
	var b strings.Builder
	b.WriteString("def test_many():\n")
	for i := range n {
		fmt.Fprintf(&b, "    assert [1, 2]  # %d\n", i)
	}
	return b.String()
}

func TestGateReturnsAllMatchesAndComparesAbove32(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	surf, ok := language.ForPath("test_many.py")
	if !ok {
		t.Fatal("missing py surface")
	}

	// 33 equal findings in one file are all returned without any witness limit cut.
	src33 := repeatedPyFindings(33)
	res33 := ScanBytes(plan, "test_many.py", surf, []byte(src33))
	if res33.Unread != nil {
		t.Fatalf("unexpected unread for 33 findings: %+v", res33.Unread)
	}
	if len(res33.Findings) != 33 {
		t.Fatalf("got %d findings for 33 equal checks, want 33", len(res33.Findings))
	}

	// 5000 equal findings in one file are all returned without hitting the per-candidate visit budget.
	src5000 := repeatedPyFindings(5000)
	res5000 := ScanBytes(plan, "test_many.py", surf, []byte(src5000))
	if res5000.Unread != nil {
		t.Fatalf("unexpected unread for 5000 findings: %+v", res5000.Unread)
	}
	if len(res5000.Findings) != 5000 {
		t.Fatalf("got %d findings for 5000 equal checks, want 5000", len(res5000.Findings))
	}

	// Base 32 vs head 33 with --changed --gate must exit 1 (1 new finding).
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	testFile := filepath.Join(dir, "test_many.py")
	if err := os.WriteFile(testFile, []byte(repeatedPyFindings(32)), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")
	if err := os.WriteFile(testFile, []byte(src33), 0o644); err != nil {
		t.Fatal(err)
	}
	chgRes, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if chgRes.ExitCode != 1 {
		t.Fatalf("base 32 vs head 33: got exit=%d, want 1 (unread=%+v)", chgRes.ExitCode, chgRes.Report.Unread)
	}

	// 32 acknowledged vs 33 found in full scan with --gate must exit 1.
	var ackBuf strings.Builder
	ackBuf.WriteString("acknowledged:\n")
	for range 32 {
		ackBuf.WriteString("  - rule: T405\n    path: test_many.py\n    text: \"assert [1, 2]\"\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "acks.yaml"), []byte(ackBuf.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	ackRes, err := Run(plan, Options{Root: dir, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if ackRes.ExitCode != 1 {
		t.Fatalf("32 acked vs 33 found: got exit=%d, want 1 (unread=%+v)", ackRes.ExitCode, ackRes.Report.Unread)
	}
}

func TestNotJudgedExitCodes(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	// A Python file with deeply nested parentheses exceeds syntax.Parse limits (no tree).
	noTreeSrc := []byte(strings.Repeat("(", 6000) + "x" + strings.Repeat(")", 6000) + "\n")
	surf, ok := language.ForPath("test_huge.py")
	if !ok {
		t.Fatal("missing py surface")
	}
	if r := ScanBytes(plan, "test_huge.py", surf, noTreeSrc); r.Unread == nil || !r.Unread.NotJudged {
		t.Skipf("parser handled 6000-deep parens without failing (unread=%+v)", r.Unread)
	}

	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	p := filepath.Join(dir, "test_huge.py")
	if err := os.WriteFile(p, []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")

	// Head has no tree, base was readable -> exit 2.
	if err := os.WriteFile(p, noTreeSrc, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(plan, Options{Root: dir, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("full scan with no-tree file: got exit=%d, want 2 (unread=%+v)", res.ExitCode, res.Report.Unread)
	}
	chg, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if chg.ExitCode != 2 {
		t.Fatalf("changed scan (base readable, head no tree): got exit=%d, want 2 (unread=%+v)", chg.ExitCode, chg.Report.Unread)
	}

	// Base also has no tree -> notice only, exit 0.
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "both-no-tree")
	if err := os.WriteFile(p, append(noTreeSrc, '#'), 0o644); err != nil {
		t.Fatal(err)
	}
	both, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if both.ExitCode != 0 {
		t.Fatalf("changed scan (base and head both no tree): got exit=%d, want 0 (unread=%+v)", both.ExitCode, both.Report.Unread)
	}
	if len(both.Report.Unread) == 0 {
		t.Fatalf("expected notice when both base and head have no tree")
	}
}

func TestDuplicateCLIPathsJudgedOnce(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.py")
	if err := os.WriteFile(p, []byte("def test_bad():\n    assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(plan, Options{Root: dir, Paths: []string{"sample.py", "./sample.py", p}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Report.FilesScanned != 1 || len(res.Report.Findings) != 1 {
		t.Fatalf("duplicate paths must be judged once, got scanned=%d findings=%d", res.Report.FilesScanned, len(res.Report.Findings))
	}
}

func TestPytestPythonFilesMultilineAndSlashPatterns(t *testing.T) {
	py, ok := language.ForPath("a.py")
	if !ok {
		t.Fatal("missing py surface")
	}

	// Indented multiline list with a blank line and comment inside.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pytest.ini"), []byte(
		"[pytest]\npython_files =\n    check_*.py\n\n    # comment\n    other_*.py\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	rs := loadRepoSettings(dir)
	for _, tc := range []struct {
		rel  string
		want bool
	}{
		{"sub/check_foo.py", true},
		{"other/one.py", false},
		{"other_one.py", true},
		{"test_default.py", false},
	} {
		if got := rs.isCollectedByRunner(tc.rel, py); got != tc.want {
			t.Errorf("multiline isCollectedByRunner(%q) = %v, want %v (patterns=%v)", tc.rel, got, tc.want, rs.PytestPatterns)
		}
	}

	// Patterns with '/' match with pytest fnmatch_ex semantics:
	// leading '*/' is allowed and '*' matches '/'.
	slashDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(slashDir, "pytest.ini"), []byte(
		"[pytest]\npython_files =\n    suite/check_*.py\n\n    suite/*.py\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}
	slashRS := loadRepoSettings(slashDir)
	for _, tc := range []struct {
		rel  string
		want bool
	}{
		{"a/suite/check_x.py", true},
		{"suite/deep/check_x.py", true},
		{"other/check_x.py", false},
	} {
		if got := slashRS.isCollectedByRunner(tc.rel, py); got != tc.want {
			t.Errorf("slash isCollectedByRunner(%q) = %v, want %v (patterns=%v)", tc.rel, got, tc.want, slashRS.PytestPatterns)
		}
	}
}

func TestAcknowledgedPathRelativeToRoot(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "test_ack.py"), []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	acks := "acknowledged:\n  - rule: T405\n    path: test_ack.py\n    text: \"assert [1, 2]\"\n"
	if err := os.WriteFile(filepath.Join(dir, "acks.yaml"), []byte(acks), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(dir, "test_ack.py"), []byte("def test_bad():\n    assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Run from a different cwd so relative acks.yaml must resolve against opts.Root.
	other := t.TempDir()
	prev, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(other); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(prev) })

	full, err := Run(plan, Options{Root: dir, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if full.ExitCode != 0 {
		t.Fatalf("full scan relative --acknowledged: got exit=%d, want 0 (findings=%+v)", full.ExitCode, full.Report.Findings)
	}

	chg, err := Run(plan, Options{Root: dir, Changed: "HEAD", Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if chg.ExitCode != 0 {
		t.Fatalf("changed scan relative --acknowledged: got exit=%d, want 0 (findings=%+v)", chg.ExitCode, chg.Report.Findings)
	}
}

func TestGoErrorHandlerRequiresErrorProof(t *testing.T) {
	// Controls: x != nil alone does not prove x is an error, nor do t.Error(p),
	// log.Error(p), a shadowed errors variable, or p in a testify message argument.
	quiet := scanLang(t, "nonerr_test.go", `package p

import (
	"errors"
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestPointerCheckTestify(t *testing.T) {
	p := lookup()
	if p != nil {
		assert.Equal(t, "ok", p.Name)
	}
}

func TestPointerCheckPlain(t *testing.T) {
	p := lookup()
	if p != nil {
		if p.Name != "ok" {
			t.Fatalf("got %q", p.Name)
		}
	}
}

func TestPointerCheckTError(t *testing.T) {
	p := lookup()
	if p != nil {
		if p.Name != "x" {
			t.Error(p)
		}
	}
}

func TestPointerCheckLogError(t *testing.T) {
	p := lookup()
	if p != nil {
		log.Error(p)
		assert.Equal(t, "x", p.Name)
	}
}

func TestPointerCheckShadowedErrors(t *testing.T) {
	errors := fakeErrors{}
	p := lookup()
	if p != nil {
		_ = errors.Is(p, target)
		assert.Equal(t, "x", p.Name)
	}
}

func TestPointerCheckMessageArgOnly(t *testing.T) {
	p := lookup()
	if p != nil {
		assert.Error(t, otherErr, p)
		assert.Equal(t, "x", p.Name)
	}
}
`, WebConfig{})
	if got := countRule(quiet, "T410"); got != 0 {
		t.Fatalf("expected 0 T410 findings for non-error nil checks, got %d: %+v", got, quiet.Findings)
	}

	// Positive: handler calls 0-arg err.Error(), bound errors.Is (including alias),
	// or testify Error/ErrorIs on the checked argument.
	pos := scanLang(t, "err_test.go", `package p

import (
	errs "errors"
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestErrMethod(t *testing.T) {
	err := run()
	if err != nil {
		assert.Equal(t, "boom", err.Error())
	}
}

func TestErrorsIsAliased(t *testing.T) {
	err := run()
	if err != nil {
		if !errs.Is(err, target) {
			t.Fatalf("unexpected: %v", err)
		}
	}
}

func TestTestifyErrorIs(t *testing.T) {
	err := run()
	if err != nil {
		assert.ErrorIs(t, err, target)
	}
}
`, WebConfig{})
	if got := countRule(pos, "T410"); got != 3 {
		t.Fatalf("expected 3 T410 findings for error handlers with proof, got %d: %+v", got, pos.Findings)
	}
}

func TestNoWebRunnerNoticeOnlyWhenWebFileChanged(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	if err := os.MkdirAll(filepath.Join(dir, "test"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"x"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test_a.py"), []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test", "hooks.js"), []byte("export const a = 1;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")

	hasNotice := func(unread []Unread, substr string) bool {
		for _, u := range unread {
			if strings.Contains(u.Reason, substr) {
				return true
			}
		}
		return false
	}

	// Only Python changed -> no missing JS runner notice.
	if err := os.WriteFile(filepath.Join(dir, "test_a.py"), []byte("def test_ok(x):\n    assert x == 2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pyOnly, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if hasNotice(pyOnly.Report.Unread, "no supported test runner found") {
		t.Fatalf("unexpected missing JS runner notice when only Python changed: %+v", pyOnly.Report.Unread)
	}

	// Uncollected JS file (test/hooks.js, no .test. in name) changed -> notice, exit 0.
	if err := os.WriteFile(filepath.Join(dir, "test", "hooks.js"), []byte("export const a = 2;\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	withJS, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if withJS.ExitCode != 0 || !hasNotice(withJS.Report.Unread, "no supported test runner found") {
		t.Fatalf("expected exit 0 + missing JS runner notice for uncollected test/hooks.js, got exit=%d unread=%+v", withJS.ExitCode, withJS.Report.Unread)
	}

	// Mocha notice is also emitted when only an uncollected file changed.
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"x","devDependencies":{"mocha":"^10.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	mochaRes, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if mochaRes.ExitCode != 0 || !hasNotice(mochaRes.Report.Unread, "mocha") {
		t.Fatalf("expected exit 0 + mocha notice when only uncollected file changed, got exit=%d unread=%+v", mochaRes.ExitCode, mochaRes.Report.Unread)
	}
}
