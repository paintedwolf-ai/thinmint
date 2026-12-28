package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCLIRuntimeValidateLiteralDashHelpAndErrorOrdering(t *testing.T) {
	t.Run("rules validate --help validates a real disposable directory literally named --help", func(t *testing.T) {
		dir := t.TempDir()
		bundleDir := filepath.Join(dir, "--help")
		if err := os.MkdirAll(bundleDir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"helper.json", "rule.yaml"} {
			src, err := os.ReadFile(filepath.Join("examples", "early-return", name))
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bundleDir, name), src, 0o600); err != nil {
				t.Fatal(err)
			}
		}
		t.Chdir(dir)
		var out bytes.Buffer
		if err := runTo([]string{"rules", "validate", "--help"}, &out); err != nil {
			t.Fatalf("runTo(rules validate --help) = %v, want nil (exit code %d)", err, exitCode(err))
		}
		// Extra tail after literal --help still fails with usage (exit 2).
		err := runTo([]string{"rules", "validate", "--help", "extra"}, &out)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(rules validate --help extra) = %v (exit %d), want usage (exit 2)", err, exitCode(err))
		}
	})

	t.Run("rules schema --help fails with usage while rules reference --help succeeds", func(t *testing.T) {
		var out bytes.Buffer
		err := runTo([]string{"rules", "schema", "--help"}, &out)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(rules schema --help) = %v (exit %d), want usage (exit 2)", err, exitCode(err))
		}
		if err := runTo([]string{"rules", "reference", "--help"}, &out); err != nil {
			t.Fatalf("runTo(rules reference --help) = %v, want nil", err)
		}
	})

	t.Run("frameworks.Extended error precedes Stage-2 extra-argument usage error", func(t *testing.T) {
		var out bytes.Buffer
		missing := filepath.Join(t.TempDir(), "missing-frameworks.yaml")
		err := runTo([]string{"frameworks", "--frameworks-file", missing, "extra"}, &out)
		if err == nil || errors.Is(err, usage) {
			t.Fatalf("runTo(frameworks --frameworks-file missing extra) = %v, want frameworks.Extended error before usage", err)
		}
		if !strings.Contains(err.Error(), "missing-frameworks.yaml") {
			t.Fatalf("expected frameworks file error, got %v", err)
		}
	})
}
