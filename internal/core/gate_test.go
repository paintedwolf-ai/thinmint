package core

import (
	"os"
	"path/filepath"
	"strings"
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

func TestRunnerSettingsChangedNotice(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"app","version":"1.0.0"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "-m", "base")

	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}

	hasNotice := func(rep Report) bool {
		for _, u := range rep.Unread {
			if strings.Contains(u.Reason, "test runner settings changed") {
				return true
			}
		}
		return false
	}

	// Unrelated edit to package.json -> no notice.
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"app","version":"1.0.1"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	quietRes, err := Run(plan, Options{Root: dir, Changed: "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if hasNotice(quietRes.Report) {
		t.Fatalf("did not expect settings-changed notice for version bump, got %+v", quietRes.Report.Unread)
	}

	// Adding vitest -> emits notice.
	if err := os.WriteFile(filepath.Join(dir, "package.json"), []byte(`{"name":"app","version":"1.0.1","devDependencies":{"vitest":"^2.0.0"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	noticeRes, err := Run(plan, Options{Root: dir, Changed: "HEAD"})
	if err != nil {
		t.Fatal(err)
	}
	if !hasNotice(noticeRes.Report) {
		t.Fatalf("expected settings-changed notice when vitest added, got %+v", noticeRes.Report.Unread)
	}
}
