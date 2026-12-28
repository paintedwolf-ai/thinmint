package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func copyEarlyReturnBundle(t *testing.T, dst string) {
	t.Helper()
	if err := os.MkdirAll(dst, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"helper.json", "rule.yaml"} {
		src, err := os.ReadFile(filepath.Join("examples", "early-return", name))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dst, name), src, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCLIRuntimeValidateLiteralDashHelpAndErrorOrdering(t *testing.T) {
	t.Run("rules validate --help validates a real disposable directory and rejects missing literal --help", func(t *testing.T) {
		validRoot := t.TempDir()
		copyEarlyReturnBundle(t, filepath.Join(validRoot, "--help"))
		t.Chdir(validRoot)
		var out bytes.Buffer
		if err := runTo([]string{"rules", "validate", "--help"}, &out); err != nil {
			t.Fatalf("runTo(rules validate --help) on valid bundle = %v, want nil (exit code %d)", err, exitCode(err))
		}
		// Extra tail after literal --help still fails with usage (exit 2).
		err := runTo([]string{"rules", "validate", "--help", "extra"}, &out)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(rules validate --help extra) = %v (exit %d), want usage (exit 2)", err, exitCode(err))
		}

		// Contrast: when no --help bundle exists, rules validate --help must fail
		// as a bundle validation error (not succeed as help output).
		emptyRoot := t.TempDir()
		t.Chdir(emptyRoot)
		err = runTo([]string{"rules", "validate", "--help"}, &out)
		if err == nil || errors.Is(err, usage) || exitCode(err) == 0 {
			t.Fatalf("runTo(rules validate --help) with missing directory = %v (exit %d), want non-usage validation error", err, exitCode(err))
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
		if err == nil || errors.Is(err, usage) || !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("runTo(frameworks --frameworks-file missing extra) = %v, want frameworks.Extended os.ErrNotExist before usage", err)
		}
	})

	t.Run("non-rules commands with validate token and valid bundle never enter rules validate branch", func(t *testing.T) {
		dir := t.TempDir()
		bundleDir := filepath.Join(dir, "bundle")
		copyEarlyReturnBundle(t, bundleDir)

		// predicates validate <bundle> must fail with usage (exit 2).
		var predOut bytes.Buffer
		err := runTo([]string{"predicates", "validate", bundleDir}, &predOut)
		if !errors.Is(err, usage) || exitCode(err) != 2 {
			t.Fatalf("runTo(predicates validate %s) = %v (exit %d), want usage (exit 2)", bundleDir, err, exitCode(err))
		}

		// explain validate <bundle> must fail with a non-zero exit (not validate the bundle).
		var expOut bytes.Buffer
		err = runTo([]string{"explain", "validate", bundleDir}, &expOut)
		if err == nil || exitCode(err) == 0 {
			t.Fatalf("runTo(explain validate %s) = %v (exit %d), want non-zero failure", bundleDir, err, exitCode(err))
		}

		// scan with a real target directory literally named "validate" containing a test
		// that triggers the custom rule from --rules-file must scan rather than entering
		// rules validate or hitting a validation-path conflict.
		validateTarget := filepath.Join(dir, "validate")
		if err := os.MkdirAll(validateTarget, 0o700); err != nil {
			t.Fatal(err)
		}
		sampleTest := `import sys
def test_items():
    rows = sys.argv[1:]
    if len(rows) == 0:
        return
    for item in rows:
        assert item == "wolf"
`
		if err := os.WriteFile(filepath.Join(validateTarget, "test_items.py"), []byte(sampleTest), 0o600); err != nil {
			t.Fatal(err)
		}
		initGit := exec.Command("git", "init", dir)
		if out, err := initGit.CombinedOutput(); err != nil {
			t.Fatalf("git init: %v (%s)", err, out)
		}
		addGit := exec.Command("git", "-C", dir, "add", "validate/test_items.py")
		if out, err := addGit.CombinedOutput(); err != nil {
			t.Fatalf("git add: %v (%s)", err, out)
		}
		t.Chdir(dir)
		var scanOut bytes.Buffer
		err = runTo([]string{"scan", "--format", "json", "--rules-file", bundleDir, "validate", bundleDir}, &scanOut)
		if err != nil && exitCode(err) != 1 {
			t.Fatalf("runTo(scan --rules-file bundle validate bundle) = %v (exit %d), want scan completion (exit 0 or 1)", err, exitCode(err))
		}
		var rep engine.Report
		if err := json.Unmarshal(scanOut.Bytes(), &rep); err != nil {
			t.Fatalf("decode scan JSON report: %v (output=%q)", err, scanOut.String())
		}
		if rep.Run.Files != 1 || rep.Run.Tests != 1 {
			t.Fatalf("scan report Files=%d Tests=%d, want 1 and 1", rep.Run.Files, rep.Run.Tests)
		}
		if len(rep.Groups) != 1 || rep.Groups[0].Test != "test_items" || len(rep.Groups[0].Findings) != 1 || rep.Groups[0].Findings[0].Rule.ID != "Study01" {
			t.Fatalf("unexpected scan findings for custom rule bundle: %+v", rep.Groups)
		}
	})
}
