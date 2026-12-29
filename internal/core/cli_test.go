package core

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = testgit.Env(
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestRunChangedGateAndAck(t *testing.T) {
	dir := t.TempDir()
	runGit(t, dir, "init", "-b", "main")
	testFile := filepath.Join(dir, "test_sample.py")
	if err := os.WriteFile(testFile, []byte("def test_old():\n    assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ackFile := filepath.Join(dir, "acks.yaml")
	if err := os.WriteFile(ackFile, []byte("acknowledged:\n- rule: T405\n  path: test_sample.py\n  text: assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ackFile2 := filepath.Join(dir, "acks2.yaml")
	if err := os.WriteFile(ackFile2, []byte("acknowledged:\n- rule: T405\n  path: test_sample.py\n  text: assert [1, 2]\n- rule: T405\n  path: test_sample.py\n  text: assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dir, "add", "test_sample.py", "acks.yaml", "acks2.yaml")
	runGit(t, dir, "commit", "-m", "base")

	plan, err := DefaultPlan()
	if err != nil {
		t.Fatal(err)
	}

	// Unchanged finding on head is old -> gate passes (exit 0).
	res, err := Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0 on unchanged finding, got %d (%+v)", res.ExitCode, res.Report)
	}

	// Add a second identical `assert [1, 2]` -> count goes 1 -> 2, so 1 new finding -> gate exit 1.
	if err := os.WriteFile(testFile, []byte("def test_old():\n    assert [1, 2]\ndef test_new():\n    assert [1, 2]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 1 {
		t.Fatalf("expected exit 1 on new duplicate finding, got %d (%+v)", res.ExitCode, res.Report)
	}

	// One ack entry is consumed by the old finding, so the added copy still fails (exit 1).
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Acknowledged: ackFile, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 1 {
		t.Fatalf("expected exit 1 with single ack consumed by old finding, got %d (%+v)", res.ExitCode, res.Report)
	}

	// Two ack entries on base cover both the old finding and the added copy (exit 0).
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Acknowledged: ackFile2, Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0 with two acks, got %d (%+v)", res.ExitCode, res.Report)
	}

	// Partial syntax loss is reported in Unread but does NOT fail the build with exit 2.
	if err := os.WriteFile(testFile, []byte("def test_broken(:\n    assert\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err = Run(plan, Options{Root: dir, Changed: "HEAD", Gate: true})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 0 {
		t.Fatalf("expected exit 0 on syntax loss, got %d (%+v)", res.ExitCode, res.Report)
	}
	if len(res.Report.Unread) == 0 {
		t.Fatalf("expected syntax loss to be reported in Unread, got %+v", res.Report)
	}
}
