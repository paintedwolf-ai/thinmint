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
		f, ok := byFn[wantOpen]
		if !ok || f.Status != "" {
			t.Errorf("python %s present=%v status=%q, want present with empty status (findings=%+v)", wantOpen, ok, f.Status, pyRes.Findings)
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
	if f, ok := goByFn["TestStringNotComment"]; !ok || f.Status != "" {
		t.Errorf("go TestStringNotComment present=%v status=%q, want present with empty status (findings=%+v)", ok, f.Status, goRes.Findings)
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
	if f, ok := rsByFn["unallowed"]; !ok || f.Status != "" {
		t.Errorf("rust unallowed present=%v status=%q, want present with empty status (findings=%+v)", ok, f.Status, rsRes.Findings)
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

	// --exclude gen and --exclude gen/ both exclude files beneath gen/.
	for _, pat := range []string{"gen", "gen/"} {
		res, err := Run(Options{Root: dir, Excludes: []string{pat}, Gate: true})
		if err != nil {
			t.Fatalf("exclude %q: %v", pat, err)
		}
		if res.Report.FilesScanned != 1 || len(res.Report.Findings) != 1 {
			t.Fatalf("exclude %q: scanned=%d findings=%d, want 1/1", pat, res.Report.FilesScanned, len(res.Report.Findings))
		}
	}
}

func TestAllowInlineDoesNotCoverNextLine(t *testing.T) {
	jsRes := scanAllowFile(t, "inline.test.js", `import { expect, test } from "vitest";

test("two", () => {
  expect(a()); // thinmint: allow T411 first only
  expect(b());
});
`)
	if len(jsRes.Findings) != 2 {
		t.Fatalf("expected 2 findings, got %+v", jsRes.Findings)
	}
	if jsRes.Findings[0].Status != "allowed" {
		t.Errorf("first finding status = %q, want allowed", jsRes.Findings[0].Status)
	}
	if jsRes.Findings[1].Status != "" {
		t.Errorf("second finding status = %q, want empty (inline comment must not cover next line)", jsRes.Findings[1].Status)
	}

	pyRes := scanAllowFile(t, "inline_before_def.py", `x = 1  # thinmint: allow T405 not for next test
def test_next():
    assert len(items) >= 0
`)
	if len(pyRes.Findings) != 1 || pyRes.Findings[0].Status != "" {
		t.Errorf("inline comment before def covered test: %+v", pyRes.Findings)
	}
}

func TestAllowCompareAccounting(t *testing.T) {
	openA := Finding{RuleID: "T405", Path: "test_a.py", Function: "test_a", Line: 2, Column: 5, CheckText: "assert len(x) >= 0"}
	allowedA := Finding{RuleID: "T405", Path: "test_a.py", Function: "test_a", Line: 2, Column: 5, CheckText: "assert len(x) >= 0", Status: "allowed"}
	openA2 := Finding{RuleID: "T405", Path: "test_a.py", Function: "test_b", Line: 6, Column: 5, CheckText: "assert len(x) >= 0"}
	allowedRenamed := Finding{RuleID: "T405", Path: "test_a.py", Function: "test_renamed", Line: 2, Column: 5, CheckText: "assert len(x) >= 0", Status: "allowed"}

	// Base open A; head allowed A + duplicate open A -> open A is new.
	c1 := Compare([]Finding{openA}, []Finding{allowedA, openA2}, nil)
	if c1.NewCount != 1 || c1.Findings[0].Status != "allowed" || c1.Findings[1].Status != "new" {
		t.Errorf("duplicate open after allow: new=%d findings=%+v", c1.NewCount, c1.Findings)
	}

	// Base open A; head renamed allowed A + new open A -> new open A is new (663).
	c2 := Compare([]Finding{openA}, []Finding{allowedRenamed, openA2}, nil)
	if c2.NewCount != 1 || c2.Findings[0].Status != "allowed" || c2.Findings[1].Status != "new" {
		t.Errorf("renamed allow + new open: new=%d findings=%+v", c2.NewCount, c2.Findings)
	}

	// Base allowed A; head open A (comment removed) -> new.
	c3 := Compare([]Finding{allowedA}, []Finding{openA}, nil)
	if c3.NewCount != 1 || c3.Findings[0].Status != "new" {
		t.Errorf("comment removed: new=%d findings=%+v", c3.NewCount, c3.Findings)
	}

	// Base allowed A; head allowed A (unchanged) -> stays allowed and does not consume ack (663).
	ack := Ack{Rule: "T405", Path: "test_a.py", Text: "assert len(x) >= 0"}
	c4 := Compare([]Finding{allowedA}, []Finding{allowedA, openA2}, []Ack{ack})
	if c4.Findings[0].Status != "allowed" || c4.Findings[1].Status != "acknowledged" || c4.AckCount != 1 || c4.OldCount != 0 {
		t.Errorf("unchanged allowed with ack: %+v", c4)
	}

	// Base test_old open; head test_old untouched + new test_other allowed in same file or another file (664).
	otherAllowedSameFile := Finding{RuleID: "T405", Path: "test_a.py", Function: "test_other", Line: 10, Column: 5, CheckText: "assert len(x) >= 0", Status: "allowed"}
	c5 := Compare([]Finding{openA}, []Finding{openA, otherAllowedSameFile}, nil)
	if c5.NewCount != 0 || c5.OldCount != 1 || c5.Findings[0].Status != "old" || c5.Findings[1].Status != "allowed" {
		t.Errorf("untouched open + new allowed same file: new=%d old=%d findings=%+v", c5.NewCount, c5.OldCount, c5.Findings)
	}
	otherAllowedOtherFile := Finding{RuleID: "T405", Path: "test_other.py", Function: "test_other", Line: 2, Column: 5, CheckText: "assert len(x) >= 0", Status: "allowed"}
	c6 := Compare([]Finding{openA}, []Finding{openA, otherAllowedOtherFile}, nil)
	if c6.NewCount != 0 || c6.OldCount != 1 || c6.Findings[0].Status != "old" || c6.Findings[1].Status != "allowed" {
		t.Errorf("untouched open + new allowed other file: new=%d old=%d findings=%+v", c6.NewCount, c6.OldCount, c6.Findings)
	}
}

func TestAllowMultilineDecoratorsAndSubtestsAndMultilineChecks(t *testing.T) {
	// Python multi-line decorator: above decorator, between decorator and def, and end of def line.
	pyRes := scanAllowFile(t, "test_dec.py", `import pytest

# thinmint: allow T405 above multiline decorator
@pytest.mark.parametrize(
    "x",
    [1, 2],
)
def test_above_multi(x):
    assert len(x) >= 0

@pytest.mark.parametrize(
    "x",
    [1, 2],
)
# thinmint: allow T405 between decorator and def
def test_between(x):
    assert len(x) >= 0

@pytest.mark.parametrize(
    "x",
    [1, 2],
)
def test_eol_decorated(x):  # thinmint: allow T405 eol on decorated def
    assert len(x) >= 0
`)
	if len(pyRes.Findings) != 3 {
		t.Fatalf("python multiline dec expected 3 findings, got %+v", pyRes.Findings)
	}
	for _, f := range pyRes.Findings {
		if f.Status != "allowed" {
			t.Errorf("python %s status = %q, want allowed", f.Function, f.Status)
		}
	}

	// Rust multi-line attribute.
	rsRes := scanAllowFile(t, "attr.rs", `#[cfg(test)]
mod tests {
    // thinmint: allow T411 above multiline attr
    #[case(
        1,
        2,
    )]
    #[test]
    fn above_multi_attr() {
        matches!(val, Some(_));
    }

    #[case(
        1,
        2,
    )]
    // thinmint: allow T411 between attr and fn
    #[test]
    fn between_attr() {
        matches!(val, Some(_));
    }
}
`)
	if len(rsRes.Findings) != 2 {
		t.Fatalf("rust multiline attr expected 2 findings, got %+v", rsRes.Findings)
	}
	for _, f := range rsRes.Findings {
		if f.Status != "allowed" {
			t.Errorf("rust %s status = %q, want allowed", f.Function, f.Status)
		}
	}

	// Go subtest t.Run and multi-line check (end of first line and end of last line).
	goRes := scanAllowFile(t, "sub_test.go", `package p

import (
	"testing"
	"github.com/stretchr/testify/assert"
)

func TestSub(t *testing.T) {
	// thinmint: allow T405 subtest ok
	t.Run("case", func(t *testing.T) {
		assert.True(t, len(items) >= 0)
	})
	assert.True( // thinmint: allow T405 first line
		t,
		len(items) >= 0,
	)
	assert.True(
		t,
		len(items) >= 0,
	) // thinmint: allow T405 last line
}
`)
	if len(goRes.Findings) != 3 {
		t.Fatalf("go subtest/multiline expected 3 findings, got %+v", goRes.Findings)
	}
	for _, f := range goRes.Findings {
		if f.Status != "allowed" {
			t.Errorf("go finding line %d status = %q, want allowed", f.Line, f.Status)
		}
	}

	// JS test.each and it.each.
	jsRes := scanAllowFile(t, "each.test.js", `import { expect, test, it } from "vitest";

// thinmint: allow T411 test.each ok
test.each([1, 2])("case %i", (x) => {
  expect(x);
});

// thinmint: allow T411 it.each ok
it.each([1, 2])("case %i", (x) => {
  expect(x);
});
`)
	if len(jsRes.Findings) != 2 {
		t.Fatalf("js each expected 2 findings, got %+v", jsRes.Findings)
	}
	for _, f := range jsRes.Findings {
		if f.Status != "allowed" {
			t.Errorf("js finding line %d status = %q, want allowed", f.Line, f.Status)
		}
	}
}

func TestAllowMalformedAndDisabledNotices(t *testing.T) {
	// Malformed thinmint: comments emit notices instead of silence.
	jsRes := scanAllowFile(t, "bad.test.js", `import { expect, test } from "vitest";

// thinmint: allow
// thinmint: ignore T411 wrong verb
/* thinmint: allow T411 block comment */
test("a", () => {
  expect(a());
});
`)
	invalidCount := 0
	for _, n := range jsRes.Notices {
		if strings.Contains(n.Reason, "invalid thinmint: directive") {
			invalidCount++
		}
	}
	if invalidCount != 3 {
		t.Errorf("expected 3 invalid thinmint: directive notices, got %d: %+v", invalidCount, jsRes.Notices)
	}

	// Allow comment for a rule turned off by --disable gives no "covers no finding" notice.
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "test_dis.py"), []byte("# thinmint: allow T405 disabled rule\ndef test_a():\n    assert len(items) >= 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(Options{Root: dir, Disabled: []string{"T405"}, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if hasAllowNotice(res.Report.Unread, "covers no finding") {
		t.Errorf("disabled rule should not emit covers-no-finding notice: %+v", res.Report.Unread)
	}

	// Allow comment without a reason is invalid and leaves the finding open (664).
	noReason := scanAllowFile(t, "test_noreason.py", `# thinmint: allow T405
def test_a():
    assert len(items) >= 0
`)
	if len(noReason.Findings) != 1 || noReason.Findings[0].Status != "" {
		t.Errorf("allow without reason must leave finding open: %+v", noReason.Findings)
	}
	if !hasAllowNotice(noReason.Notices, "invalid thinmint: directive") {
		t.Errorf("expected invalid thinmint: directive notice for missing reason, got %+v", noReason.Notices)
	}
}
