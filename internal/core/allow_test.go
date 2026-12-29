package core

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/language"
)

func scanAllowFile(t *testing.T, name, src string) FileResult {
	t.Helper()
	surf, ok := language.ForPath(name)
	if !ok {
		t.Fatalf("missing surface for %s", name)
	}
	return ScanBytes(name, surf, []byte(src))
}

func hasAllowNotice(notices []Unread, substr string) bool {
	for _, n := range notices {
		if strings.Contains(n.Reason, substr) {
			return true
		}
	}
	return false
}

func TestAllowCommentAllLanguages(t *testing.T) {
	// Python: above decorator, end of first line, above check, wrong ID, string literal, neighbor test, two rules, unused.
	pyRes := scanAllowFile(t, "test_allow.py", `import pytest

# thinmint: allow T410 server may accept both
@pytest.mark.slow
def test_above_dec():
    try:
        ext()
    except ValueError as e:
        assert "x" in str(e)

def test_eol():  # thinmint: allow T405 intentional
    assert len(items) >= 0

def test_above_check():
    # thinmint: allow T411 intentional
    len(items) > 0

def test_two_rules():  # thinmint: allow T405, T411 both ok
    assert len(items) >= 0
    len(items) > 0

def test_wrong_id():  # thinmint: allow T999 bad id
    assert len(items) >= 0

def test_string_not_comment():
    s = "# thinmint: allow T405 fake"
    assert len(items) >= 0

# thinmint: allow T405 only for neighbor
def test_neighbor():
    assert x == 1

def test_not_covered():
    assert len(items) >= 0
`)
	byFn := map[string]Finding{}
	for _, f := range pyRes.Findings {
		byFn[f.Function+":"+f.RuleID] = f
	}
	for _, wantAllowed := range []string{"test_above_dec:T410", "test_eol:T405", "test_above_check:T411", "test_two_rules:T405", "test_two_rules:T411"} {
		if got := byFn[wantAllowed].Status; got != "allowed" {
			t.Errorf("python %s status = %q, want allowed (findings=%+v)", wantAllowed, got, pyRes.Findings)
		}
	}
	for _, wantOpen := range []string{"test_wrong_id:T405", "test_string_not_comment:T405", "test_not_covered:T405"} {
		if got := byFn[wantOpen].Status; got != "" {
			t.Errorf("python %s status = %q, want empty", wantOpen, got)
		}
	}
	if !hasAllowNotice(pyRes.Notices, "unknown rule ID T999") {
		t.Errorf("expected unknown rule ID notice, got %+v", pyRes.Notices)
	}
	if !hasAllowNotice(pyRes.Notices, "covers no finding") {
		t.Errorf("expected unused allow notice for test_neighbor, got %+v", pyRes.Notices)
	}

	// Go: above test, end of line, above check, string not comment.
	goRes := scanAllowFile(t, "allow_test.go", `package p

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

// thinmint: allow T410 expected optional error
func TestAbove(t *testing.T) {
	err := run()
	if err != nil {
		assert.Equal(t, "x", err.Error())
	}
}

func TestEOL(t *testing.T) { // thinmint: allow T405 intentional
	assert.True(t, len(items) >= 0)
}

func TestAboveCheck(t *testing.T) {
	// thinmint: allow T405 intentional
	assert.True(t, len(items) >= 0)
}

func TestStringNotComment(t *testing.T) {
	_ = "// thinmint: allow T405 fake"
	assert.True(t, len(items) >= 0)
}
`)
	goByFn := map[string]Finding{}
	for _, f := range goRes.Findings {
		goByFn[f.Function] = f
	}
	for _, fn := range []string{"TestAbove", "TestEOL", "TestAboveCheck"} {
		if got := goByFn[fn].Status; got != "allowed" {
			t.Errorf("go %s status = %q, want allowed", fn, got)
		}
	}
	if got := goByFn["TestStringNotComment"].Status; got != "" {
		t.Errorf("go TestStringNotComment status = %q, want empty", got)
	}

	// JS/TS: above test(...), end of line, above check, string not comment.
	jsRes := scanAllowFile(t, "allow.test.js", `import { expect, test } from "vitest";

// thinmint: allow T411 intentional
test("above", () => {
  expect(compute());
});

test("eol", () => { // thinmint: allow T411 intentional
  expect(compute());
});

test("above_check", () => {
  // thinmint: allow T411 intentional
  expect(compute());
});

test("string_fake", () => {
  const s = "// thinmint: allow T411 fake";
  expect(compute());
});
`)
	if len(jsRes.Findings) != 4 {
		t.Fatalf("js expected 4 findings, got %d: %+v", len(jsRes.Findings), jsRes.Findings)
	}
	allowedJS := 0
	for _, f := range jsRes.Findings {
		if f.Status == "allowed" {
			allowedJS++
		}
	}
	if allowedJS != 3 {
		t.Errorf("js allowed = %d, want 3 (findings=%+v)", allowedJS, jsRes.Findings)
	}

	// Rust: above #[test], end of line, above check.
	rsRes := scanAllowFile(t, "allow.rs", `#[cfg(test)]
mod tests {
    // thinmint: allow T411 intentional
    #[test]
    fn above_attr() {
        matches!(val, Some(_));
    }

    #[test]
    fn eol() { // thinmint: allow T411 intentional
        matches!(val, Some(_));
    }

    #[test]
    fn above_check() {
        // thinmint: allow T411 intentional
        matches!(val, Some(_));
    }

    #[test]
    fn unallowed() {
        let _s = "// thinmint: allow T411 fake";
        matches!(val, Some(_));
    }
}
`)
	rsByFn := map[string]Finding{}
	for _, f := range rsRes.Findings {
		rsByFn[f.Function] = f
	}
	for _, fn := range []string{"above_attr", "eol", "above_check"} {
		if got := rsByFn[fn].Status; got != "allowed" {
			t.Errorf("rust %s status = %q, want allowed", fn, got)
		}
	}
	if got := rsByFn["unallowed"].Status; got != "" {
		t.Errorf("rust unallowed status = %q, want empty", got)
	}
}

