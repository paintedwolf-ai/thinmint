package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestFactsBrowserAndDiff(t *testing.T) {
	src := `def compute():
    return [1, 2]

def test_type_only():
    x = compute()
    assert isinstance(x, list)

def test_exact_eq():
    x = compute()
    assert x == [1, 2]

def test_unresolved():
    x = compute()
    missing_helper(x)
    assert len(x) == 2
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
	if err := os.WriteFile(filepath.Join(dir, "test_facts.py"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit("add", ".")
	runGit("commit", "-q", "-m", "init")

	orig, _ := os.Getwd()
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(orig) })

	// WB02 positive: type-only test has check_kind(type) = true and closed_checks = true.
	typeRep, err := engine.InspectFacts(engine.Options{}, "test_facts.py::test_type_only", "", "")
	if err != nil {
		t.Fatal(err)
	}
	var sawType, sawClosed bool
	for _, e := range typeRep.Entities {
		for _, f := range e.Facts {
			if e.Kind == "Check" && f.Name == "check_kind" && f.Arg == "type" && f.Truth == query.True {
				sawType = true
			}
			if e.Kind == "Test" && f.Name == "closed_checks" && f.Truth == query.True {
				sawClosed = true
			}
		}
	}
	if !sawType || !sawClosed {
		t.Fatalf("expected check_kind(type)=true (%v) and closed_checks=true (%v)", sawType, sawClosed)
	}

	// WB02 countercase: nonexistent test fails.
	if _, err := engine.InspectFacts(engine.Options{}, "test_facts.py::does_not_exist", "", ""); err == nil {
		t.Fatal("expected error for missing test")
	}

	// WB02 countercase: unresolved helper records unknown.
	unresRep, err := engine.InspectFacts(engine.Options{}, "test_facts.py::test_unresolved", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(unresRep.Unknowns) == 0 {
		t.Fatal("expected unknowns on test_unresolved")
	}

	// WB03: diff between type-only and exact-equality shows check_kind type vs equality.
	eqRep, err := engine.InspectFacts(engine.Options{}, "test_facts.py::test_exact_eq", "", "")
	if err != nil {
		t.Fatal(err)
	}
	diff := engine.DiffFacts(typeRep, eqRep)
	var sawTypeDiff, sawEqDiff bool
	for _, row := range diff.Diffs {
		if row.EntityKind == "Check" && row.Fact == "check_kind" && row.Arg == "type" && row.Left == query.True && row.Right == query.False {
			sawTypeDiff = true
		}
		if row.EntityKind == "Check" && row.Fact == "check_kind" && row.Arg == "equality" && row.Left == query.False && row.Right == query.True {
			sawEqDiff = true
		}
	}
	if !sawTypeDiff || !sawEqDiff {
		t.Fatalf("expected type and equality check_kind diffs, got %+v", diff.Diffs)
	}

	// WB04: why-not trace explains silence on unresolved helper and clean control.
	plan, err := compile("", false)
	if err != nil {
		t.Fatal(err)
	}
	whyUnres, err := engine.ExplainRule(plan, engine.Options{}, "T703", "test_facts.py::test_unresolved")
	if err != nil {
		t.Fatal(err)
	}
	if len(whyUnres.Unknowns) == 0 {
		t.Fatal("expected declaration unknowns in why-not report for test_unresolved")
	}
	whyClean, err := engine.ExplainRule(plan, engine.Options{}, "T405", "test_facts.py::test_exact_eq")
	if err != nil {
		t.Fatal(err)
	}
	if len(whyClean.Bindings) == 0 || whyClean.Bindings[0].Truth == query.True || whyClean.Bindings[0].Decisive == nil {
		t.Fatalf("expected non-matching binding with decisive clause for T405 on clean test, got %+v", whyClean.Bindings)
	}
}
