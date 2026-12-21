package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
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

func TestBooleanLiteralTruthiness(t *testing.T) {
	rubySrc := `def flag
  false
end

RSpec.describe "truthiness" do
  it "true be_truthy" do
    expect(true).to be_truthy
  end

  it "false be_falsy" do
    expect(false).to be_falsy
  end

  it "false be_falsey" do
    expect(false).to be_falsey
  end

  it "false not_to be_truthy" do
    expect(false).not_to be_truthy
  end

  it "true not_to be_falsy" do
    expect(true).not_to be_falsy
  end

  it "true bare be" do
    expect(true).to be
  end

  it "control false be_truthy" do
    expect(false).to be_truthy
  end

  it "control dynamic be_truthy" do
    actual = compute()
    expect(actual).to be_truthy
  end

  it "control true be_falsy" do
    expect(true).to be_falsy
  end

  it "control true not_to be_truthy" do
    expect(true).not_to be_truthy
  end

  it "control false not_to be_falsy" do
    expect(false).not_to be_falsy
  end

  it "control nil be_truthy" do
    expect(nil).to be_truthy
  end

  it "control indirect variable" do
    ok = true
    run { ok = false }
    expect(ok).to be_truthy
  end

  it "control bare zero-arg method" do
    expect(flag).to be_truthy
  end

  it "control called zero-arg method" do
    expect(flag()).to be_truthy
  end
end
`
	jsSrc := `test("js true toBeTruthy", () => {
  expect(true).toBeTruthy();
});

test("js false toBeFalsy", () => {
  expect(false).toBeFalsy();
});

test("js control false toBeTruthy", () => {
  expect(false).toBeTruthy();
});

test("js control true toBeFalsy", () => {
  expect(true).toBeFalsy();
});

test("js control dynamic toBeTruthy", () => {
  const actual = compute();
  expect(actual).toBeTruthy();
});
`
	pySrc := `def test_py_true():
    assert True

def test_py_not_false():
    assert not False

def test_py_control_false():
    assert False

def test_py_control_dynamic():
    actual = compute()
    assert actual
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
	if err := os.MkdirAll(filepath.Join(dir, "spec"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"spec/truthy_spec.rb": rubySrc,
		"truthy.test.js":      jsSrc,
		"test_truthy.py":      pySrc,
	}
	var idx graph.Index
	tracked := map[string]bool{}
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := idx.Add(rel, []byte(content)); err != nil {
			t.Fatal(err)
		}
		tracked[rel] = true
	}
	discovered := map[string]bool{}
	idx.Tests(tracked, func(gt *graph.Test) {
		discovered[gt.Name] = true
	})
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
	rep, err := engine.Scan(plan, engine.Options{
		Severity: "low",
		Rules:    []string{"T405"},
	})
	if err != nil {
		t.Fatal(err)
	}

	positives := []string{
		"true be_truthy",
		"false be_falsy",
		"false be_falsey",
		"false not_to be_truthy",
		"true not_to be_falsy",
		"true bare be",
		"js true toBeTruthy",
		"js false toBeFalsy",
		"test_py_true",
		"test_py_not_false",
	}
	controls := []string{
		"control false be_truthy",
		"control dynamic be_truthy",
		"control true be_falsy",
		"control true not_to be_truthy",
		"control false not_to be_falsy",
		"control nil be_truthy",
		"control indirect variable",
		"control bare zero-arg method",
		"control called zero-arg method",
		"js control false toBeTruthy",
		"js control true toBeFalsy",
		"js control dynamic toBeTruthy",
		"test_py_control_false",
		"test_py_control_dynamic",
	}
	wantTotal := len(positives) + len(controls)
	if rep.Run.Tests != wantTotal {
		t.Fatalf("discovered %d tests, want %d", rep.Run.Tests, wantTotal)
	}
	for _, name := range append(append([]string{}, positives...), controls...) {
		if !discovered[name] {
			t.Fatalf("expected test %q not discovered (discovered=%v)", name, discovered)
		}
	}

	found := map[string]bool{}
	witnesses := map[string]string{}
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T405" {
				found[g.Test] = true
				if f.Witness != nil {
					witnesses[g.Test] = f.Witness.Value
				}
			}
		}
	}

	for _, name := range positives {
		if !found[name] {
			t.Errorf("positive %q did not report T405 (found=%v)", name, found)
			continue
		}
		if w := witnesses[name]; !strings.Contains(w, "literal boolean constant") {
			t.Errorf("positive %q T405 witness = %q, want literal boolean constant explanation", name, w)
		}
	}
	for _, name := range controls {
		if found[name] {
			t.Errorf("control %q unexpectedly reported T405 (witness=%q)", name, witnesses[name])
		}
	}
	if len(found) != len(positives) {
		t.Errorf("T405 findings count = %d, want %d (found=%v)", len(found), len(positives), found)
	}
}
