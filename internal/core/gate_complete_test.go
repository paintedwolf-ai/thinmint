package core

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
	"github.com/paintedwolf-ai/thinmint/internal/syntax"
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
	surf, ok := language.ForPath("test_many.py")
	if !ok {
		t.Fatal("missing py surface")
	}

	// 33 equal findings in one file are all returned without any witness limit cut.
	src33 := repeatedPyFindings(33)
	res33 := ScanBytes("test_many.py", surf, []byte(src33))
	if res33.Unread != nil {
		t.Fatalf("unexpected unread for 33 findings: %+v", res33.Unread)
	}
	if len(res33.Findings) != 33 {
		t.Fatalf("got %d findings for 33 equal checks, want 33", len(res33.Findings))
	}

	// 5000 equal findings in one file are all returned.
	src5000 := repeatedPyFindings(5000)
	res5000 := ScanBytes("test_many.py", surf, []byte(src5000))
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
	chgRes, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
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
	ackRes, err := Run(Options{Root: dir, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if ackRes.ExitCode != 1 {
		t.Fatalf("32 acked vs 33 found: got exit=%d, want 1 (unread=%+v)", ackRes.ExitCode, ackRes.Report.Unread)
	}
}

func TestNotJudgedExitCodes(t *testing.T) {
	// Part 1: exit codes through Run with a file over fileLimit (4 MiB).
	tooLarge := append([]byte("# "), bytes.Repeat([]byte("a"), fileLimit+1)...)

	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	p := filepath.Join(dir, "test_huge.py")
	if err := os.WriteFile(p, []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")

	// Full scan with oversized file -> exit 2.
	if err := os.WriteFile(p, tooLarge, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Root: dir, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("full scan with oversized file: got exit=%d, want 2 (unread=%+v)", res.ExitCode, res.Report.Unread)
	}
	// Changed scan: base readable, head oversized -> exit 2.
	chg, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if chg.ExitCode != 2 {
		t.Fatalf("changed scan (base readable, head oversized): got exit=%d, want 2 (unread=%+v)", chg.ExitCode, chg.Report.Unread)
	}

	// Base and head both oversized -> exit 2 (read errors always exit 2 on change).
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "both-oversized")
	if err := os.WriteFile(p, append(bytes.Clone(tooLarge), '#'), 0o644); err != nil {
		t.Fatal(err)
	}
	both, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if both.ExitCode != 2 {
		t.Fatalf("changed scan (base and head both oversized): got exit=%d, want 2 (unread=%+v)", both.ExitCode, both.Report.Unread)
	}
	if len(both.Report.Unread) == 0 {
		t.Fatalf("expected notice when both base and head are oversized")
	}

	// Base oversized, head readable with a weak check -> exit 2 (base read error).
	if err := os.WriteFile(p, []byte("def test_weak():\n    assert len([1]) >= 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	baseBig, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if baseBig.ExitCode != 2 {
		t.Fatalf("changed scan (base oversized, head weak check): got exit=%d, want 2 (unread=%+v findings=%+v)", baseBig.ExitCode, baseBig.Report.Unread, baseBig.Report.Findings)
	}

	// Part 2: real parse error from syntax.NewStorage becomes NotJudged: true.
	surf, ok := language.ForPath("test_limit.py")
	if !ok {
		t.Fatal("missing py surface")
	}
	st := syntax.NewStorage(16, syntax.ArrayLimit)
	_, parseErr := st.Parse("test_limit.py", surf, []byte("def test_ok(x):\n    assert x == 1\n"))
	if parseErr == nil {
		t.Fatal("expected syntax.NewStorage with 16-byte limit to return an error")
	}
	nr := notJudgedParseResult("test_limit.py", parseErr)
	if nr.Unread == nil || !nr.Unread.NotJudged {
		t.Fatalf("expected notJudgedParseResult to set NotJudged:true, got unread=%+v", nr.Unread)
	}
}

func TestNotJudgedSyntaxArrayLimitRun(t *testing.T) {
	// A Python file just under fileLimit (4 MiB) with deeply nested parentheses
	// is readable but refused by the per-file syntax array limit (128 MiB).
	target := fileLimit - 16
	half := (target - 8) / 2
	var b bytes.Buffer
	b.WriteString("x = ")
	b.Write(bytes.Repeat([]byte{'('}, half))
	b.WriteString("1")
	b.Write(bytes.Repeat([]byte{')'}, half))
	b.WriteString("\n")
	refused := b.Bytes()

	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	p := filepath.Join(dir, "test_deep.py")
	if err := os.WriteFile(p, []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "readable-base")

	hasArrayLimitNotice := func(unread []Unread) bool {
		for _, u := range unread {
			if strings.Contains(u.Reason, "array limit") {
				return true
			}
		}
		return false
	}

	// Readable base + head refused by syntax array limit -> exit 2.
	if err := os.WriteFile(p, refused, 0o644); err != nil {
		t.Fatal(err)
	}
	chg, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if chg.ExitCode != 2 {
		t.Fatalf("readable base + refused head: got exit=%d, want 2 (unread=%+v)", chg.ExitCode, chg.Report.Unread)
	}
	if !hasArrayLimitNotice(chg.Report.Unread) {
		t.Fatalf("readable base + refused head: expected array limit notice, got %+v", chg.Report.Unread)
	}

	// Base and head both refused by syntax array limit -> exit 0.
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "refused-base")
	if err := os.WriteFile(p, append(bytes.Clone(refused), '#'), 0o644); err != nil {
		t.Fatal(err)
	}
	both, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if both.ExitCode != 0 {
		t.Fatalf("both base and head refused: got exit=%d, want 0 (unread=%+v)", both.ExitCode, both.Report.Unread)
	}
	if !hasArrayLimitNotice(both.Report.Unread) {
		t.Fatalf("both base and head refused: expected array limit notice, got %+v", both.Report.Unread)
	}
}

func TestDuplicateCLIPathsJudgedOnce(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sample.py")
	if err := os.WriteFile(p, []byte("def test_bad():\n    assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Root: dir, Paths: []string{"sample.py", "./sample.py", p}})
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

	full, err := Run(Options{Root: dir, Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if full.ExitCode != 0 {
		t.Fatalf("full scan relative --acknowledged: got exit=%d, want 0 (findings=%+v)", full.ExitCode, full.Report.Findings)
	}

	chg, err := Run(Options{Root: dir, Changed: "HEAD", Acknowledged: "acks.yaml", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if chg.ExitCode != 0 {
		t.Fatalf("changed scan relative --acknowledged: got exit=%d, want 0 (findings=%+v)", chg.ExitCode, chg.Report.Findings)
	}
}

func TestGoErrorHandlerRequiresErrorProof(t *testing.T) {
	// Controls: x != nil alone does not prove x is an error, nor do t.Error(p),
	// log.Error(p), a shadowed errors variable, p in a testify message argument,
	// errors.Unwrap on a different variable, or another package named errors.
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

func TestPointerCheckUnwrapOtherVar(t *testing.T) {
	p := lookup()
	if p != nil {
		if !errors.Is(errors.Unwrap(other), target) {
			t.Fatalf("got %v", p)
		}
	}
}

func TestPointerCheckUnwrapShadowed(t *testing.T) {
	fake := fakeErrors{}
	p := lookup()
	if p != nil {
		if !errors.Is(fake.Unwrap(p), target) {
			t.Fatalf("got %v", p)
		}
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

	// Control: another package named errors (not importing "errors") does not prove an error.
	wrongPkg := scanLang(t, "wrong_errors_pkg_test.go", `package p

import (
	"example.com/custom/errors"
	"testing"
)

func TestCustomErrorsPkg(t *testing.T) {
	err := run()
	if err != nil {
		if !errors.Is(errors.Unwrap(err), target) {
			t.Fatalf("unexpected: %v", err)
		}
	}
}
`, WebConfig{})
	if got := countRule(wrongPkg, "T410"); got != 0 {
		t.Fatalf("expected 0 T410 findings for custom errors package, got %d: %+v", got, wrongPkg.Findings)
	}

	// Positive: handler calls 0-arg err.Error(), bound errors.Is/errors.As
	// (including alias and nested errors.Unwrap), or testify Error/ErrorIs.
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

func TestErrorsIsUnwrap(t *testing.T) {
	err := run()
	if err != nil {
		if !errs.Is(errs.Unwrap(err), target) {
			t.Fatalf("unexpected: %v", err)
		}
	}
}

func TestErrorsAsNestedUnwrap(t *testing.T) {
	err := run()
	if err != nil {
		var dst myErr
		if !errs.As(errs.Unwrap(errs.Unwrap(err)), &dst) {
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
	if got := countRule(pos, "T410"); got != 5 {
		t.Fatalf("expected 5 T410 findings for error handlers with proof, got %d: %+v", got, pos.Findings)
	}
}

func TestNoWebRunnerNoticeOnlyWhenWebFileChanged(t *testing.T) {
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
	pyOnly, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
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
	withJS, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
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
	mochaRes, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if mochaRes.ExitCode != 0 || !hasNotice(mochaRes.Report.Unread, "mocha") {
		t.Fatalf("expected exit 0 + mocha notice when only uncollected file changed, got exit=%d unread=%+v", mochaRes.ExitCode, mochaRes.Report.Unread)
	}
}
