package engine

import (
	"slices"
	"strings"
	"testing"
)

// TestGitCommandHardening inspects the actual exec.Cmd constructed by gitCommand
// without starting any subprocess, verifying executable, flag/config ordering,
// preserved argument boundaries, and final environment overrides.
func TestGitCommandHardening(t *testing.T) {
	t.Setenv("GIT_ALLOW_PROTOCOL", "https:ssh")
	t.Setenv("GIT_NO_LAZY_FETCH", "0")
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")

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
		"GIT_ALLOW_PROTOCOL": "",
		"GIT_NO_LAZY_FETCH":  "1",
		"GIT_OPTIONAL_LOCKS": "0",
	}
	for k, want := range wantEnv {
		got, ok := effective[k]
		if !ok || got != want {
			t.Errorf("gitCommand Environ()[%q] = %q (present=%v), want %q", k, got, ok, want)
		}
	}
}