func TestAllowGateAndChanged(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	p := filepath.Join(dir, "test_a.py")
	if err := os.WriteFile(p, []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")

	// Adding a finding together with its allow comment passes --gate in both modes.
	if err := os.WriteFile(p, []byte("# thinmint: allow T405 accepted\ndef test_a():\n    assert len(items) >= 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	full, err := Run(Options{Root: dir, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if full.ExitCode != 0 || len(full.Report.Findings) != 1 || full.Report.Findings[0].Status != "allowed" {
		t.Fatalf("full allowed gate: exit=%d findings=%+v", full.ExitCode, full.Report.Findings)
	}
	chg, err := Run(Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if chg.ExitCode != 0 || len(chg.Report.Findings) != 1 || chg.Report.Findings[0].Status != "allowed" {
		t.Fatalf("changed allowed gate: exit=%d findings=%+v", chg.ExitCode, chg.Report.Findings)
	}
}

func TestExcludeAndDisableOptions(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "gen"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "gen", "test_skip.py"), []byte("def test_a():\n    assert len(items) >= 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test_keep.py"), []byte("def test_b():\n    assert len(items) >= 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	// --exclude skips matching path; --disable suppresses matching rule.
	excl, err := Run(Options{Root: dir, Excludes: []string{"gen/**"}, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if excl.Report.FilesScanned != 1 || len(excl.Report.Findings) != 1 {
		t.Fatalf("exclude gen/**: scanned=%d findings=%d", excl.Report.FilesScanned, len(excl.Report.Findings))
	}
	dis, err := Run(Options{Root: dir, Disabled: []string{"T405"}, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if dis.ExitCode != 0 || len(dis.Report.Findings) != 0 {
		t.Fatalf("disable T405: exit=%d findings=%+v", dis.ExitCode, dis.Report.Findings)
	}

	// Invalid exclude pattern and unknown disable rule ID return errors.
	if _, err := Run(Options{Root: dir, Excludes: []string{"[unclosed"}}); err == nil {
		t.Fatalf("expected error for invalid --exclude pattern")
	}
	if _, err := Run(Options{Root: dir, Disabled: []string{"T999"}}); err == nil {
		t.Fatalf("expected error for unknown --disable rule ID")
	}
}
