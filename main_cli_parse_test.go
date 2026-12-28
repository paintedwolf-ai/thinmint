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

	t.Run("non-rules commands with validate token and valid bundle never enter rules validate branch", func(t *testing.T) {
		dir := t.TempDir()
		bundleDir := filepath.Join(dir, "bundle")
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

		// predicates validate <bundle> must fail with usage (exit 2), never validate the bundle.
		var predOut bytes.Buffer
		err := runTo([]string{"predicates", "validate", bundleDir}, &predOut)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(predicates validate %s) = %v (exit %d), want usage (exit 2)", bundleDir, err, exitCode(err))
		}
		if strings.Contains(predOut.String(), "rules,") {
			t.Fatalf("predicates validate unexpectedly wrote validation output: %q", predOut.String())
		}

		// explain validate <bundle> must not validate the bundle or succeed as rules validate.
		var expOut bytes.Buffer
		err = runTo([]string{"explain", "validate", bundleDir}, &expOut)
		if err == nil {
			t.Fatalf("runTo(explain validate %s) unexpectedly succeeded with output %q", bundleDir, expOut.String())
		}
		if strings.Contains(expOut.String(), "rules,") {
			t.Fatalf("explain validate unexpectedly wrote validation output: %q", expOut.String())
		}

		// scan with a real target directory literally named "validate" plus a second target
		// and --rules-file must scan rather than entering rules validate or hitting a path conflict.
		validateTarget := filepath.Join(dir, "validate")
		if err := os.MkdirAll(validateTarget, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(validateTarget, "sample_test.py"), []byte("def test_ok():\n    assert 1 == 1\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		t.Chdir(dir)
		var scanOut bytes.Buffer
		err = runTo([]string{"scan", "--format", "json", "--rules-file", bundleDir, "validate", bundleDir}, &scanOut)
		if err != nil {
			t.Fatalf("runTo(scan --rules-file bundle validate bundle) = %v, want scan success without validation-path conflict", err)
		}
		if !strings.HasPrefix(strings.TrimSpace(scanOut.String()), "{") {
			t.Fatalf("expected JSON scan report, got %q", scanOut.String())
		}
	})
}
