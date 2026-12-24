package main

import (
	"slices"
	"testing"

	"github.com/paintedwolf-ai/thinmint/internal/engine"
	"github.com/paintedwolf-ai/thinmint/internal/graph"
	"github.com/paintedwolf-ai/thinmint/internal/query"
)

func TestSingleLoopOwnsChecks(t *testing.T) {
	files := map[string]string{
		"test_validation.py": `import sys
def validate():
    for item in sys.argv[1:]:
        assert item
`,
		"test_rows.py": `import sys
from test_validation import validate

def test_only():
    for i in [0, 2]:
        pass
    validate()

def test_continue():
    for i in [0, 2]:
        if i == 0: continue
        assert i > 0
    validate()

def test_branch():
    if sys.argv[0] == "a":
        validate()
    else:
        assert sys.argv[0]

def test_early_exit():
    validate()
    if sys.argv[0] == "a": return
    assert len(sys.argv) > 1

def test_late():
    validate()
    for n in [0, 2]:
        if n == 0: return
        assert n > 0
`,
		"validation_test.go": `package p
import ("testing"; "os")
func validate(t *testing.T) {
 for _, item := range os.Args[1:] {
  if item != "a" { t.Fatal() }
 }
}
`,
		"rows_test.go": `package p
import ("testing"; "os")
func values() []int { return []int{0, 2} }
func TestOnly(t *testing.T) {
 defer validate(t)
 for _, n := range values() { _ = n }
}
func TestContinue(t *testing.T) {
 defer validate(t)
 for _, n := range values() {
  if n == 0 { continue }
  if n != 2 { t.Error(n) }
 }
}
func TestBranch(t *testing.T) {
 if os.Args[0] == "a" {
  validate(t)
 } else if len(os.Args) == 0 { t.Fatal() }
}
func TestEarlyExit(t *testing.T) {
 validate(t)
 if os.Args[0] == "a" { return }
 if len(os.Args) <= 1 { t.Fatal() }
}
func TestBreak(t *testing.T) {
 defer validate(t)
 for _, n := range values() {
  if n == 0 { break }
  if n != 2 { t.Error(n) }
 }
}
`,
	}
	scanRevisions(t, files, files)
	r := scanCurrent(t, engine.Options{Rules: []string{"T621"}})
	if r.Run.Tests != 10 || r.Run.Checks != 18 || r.Run.Truncated != 0 {
		t.Errorf("tests=%d checks=%d truncated=%d", r.Run.Tests, r.Run.Checks, r.Run.Truncated)
	}
	want := map[string]graph.Span{
		"TestOnly":  {Path: "validation_test.go", Line: 4},
		"test_only": {Path: "test_validation.py", Line: 3},
	}
	for _, g := range r.Groups {
		for _, f := range g.Findings {
			helper, ok := want[g.Test]
			if !ok || f.Span != g.Declaration || f.Witness == nil || f.Witness.Type != "feasible_path" {
				t.Errorf("%s: unexpected finding at %s:%d", g.Test, f.Span.Path, f.Span.Line)
			}
			if !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == helper.Path && s.Line == helper.Line }) {
				t.Errorf("%s: missing helper loop in %v", g.Test, f.Related)
			}
			if !slices.ContainsFunc(f.Related, func(s graph.Span) bool { return s.Path == g.Declaration.Path }) {
				t.Errorf("%s: missing setup in %v", g.Test, f.Related)
			}
			delete(want, g.Test)
		}
	}
	if len(want) > 0 {
		t.Errorf("missing %v", want)
	}
}

func TestLoopAttributionNeedsEvidence(t *testing.T) {
	files := map[string]string{
		"test_items.py": `def test_one():
    for item in []: assert item

def test_two():
    for item in []: assert item
    for row in []: assert row

def test_unknown():
    for row in opaque(): assert row
`,
		"items_test.go": `package p
import "testing"
func TestOne(t *testing.T) {
 for _, item := range []string{} { if item != "a" { t.Fatal() } }
}
func TestTwo(t *testing.T) {
 for _, item := range []string{} { if item != "a" { t.Fatal() } }
 for _, row := range []string{} { if row != "b" { t.Error(row) } }
}
func TestUnknown(t *testing.T) {
 for _, row := range opaque() { if row != "a" { t.Fatal() } }
}
`,
	}
	scanRevisions(t, files, files)
	plan := bundledPlanForTests(t)
	for name, want := range map[string]query.Truth{
		"test_items.py::test_one": query.True, "items_test.go::TestOne": query.True,
		"test_items.py::test_two": query.False, "items_test.go::TestTwo": query.False,
		"test_items.py::test_unknown": query.Unknown, "items_test.go::TestUnknown": query.Unknown,
	} {
		why, err := engine.ExplainRule(plan, engine.Options{Severity: "low", Workers: 1}, "T621", name)
		if err != nil {
			t.Fatal(err)
		}
		if len(why.Bindings) == 0 {
			t.Fatalf("%s: no paths", name)
		}
		got := query.False
		for _, b := range why.Bindings {
			if b.Truth == query.True {
				got = query.True
				break
			}
			if b.Truth == query.Unknown {
				got = query.Unknown
			}
		}
		if got != want {
			t.Errorf("%s: %v, want %v", name, got, want)
		}
	}
}
