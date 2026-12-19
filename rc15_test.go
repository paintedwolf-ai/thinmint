package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
)

func TestRC15VacuousIterationT639(t *testing.T) {
	appSrc := `def normalize(xs):
    out = list(xs)
    return out
`
	src := `from app import normalize

def test_for_loop_over_prod():
    for name in normalize(["a"]):
        assert name == "a"

def test_all_quantifier_over_prod():
    assert all(n == "z" for n in normalize(["z"]))

def test_control_len_checked():
    out = normalize(["a", "b"])
    assert len(out) == 2
    for name in out:
        assert name == "a"

def test_control_literal_loop():
    for name in ["a", "b"]:
        assert name == "a"

def test_control_any_quantifier():
    assert any(n == "z" for n in normalize(["z"]))

def test_control_unknown_escape():
    out = normalize(["a"])
    unknown_check(out)
    for name in out:
        assert name == "a"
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
	if err := os.WriteFile(filepath.Join(dir, "app.py"), []byte(appSrc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "test_rc15.py"), []byte(src), 0o644); err != nil {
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
	rep, err := engine.Scan(plan, engine.Options{Severity: "low", Rules: []string{"T639"}})
	if err != nil {
		t.Fatal(err)
	}
	flagged := map[string]bool{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T639" {
				flagged[g.Test] = true
			}
		}
	}

	for _, pos := range []string{"test_for_loop_over_prod", "test_all_quantifier_over_prod"} {
		if !flagged[pos] {
			t.Errorf("%s: expected T639, got %v", pos, flagged)
		}
	}
	for _, ctrl := range []string{"test_control_len_checked", "test_control_literal_loop", "test_control_any_quantifier", "test_control_unknown_escape"} {
		if flagged[ctrl] {
			t.Errorf("control %s unexpectedly reported T639", ctrl)
		}
	}
}
