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
	phpSrc := `<?php

test('pest true toBeTrue', function (): void {
    expect(true)->toBeTrue();
});

test('pest false not() toBeTrue', function (): void {
    expect(false)->not()->toBeTrue();
});

test('pest control true not() toBeTrue', function (): void {
    expect(true)->not()->toBeTrue();
});

test('pest control false not() toBeFalse', function (): void {
    expect(false)->not()->toBeFalse();
});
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
	if err := os.MkdirAll(filepath.Join(dir, "tests"), 0o755); err != nil {
		t.Fatal(err)
	}
	files := map[string]string{
		"spec/truthy_spec.rb":  rubySrc,
		"truthy.test.js":       jsSrc,
		"test_truthy.py":       pySrc,
		"tests/TruthyTest.php": phpSrc,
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

	type wantPositive struct {
		name string
		path string
		line int
	}
	positives := []wantPositive{
		{"true be_truthy", "spec/truthy_spec.rb", 7},
		{"false be_falsy", "spec/truthy_spec.rb", 11},
		{"false be_falsey", "spec/truthy_spec.rb", 15},
		{"false not_to be_truthy", "spec/truthy_spec.rb", 19},
		{"true not_to be_falsy", "spec/truthy_spec.rb", 23},
		{"true bare be", "spec/truthy_spec.rb", 27},
		{"js true toBeTruthy", "truthy.test.js", 2},
		{"js false toBeFalsy", "truthy.test.js", 6},
		{"test_py_true", "test_truthy.py", 2},
		{"test_py_not_false", "test_truthy.py", 5},
		{"pest true toBeTrue", "tests/TruthyTest.php", 4},
		{"pest false not() toBeTrue", "tests/TruthyTest.php", 8},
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
		"pest control true not() toBeTrue",
		"pest control false not() toBeFalse",
	}
	wantTotal := len(positives) + len(controls)
	if rep.Run.Tests != wantTotal {
		t.Fatalf("discovered %d tests, want %d", rep.Run.Tests, wantTotal)
	}
	for _, p := range positives {
		if !discovered[p.name] {
			t.Fatalf("expected positive test %q not discovered (discovered=%v)", p.name, discovered)
		}
	}
	for _, name := range controls {
		if !discovered[name] {
			t.Fatalf("expected control test %q not discovered (discovered=%v)", name, discovered)
		}
	}

	findingsByTest := map[string][]engine.Finding{}
	totalFindings := 0
	for _, g := range rep.Groups {
		for _, f := range g.Findings {
			if f.Rule.ID == "T405" {
				findingsByTest[g.Test] = append(findingsByTest[g.Test], f)
				totalFindings++
			}
		}
	}

	if totalFindings != len(positives) {
		t.Errorf("total T405 findings = %d, want %d (byTest=%v)", totalFindings, len(positives), findingsByTest)
	}
	for _, p := range positives {
		fs := findingsByTest[p.name]
		if len(fs) != 1 {
			t.Errorf("positive %q reported %d T405 findings, want 1", p.name, len(fs))
			continue
		}
		f := fs[0]
		if f.Span.Path != p.path || f.Span.Line != p.line || f.Span.Start >= f.Span.End {
			t.Errorf("positive %q span = %s:%d [%d,%d), want %s:%d with non-empty byte range", p.name, f.Span.Path, f.Span.Line, f.Span.Start, f.Span.End, p.path, p.line)
		}
		if f.Witness == nil {
			t.Errorf("positive %q missing witness", p.name)
			continue
		}
		if f.Witness.Type != "source_span" || f.Witness.Value == "" {
			t.Errorf("positive %q witness = %+v, want type=source_span with non-empty value", p.name, f.Witness)
		}
	}
	for _, name := range controls {
		if fs := findingsByTest[name]; len(fs) != 0 {
			t.Errorf("control %q unexpectedly reported %d T405 finding(s)", name, len(fs))
		}
	}
}
