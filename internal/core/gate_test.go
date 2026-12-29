package core

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestAckCountsOnePerFinding(t *testing.T) {
	mk := func(fn string) Finding {
		return Finding{RuleID: "T405", Path: "tests/test_a.py", Function: fn, CheckText: "assert [1, 2]"}
	}
	ack := Ack{Rule: "T405", Path: "tests/test_a.py", Text: "assert [1, 2]"}

	// 1 accepted and old, 1 copy added -> old uses up the ack -> 1 new finding.
	r1 := Compare([]Finding{mk("f1")}, []Finding{mk("f1"), mk("f2")}, []Ack{ack})
	if r1.OldCount != 1 || r1.NewCount != 1 || r1.AckCount != 0 {
		t.Fatalf("1 old + 1 new with 1 ack: got old=%d new=%d ack=%d, want 1/1/0", r1.OldCount, r1.NewCount, r1.AckCount)
	}

	// Accepted on base beforehand and added once -> 1 acknowledged, 0 new.
	r2 := Compare(nil, []Finding{mk("f1")}, []Ack{ack})
	if r2.OldCount != 0 || r2.NewCount != 0 || r2.AckCount != 1 {
		t.Fatalf("0 old + 1 new with 1 ack: got old=%d new=%d ack=%d, want 0/0/1", r2.OldCount, r2.NewCount, r2.AckCount)
	}

	// 2 entries accept 2 copies.
	r3 := Compare(nil, []Finding{mk("f1"), mk("f2")}, []Ack{ack, ack})
	if r3.OldCount != 0 || r3.NewCount != 0 || r3.AckCount != 2 {
		t.Fatalf("0 old + 2 new with 2 acks: got old=%d new=%d ack=%d, want 0/0/2", r3.OldCount, r3.NewCount, r3.AckCount)
	}

	// 1 entry accepts only 1 of 2 added copies.
	r4 := Compare(nil, []Finding{mk("f1"), mk("f2")}, []Ack{ack})
	if r4.OldCount != 0 || r4.NewCount != 1 || r4.AckCount != 1 {
		t.Fatalf("0 old + 2 new with 1 ack: got old=%d new=%d ack=%d, want 0/1/1", r4.OldCount, r4.NewCount, r4.AckCount)
	}

	// Copy added ABOVE the old finding still leaves the new copy unacknowledged.
	old := mk("old")
	old.Line = 10
	above := mk("above")
	above.Line = 2
	r5 := Compare([]Finding{old}, []Finding{above, old}, []Ack{ack})
	if r5.OldCount != 1 || r5.NewCount != 1 || r5.AckCount != 0 {
		t.Fatalf("new copy above old finding with 1 ack: got old=%d new=%d ack=%d, want 1/1/0", r5.OldCount, r5.NewCount, r5.AckCount)
	}

	// Copy added BELOW the old finding also leaves the new copy unacknowledged.
	below := mk("below")
	below.Line = 20
	r6 := Compare([]Finding{old}, []Finding{old, below}, []Ack{ack})
	if r6.OldCount != 1 || r6.NewCount != 1 || r6.AckCount != 0 {
		t.Fatalf("new copy below old finding with 1 ack: got old=%d new=%d ack=%d, want 1/1/0", r6.OldCount, r6.NewCount, r6.AckCount)
	}
}

func TestChangedIncludesUntrackedAndRejectsPaths(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("tests/test_ignored.py\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tests", "test_base.py"), []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")

	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}

	// Passing paths together with --changed is a usage error.
	if _, err := Run(plan, Options{Root: dir, Changed: "HEAD", Paths: []string{"tests/test_base.py"}}); err == nil {
		t.Fatalf("expected error when paths are combined with --changed")
	}

	// Ignored untracked file stays out -> exit 0.
	if err := os.WriteFile(filepath.Join(dir, "tests", "test_ignored.py"), []byte("def test_bad():\n    assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ignoredRes, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if ignoredRes.ExitCode != 0 || len(ignoredRes.Report.Findings) != 0 {
		t.Fatalf("ignored file must stay out, got exit=%d findings=%+v", ignoredRes.ExitCode, ignoredRes.Report.Findings)
	}

	// Non-ignored untracked file is scanned -> exit 1.
	if err := os.WriteFile(filepath.Join(dir, "tests", "test_new.py"), []byte("def test_bad():\n    assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	untrackedRes, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if untrackedRes.ExitCode != 1 || len(untrackedRes.Report.Findings) != 1 {
		t.Fatalf("untracked test file must fail gate with 1 finding, got exit=%d findings=%+v", untrackedRes.ExitCode, untrackedRes.Report.Findings)
	}
}

func TestChangedGateUntouchedLinksAndLargeFiles(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}
	// 1. Symlink untouched -> exit 0.
	dir := t.TempDir()
	runGit(t, dir, "init")
	if err := os.Symlink("target_test.py", filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "link_test.py")
	runGit(t, dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "base")
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("untouched symlink must exit 0, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 2. Symlink target changed -> exit 2.
	if err := os.Remove(filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("other_test.py", filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("changed symlink target must exit 2, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 3. Symlink deleted -> exit 0.
	if err := os.Remove(filepath.Join(dir, "link_test.py")); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("deleted symlink must exit 0, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 4. Regular file replaced by a symlink (even with matching target text) -> exit 2.
	dir2 := t.TempDir()
	runGit(t, dir2, "init")
	if err := os.WriteFile(filepath.Join(dir2, "a_test.py"), []byte("target_test.py"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir2, "add", "a_test.py")
	runGit(t, dir2, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "base")
	if err := os.Remove(filepath.Join(dir2, "a_test.py")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("target_test.py", filepath.Join(dir2, "a_test.py")); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir2, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("regular file replaced by symlink must exit 2, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}

	// 5. Large file (>4 MiB) untouched -> exit 0; changed -> exit 2.
	dir3 := t.TempDir()
	runGit(t, dir3, "init")
	big := bytes.Repeat([]byte("#x\n"), (fileLimit/3)+100)
	if err := os.WriteFile(filepath.Join(dir3, "big_test.py"), big, 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir3, "add", "big_test.py")
	runGit(t, dir3, "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "-m", "base")
	res, err = Run(plan, Options{Root: dir3, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("untouched large file must exit 0, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}
	big2 := append(bytes.Clone(big), '#')
	if err := os.WriteFile(filepath.Join(dir3, "big_test.py"), big2, 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir3, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 2 {
		t.Fatalf("changed large file must exit 2, got %d (unread=%+v)", res.ExitCode, res.Report.Unread)
	}
}
