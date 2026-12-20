package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestRC14TrivialOperands(t *testing.T) {
	src := `def test_string_literal():
    assert "total == 120"

def test_number_literal():
    assert 42

def test_empty_affix():
    s = str(compute())
    assert s.startswith("")

def test_control_var():
    name = compute()
    assert name

def test_control_nonliteral_affix():
    s = str(compute())
    prefix = expected_prefix()
    assert s.startswith(prefix)

def test_control_nonempty_affix():
    s = str(compute())
    assert s.startswith("ok")
`
	dir := t.TempDir()
	runGit := func(args ...string) {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(),
			"GIT_AUTHOR_NAME=Test",
			"GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test",
			"GIT_COMMITTER_EMAIL=test@example.com",
		)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, string(out))
		}
	}
	runGit("init", "-q")
	if err := os.WriteFile(filepath.Join(dir, "test_rc14.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{"T405"}})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T405" && f.Witness != nil {
				got[g.Test] = f.Witness.Value
			}
		}
	}

	for testName, wantSub := range map[string]string{
		"test_string_literal": "string literal",
		"test_number_literal": "number literal",
		"test_empty_affix":    "empty affix",
	} {
		if !strings.Contains(got[testName], wantSub) {
			t.Errorf("%s: T405 witness = %q, want substring %q", testName, got[testName], wantSub)
		}
	}
	for _, ctrl := range []string{"test_control_var", "test_control_nonliteral_affix", "test_control_nonempty_affix"} {
		if w, ok := got[ctrl]; ok {
			t.Errorf("control %s unexpectedly reported T405 (%q)", ctrl, w)
		}
	}
}
