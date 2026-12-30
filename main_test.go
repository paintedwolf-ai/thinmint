package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

func buildCLI(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "thinmint")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func TestEmptyScanGate(t *testing.T) {
	t.Parallel()
	bin := buildCLI(t)
	root := t.TempDir()
	checkExit := func(want int) {
		t.Helper()
		cmd := exec.Command(bin, "scan", "--root", root, "--gate")
		out, err := cmd.CombinedOutput()
		if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != want {
			t.Fatalf("want exit %d, got %v (%v)\n%s", want, cmd.ProcessState, err, out)
		}
	}
	checkExit(2)
	if err := os.WriteFile(filepath.Join(root, "test_ok.py"), []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkExit(0)
}

func TestGitHubFormatSubfolderRoot(t *testing.T) {
	t.Parallel()
	bin := buildCLI(t)
	repo := t.TempDir()
	testgit.Run(t, repo, "init", "-b", "main")
	testgit.Run(t, repo, "config", "user.name", "Test")
	testgit.Run(t, repo, "config", "user.email", "test@example.com")
	if err := os.MkdirAll(filepath.Join(repo, "services/api"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "services/api/test_base.py"), []byte("def test_ok(x):\n    assert x == 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, repo, "add", ".")
	testgit.Run(t, repo, "commit", "-m", "base")

	// Finding + unread file (no check recognized) under services/api.
	if err := os.WriteFile(filepath.Join(repo, "services/api/test_weak.py"), []byte("def test_w():\n    assert len([1]) >= 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "services/api/test_empty.py"), []byte("def test_e():\n    return 1\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runCLI := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Dir = repo
		out, _ := cmd.CombinedOutput()
		return string(out)
	}

	// Subfolder full scan.
	fullOut := runCLI("scan", "--root", "services/api", "--format", "github", "--gate")
	for _, want := range []string{
		"::error file=services/api/test_weak.py,",
		"::warning file=services/api/test_empty.py::",
		"\ntest_weak.py:2:5: T405 ",
	} {
		if !strings.Contains(fullOut, want) {
			t.Errorf("subfolder full missing %q:\n%s", want, fullOut)
		}
	}

	// Subfolder changed scan.
	chgOut := runCLI("scan", "--root", "services/api", "--changed", "HEAD", "--format", "github", "--gate")
	for _, want := range []string{
		"::error file=services/api/test_weak.py,",
		"::warning file=services/api/test_empty.py::",
		"\ntest_weak.py:2:5: T405 [new] ",
	} {
		if !strings.Contains(chgOut, want) {
			t.Errorf("subfolder changed missing %q:\n%s", want, chgOut)
		}
	}

	// Top-level root: no extra prefix.
	topOut := runCLI("scan", "--changed", "HEAD", "--format", "github", "--gate")
	if !strings.Contains(topOut, "::error file=services/api/test_weak.py,") {
		t.Errorf("top changed missing finding annotation:\n%s", topOut)
	}
	if strings.Contains(topOut, "services/api/services/api/") {
		t.Errorf("top changed doubled prefix:\n%s", topOut)
	}

	// File outside --root named by absolute path: no prefix prepended to annotation.
	outside := filepath.Join(t.TempDir(), "test_abs.py")
	if err := os.WriteFile(outside, []byte("def test_w():\n    assert len([1]) >= 0\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	absOut := runCLI("scan", "--root", "services/api", "--format", "github", "--gate", outside)
	if !strings.Contains(absOut, "::error file="+outside+"::read error: outside root") {
		t.Errorf("outside absolute path annotation missing or prefixed:\n%s", absOut)
	}
}
