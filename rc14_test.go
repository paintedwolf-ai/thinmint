package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/frameworks"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/index"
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

	plan := bundledPlanForTests(t)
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

func TestRubyBareZeroArgCallsAndPestNotLowering(t *testing.T) {
	rubySrc := `def flag
  false
end

class Box
  def flag
    false
  end
end

RSpec.describe "zero-arg methods" do
  it "bare zero-arg method" do
    expect(flag).to be_truthy
  end

  it "called zero-arg method" do
    expect(flag()).to be_truthy
  end

  it "bare zero-arg receiver method" do
    box = Box.new
    expect(box.flag).to be_truthy
  end
end
`
	pySrc := `def flag():
    return False

def test_py_callable_ref():
    assert flag

def test_py_called_ref():
    assert flag()

def test_py_true_literal():
    assert True

def test_py_not_false_literal():
    assert not False

def test_py_false_literal():
    assert False
`
	phpSrc := `<?php

use PHPUnit\Framework\ExpectationFailedException;

test('pest not() toBeTrue', function (): void {
    $v = compute();
    expect($v)->not()->toBeTrue();
});

test('pest not property toBeTrue', function (): void {
    $v = compute();
    expect($v)->not->toBeTrue();
});

test('pest not() toBeFalse', function (): void {
    $v = compute();
    expect($v)->not()->toBeFalse();
});

it('expected failure with not()', function (): void {
    expect(true)->not()->toBeTrue('custom msg');
})->throws(ExpectationFailedException::class, 'custom msg');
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
		"spec/truthy_spec.rb": rubySrc,
		"test_callable.py":    pySrc,
		"tests/NotTest.php":   phpSrc,
	}
	tracked := map[string]bool{}
	for rel := range files {
		tracked[rel] = true
	}
	idx := index.New(tracked, frameworks.Builtin())
	for rel, content := range files {
		if err := os.WriteFile(filepath.Join(dir, rel), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := idx.Add(rel, []byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	byName := map[string]*graph.Test{}
	open := idx.Open()
	for rel := range files {
		for _, gt := range open.Tests(rel) {
			byName[gt.Name] = gt
		}
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	plan := bundledPlanForTests(t)
	rep, err := engine.Scan(plan, engine.Options{
		Severity: "low",
		Rules:    []string{"T405"},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Direct graph assertions for Ruby bare zero-arg methods vs Python callable reference.
	for _, name := range []string{"bare zero-arg method", "called zero-arg method", "bare zero-arg receiver method", "test_py_called_ref"} {
		gt := byName[name]
		if gt == nil {
			t.Fatalf("expected test %q not discovered", name)
		}
		if len(gt.Checks) != 1 || gt.Checks[0].Kind != "truthy" || len(gt.Checks[0].Operands) != 1 {
			t.Fatalf("%q: unexpected checks %+v", name, gt.Checks)
		}
		if gt.Checks[0].Operands[0].AlwaysTruthy {
			t.Errorf("%q: operand unexpectedly marked AlwaysTruthy", name)
		}
	}
	pyRef := byName["test_py_callable_ref"]
	if pyRef == nil || len(pyRef.Checks) != 1 || pyRef.Checks[0].Kind != "truthy" || len(pyRef.Checks[0].Operands) != 1 {
		t.Fatalf("test_py_callable_ref: unexpected graph test %+v", pyRef)
	}
	if !pyRef.Checks[0].Operands[0].AlwaysTruthy {
		t.Errorf("test_py_callable_ref: expected callable reference to be AlwaysTruthy")
	}

	// Direct graph assertions for Pest ->not() method-call negation.
	wantPestKinds := map[string]string{
		"pest not() toBeTrue":         "falsy",
		"pest not property toBeTrue":  "falsy",
		"pest not() toBeFalse":        "truthy",
		"expected failure with not()": "falsy",
	}
	for name, wantKind := range wantPestKinds {
		gt := byName[name]
		if gt == nil {
			t.Fatalf("expected Pest test %q not discovered", name)
		}
		foundKind := false
		for _, c := range gt.Checks {
			if c.Kind == "condition" {
				t.Errorf("%q: unexpected unmodeled condition check %+v", name, c)
			}
			if c.Kind == wantKind {
				foundKind = true
			}
		}
		if !foundKind {
			t.Errorf("%q: did not lower to check kind %q (checks=%+v)", name, wantKind, gt.Checks)
		}
	}
	if ef := byName["expected failure with not()"]; len(ef.Unknowns) != 0 {
		t.Errorf("expected failure with not(): unexpected unknowns %+v", ef.Unknowns)
	}

	type wantPositive struct {
		name string
		path string
		line int
	}
	positives := []wantPositive{
		{"test_py_callable_ref", "test_callable.py", 5},
		{"test_py_true_literal", "test_callable.py", 11},
		{"test_py_not_false_literal", "test_callable.py", 14},
	}
	controls := []string{
		"bare zero-arg method",
		"called zero-arg method",
		"bare zero-arg receiver method",
		"test_py_called_ref",
		"test_py_false_literal",
		"pest not() toBeTrue",
		"pest not property toBeTrue",
		"pest not() toBeFalse",
		"expected failure with not()",
	}
	wantTotal := len(positives) + len(controls)
	if rep.Run.Tests != wantTotal {
		t.Fatalf("discovered %d tests, want %d", rep.Run.Tests, wantTotal)
	}
	for _, p := range positives {
		if byName[p.name] == nil {
			t.Fatalf("expected positive test %q not discovered", p.name)
		}
	}
	for _, name := range controls {
		if byName[name] == nil {
			t.Fatalf("expected control test %q not discovered", name)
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
		if f.Witness == nil || f.Witness.Type != "source_span" || f.Witness.Value == "" {
			t.Errorf("positive %q witness = %+v, want type=source_span with non-empty value", p.name, f.Witness)
		}
	}
	for _, name := range controls {
		if fs := findingsByTest[name]; len(fs) != 0 {
			t.Errorf("control %q unexpectedly reported %d T405 finding(s)", name, len(fs))
		}
	}
}
