// Copyright 2026 Painted Wolf LLC
// SPDX-License-Identifier: Apache-2.0

// Package testgit runs Git commands isolated from inherited repository-routing
// environment variables so temporary fixtures and test readers stay scoped to
// their target checkout without mutating process-wide environment state.
package testgit

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// disabledXDGConfigHome points XDG_CONFIG_HOME below os.DevNull so Git never
// falls back to host global ignore files and tests create no temporary dirs.
var disabledXDGConfigHome = filepath.Join(os.DevNull, "thinmint-no-xdg")

// StripEnv returns a copy of env with all GIT_* variables removed so inherited
// repository, index, work-tree, and config overrides cannot redirect commands.
func StripEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, entry := range env {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			continue
		}
		out = append(out, entry)
	}
	return out
}

// Env returns an isolated per-command environment based on os.Environ with all
// inherited GIT_* variables stripped, global/system Git config and XDG global
// ignore files disabled, and extra appended last.
func Env(extra ...string) []string {
	base := StripEnv(os.Environ())
	out := make([]string, 0, len(base)+4+len(extra))
	for _, entry := range base {
		key, _, _ := strings.Cut(entry, "=")
		if key == "XDG_CONFIG_HOME" {
			continue
		}
		out = append(out, entry)
	}
	out = append(out,
		"GIT_CONFIG_GLOBAL="+os.DevNull,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0",
		"XDG_CONFIG_HOME="+disabledXDGConfigHome,
	)
	out = append(out, extra...)
	return out
}

// IsolateProcess strips all inherited GIT_* variables from the current test
// process (restored automatically via t.Setenv) and disables global/system Git
// config and XDG global ignore files. Call only in non-parallel tests that run
// in-process production Git readers (such as engine.Scan) inside a temporary
// checkout.
func IsolateProcess(t testing.TB) {
	t.Helper()
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(key, "GIT_") {
			t.Setenv(key, "")
			if err := os.Unsetenv(key); err != nil {
				t.Fatalf("unset %s: %v", key, err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	t.Setenv("XDG_CONFIG_HOME", disabledXDGConfigHome)
	t.Setenv("GIT_CONFIG_COUNT", "2")
	t.Setenv("GIT_CONFIG_KEY_0", "maintenance.auto")
	t.Setenv("GIT_CONFIG_VALUE_0", "false")
	t.Setenv("GIT_CONFIG_KEY_1", "gc.auto")
	t.Setenv("GIT_CONFIG_VALUE_1", "0")
}

func gitCommand(dir string, extraArgs, extraEnv []string, args ...string) *exec.Cmd {
	full := make([]string, 0, len(args)+len(extraArgs)+6)
	if dir != "" {
		full = append(full, "-C", dir)
	}
	full = append(full, extraArgs...)
	full = append(full, "-c", "maintenance.auto=false", "-c", "gc.auto=0")
	full = append(full, args...)
	cmd := exec.Command("git", full...)
	cmd.Env = Env(extraEnv...)
	return cmd
}

// Command returns an exec.Cmd for git scoped to dir (when non-empty) with an
// isolated per-command environment and automatic maintenance disabled.
func Command(dir string, args ...string) *exec.Cmd {
	return gitCommand(dir, nil, nil, args...)
}

// FixtureCommand returns an exec.Cmd for git fixture setup scoped to dir with
// hooks and automatic maintenance disabled, deterministic author/committer
// identity, and isolated env.
func FixtureCommand(dir string, args ...string) *exec.Cmd {
	return gitCommand(dir,
		[]string{"-c", "core.hooksPath=/dev/null"},
		[]string{
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.invalid",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.invalid",
		},
		args...,
	)
}

// Run executes a fixture Git command scoped to dir and fails t on error.
func Run(t testing.TB, dir string, args ...string) string {
	t.Helper()
	return run(t, FixtureCommand(dir, args...), args)
}

// RunWithEnv executes a fixture Git command scoped to dir with extra env vars
// appended to the isolated environment, failing t on error.
func RunWithEnv(t testing.TB, dir string, extra []string, args ...string) string {
	t.Helper()
	cmd := FixtureCommand(dir, args...)
	cmd.Env = append(cmd.Env, extra...)
	return run(t, cmd, args)
}

func run(t testing.TB, cmd *exec.Cmd, args []string) string {
	t.Helper()
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}
