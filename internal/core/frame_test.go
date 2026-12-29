package core

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFrame582Controls(t *testing.T) {
	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}

	// 582.1: renamed file keeps old findings (not new).
	t.Run("renamed_file_stays_old", func(t *testing.T) {
		dir := t.TempDir()
		runGit(t, dir, "init", "-b", "main")
		oldPath := filepath.Join(dir, "test_old.py")
		if err := os.WriteFile(oldPath, []byte("def test_a():\n    assert [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "add", "test_old.py")
		runGit(t, dir, "commit", "-m", "base")
		runGit(t, dir, "mv", "test_old.py", "test_new.py")
		res, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 0 {
			t.Fatalf("renamed file must stay old (exit 0), got %d (%+v)", res.ExitCode, res.Report)
		}
	})

	// 585.1: base file with partial parse loss still counts its findings and does NOT exit 2.
	t.Run("base_parse_loss_counts_and_exit_0", func(t *testing.T) {
		dir := t.TempDir()
		runGit(t, dir, "init", "-b", "main")
		p := filepath.Join(dir, "test_bad.py")
		if err := os.WriteFile(p, []byte("def test_broken(:\n    assert [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "add", "test_bad.py")
		runGit(t, dir, "commit", "-m", "bad base")
		if err := os.WriteFile(p, []byte("def test_ok():\n    assert [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 0 {
			t.Fatalf("base parse loss must not exit 2 or turn old finding new (585.1), got %d (%+v)", res.ExitCode, res.Report)
		}
		if len(res.Report.Unread) == 0 {
			t.Fatalf("expected base parse loss reported in Unread, got %+v", res.Report)
		}
	})

	// 582.3: PR cannot self-acknowledge in working tree.
	t.Run("self_ack_in_pr_ignored", func(t *testing.T) {
		dir := t.TempDir()
		runGit(t, dir, "init", "-b", "main")
		p := filepath.Join(dir, "test_a.py")
		if err := os.WriteFile(p, []byte("def test_ok():\n    assert True\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "add", "test_a.py")
		runGit(t, dir, "commit", "-m", "base")
		if err := os.WriteFile(p, []byte("def test_bad():\n    assert [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		ackFile := filepath.Join(dir, "acks.yaml")
		if err := os.WriteFile(ackFile, []byte("acknowledged:\n- rule: T405\n  path: test_a.py\n  text: assert [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := Run(plan, Options{Root: dir, Changed: "HEAD", Acknowledged: ackFile, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 1 {
			t.Fatalf("working-tree ack not on base must be ignored (exit 1), got %d (%+v)", res.ExitCode, res.Report)
		}
	})

	// 582.4 & 587: relative tests/test_x.py matched in both full and changed scans;
	// non-collected sample tests/x.py is ignored.
	t.Run("relative_tests_dir_matched", func(t *testing.T) {
		dir := t.TempDir()
		runGit(t, dir, "init", "-b", "main")
		if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(dir, "tests", "test_x.py")
		if err := os.WriteFile(p, []byte("def test_ok():\n    assert True\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		sample := filepath.Join(dir, "tests", "sample.py")
		if err := os.WriteFile(sample, []byte("def helper():\n    assert [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		runGit(t, dir, "add", "tests/test_x.py", "tests/sample.py")
		runGit(t, dir, "commit", "-m", "base")
		if err := os.WriteFile(p, []byte("def test_bad():\n    assert [1, 2]\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		fullRes, err := Run(plan, Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if fullRes.ExitCode != 1 || fullRes.Report.FilesScanned != 1 {
			t.Fatalf("full scan must scan only tests/test_x.py (exit 1), got %d files=%d (%+v)", fullRes.ExitCode, fullRes.Report.FilesScanned, fullRes.Report)
		}
		chgRes, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if chgRes.ExitCode != 1 || chgRes.Report.FilesScanned != 1 {
			t.Fatalf("changed scan must scan only tests/test_x.py (exit 1), got %d files=%d (%+v)", chgRes.ExitCode, chgRes.Report.FilesScanned, chgRes.Report)
		}
	})

	// 585.1: full scan with parse loss reports it in Unread without exit 2;
	// non-file/symlink/missing read error DOES exit 2.
	t.Run("full_scan_parse_loss_exit_0_read_error_exit_2", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "test_bad.py"), []byte("def test_broken(:\n    assert\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := Run(plan, Options{Root: dir, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if res.ExitCode != 0 || len(res.Report.Unread) == 0 {
			t.Fatalf("full scan parse loss must exit 0 with Unread (585.1), got %d (%+v)", res.ExitCode, res.Report)
		}
		// Unreadable target path must exit 2.
		resErr, err := Run(plan, Options{Root: dir, Paths: []string{"missing_test.py"}, Gate: true})
		if err != nil {
			t.Fatal(err)
		}
		if resErr.ExitCode != 2 {
			t.Fatalf("full scan read error with --gate must exit 2, got %d (%+v)", resErr.ExitCode, resErr.Report)
		}
	})

	// 582.9: assert (x == 1, "msg") matches T405.
	t.Run("nonempty_tuple_with_expr_matches_t405", func(t *testing.T) {
		fr := scanPy(t, "def test_a(x):\n    assert (x == 1, 'msg')\n")
		if !hasRule(fr, "T405") {
			t.Fatalf("expected T405 on assert (x == 1, 'msg'), got %+v", fr.Findings)
		}
	})

	// 582.10: file whose only check is pytest.raises / pytest.fail / self.fail is NOT unread.
	t.Run("raises_and_fail_count_as_checks", func(t *testing.T) {
		for _, tc := range []struct{ name, src string }{
			{"pytest_raises", "import pytest\ndef test_a(fn):\n    with pytest.raises(ValueError):\n        fn()\n"},
			{"pytest_fail", "import pytest\ndef test_a():\n    pytest.fail('boom')\n"},
			{"self_fail", "import unittest\nclass T(unittest.TestCase):\n    def test_a(self):\n        self.fail('boom')\n"},
		} {
			fr := scanPy(t, tc.src)
			if len(fr.Checks) == 0 || (fr.Unread != nil && fr.Unread.Reason == ReasonNoCheckRecognized) {
				t.Fatalf("%s: expected check to be recognized, got checks=%d unread=%+v", tc.name, len(fr.Checks), fr.Unread)
			}
		}
	})

	// 582.11: function with parse loss emits no findings.
	t.Run("fn_with_loss_emits_no_findings", func(t *testing.T) {
		fr := scanPy(t, "def test_bad():\n    assert [1, 2]\n    x = (\n")
		if hasRule(fr, "T405") {
			t.Fatalf("function with syntax loss must emit no findings, got %+v", fr.Findings)
		}
	})

	// 582.12: assert [1, 2] inside a Python match statement is found.
	t.Run("match_statement_walked", func(t *testing.T) {
		src := `def test_m(x):
    match x:
        case 1:
            assert [1, 2]
`
		fr := scanPy(t, src)
		if !hasRule(fr, "T405") {
			t.Fatalf("expected T405 inside match statement, got %+v (checks=%d)", fr.Findings, len(fr.Checks))
		}
	})
}
