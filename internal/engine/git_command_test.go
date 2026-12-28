package engine

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/test/testgit"
)

// TestGitCommandHardening inspects the actual exec.Cmd constructed by gitCommand
// without starting any subprocess, verifying executable, flag/config ordering,
// preserved argument boundaries, and final environment overrides.
func TestGitCommandHardening(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "https:ssh")
	t.Setenv("GIT_NO_LAZY_FETCH", "0")
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	t.Setenv("GIT_LITERAL_PATHSPECS", "1")

	untrustedArg := "path with spaces; --textconv $(id)"
	cmd := gitCommand("cat-file", "-p", untrustedArg)

	wantArgs := []string{
		"git",
		"--no-pager",
		"--no-replace-objects",
		"-c", "core.fsmonitor=false",
		"-c", "core.hooksPath=/dev/null",
		"cat-file",
		"-p",
		untrustedArg,
	}
	if !slices.Equal(cmd.Args, wantArgs) {
		t.Fatalf("gitCommand Args = %#v, want %#v", cmd.Args, wantArgs)
	}

	// Verify final effective values in cmd.Environ() (last entry wins per POSIX/Go).
	effective := map[string]string{}
	for _, kv := range cmd.Environ() {
		if k, v, ok := strings.Cut(kv, "="); ok {
			effective[k] = v
		}
	}
	wantEnv := map[string]string{
		"GIT_ALLOW_PROTOCOL":    "",
		"GIT_NO_LAZY_FETCH":     "1",
		"GIT_OPTIONAL_LOCKS":    "0",
		"GIT_LITERAL_PATHSPECS": "0",
	}
	for k, want := range wantEnv {
		got, ok := effective[k]
		if !ok || got != want {
			t.Errorf("gitCommand Environ()[%q] = %q (present=%v), want %q", k, got, ok, want)
		}
	}
}

// TestWorktreeSelectionIgnoresInheritedLiteralPathspecs verifies that inherited
// GIT_LITERAL_PATHSPECS=1 breaks raw magic pathspecs (:/ and :(top,literal)dir)
// while production gitCommand normalizes GIT_LITERAL_PATHSPECS=0 so worktree
// tracked and untracked selection matches the normal environment control.
func TestWorktreeSelectionIgnoresInheritedLiteralPathspecs(t *testing.T) {
	testgit.IsolateProcess(t)
	dir := t.TempDir()
	testgit.Run(t, dir, "init", "-q")
	sub := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	tracked := filepath.Join(sub, "test_tracked.py")
	if err := os.WriteFile(tracked, []byte("def test_ok():\n    assert 1 == 1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	testgit.Run(t, dir, "add", "pkg/test_tracked.py")
	testgit.Run(t, dir, "commit", "-q", "-m", "initial")

	untracked := filepath.Join(sub, "test_untracked.py")
	if err := os.WriteFile(untracked, []byte("def test_new():\n    assert 2 == 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// Control: raw git with GIT_LITERAL_PATHSPECS=1 treats ":/" and ":(top,literal)pkg" literally.
	rawRoot := testgit.Command(dir, "ls-files", "--stage", "--full-name", "-z", "--", ":/")
	rawRoot.Env = testgit.Env("GIT_LITERAL_PATHSPECS=1")
	if out, err := rawRoot.Output(); err == nil && strings.Contains(string(out), "pkg/test_tracked.py") {
		t.Fatalf("expected raw git with GIT_LITERAL_PATHSPECS=1 not to expand :/ magic pathspec, got %q", string(out))
	}
	rawUntracked := testgit.Command(dir, "ls-files", "--others", "--exclude-standard", "--full-name", "-z", "--", ":(top,literal)pkg")
	rawUntracked.Env = testgit.Env("GIT_LITERAL_PATHSPECS=1")
	if out, err := rawUntracked.Output(); err == nil && strings.Contains(string(out), "pkg/test_untracked.py") {
		t.Fatalf("expected raw git with GIT_LITERAL_PATHSPECS=1 not to expand :(top,literal)pkg, got %q", string(out))
	}

	// Production reader under normal control vs inherited GIT_LITERAL_PATHSPECS=1.
	t.Chdir(sub)
	normalSnap, err := snapshotOf("", []string{"pkg"}, 1, nil, nil, nil)
	if err != nil {
		t.Fatalf("normal snapshotOf failed: %v", err)
	}
	normalUntracked, err := normalSnap.named.untrackedTests(normalSnap.root, "pkg")
	if err != nil {
		t.Fatalf("normal untrackedTests failed: %v", err)
	}

	t.Setenv("GIT_LITERAL_PATHSPECS", "1")
	overrideSnap, err := snapshotOf("", []string{"pkg"}, 1, nil, nil, nil)
	if err != nil {
		t.Fatalf("inherited GIT_LITERAL_PATHSPECS=1 snapshotOf failed: %v", err)
	}
	overrideUntracked, err := overrideSnap.named.untrackedTests(overrideSnap.root, "pkg")
	if err != nil {
		t.Fatalf("inherited GIT_LITERAL_PATHSPECS=1 untrackedTests failed: %v", err)
	}

	if !normalSnap.tracked["pkg/test_tracked.py"] || !overrideSnap.tracked["pkg/test_tracked.py"] {
		t.Fatalf("tracked selection mismatch: normal=%v override=%v", normalSnap.tracked, overrideSnap.tracked)
	}
	if normalUntracked != "pkg/test_untracked.py" || overrideUntracked != "pkg/test_untracked.py" {
		t.Fatalf("untracked selection mismatch: normal=%q override=%q", normalUntracked, overrideUntracked)
	}
}
